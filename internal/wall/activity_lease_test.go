package wall

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func activityCard(t *testing.T, s *Store, p Principal, name string) Card {
	t.Helper()
	c, e := s.PutWithInitialPostKind(p, Put{Title: name, Namespace: "project:working", ExternalID: name, Tags: []string{"project:working"}, NextActor: NextAssignedAgent}, "Work", CommentInformation)
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func TestActivityLeaseExpiryRetryQueueAndPrivacy(t *testing.T) {
	s, now := newStore(t)
	a, _ := agent(t, s, "worker", "project:working")
	peer, _ := agent(t, s, "peer", "project:working")
	c := activityCard(t, s, a, "lease")
	start := ActivityInput{ID: c.ID, Operation: "begin", ExpectedRevision: c.Revision, EventID: "begin", Minutes: 2}
	first, e := s.Activity(a, start)
	if e != nil || !first.Activity.Active || first.Activity.ExpiresMS != now.Add(2*time.Minute).UnixMilli() {
		t.Fatal(first, e)
	}
	if _, e = s.Activity(peer, start); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if _, e = s.Activity(a, ActivityInput{ID: c.ID, Operation: "begin", ExpectedRevision: c.Revision, EventID: "parallel"}); !errors.Is(e, ErrConflict) {
		t.Fatal("duplicate lease", e)
	}
	rev, due, e := s.activityState()
	if e != nil || due != first.Activity.ExpiresMS {
		t.Fatal(rev, due, e)
	}
	check := func(p Principal, query string, want int) {
		t.Helper()
		r, e := s.List(p, Filter{Status: "all", Search: query})
		if e != nil || len(r.Cards) != want {
			t.Fatal(query, r, e)
		}
	}
	check(owner, "Working()", 1)
	check(a, "Working()", 1)
	check(peer, "Working()", 0)
	check(a, "ActionFor(me)", 1)
	ownerCard := relationGet(t, s, c.ID)
	if ownerCard.Activity == nil || !ownerCard.Activity.Active || ownerCard.Revision != c.Revision || ownerCard.Updated != c.Updated {
		t.Fatal(ownerCard)
	}
	shared, e := s.Get(peer, c.ID, 0, 5)
	if e != nil || shared.Card.Activity != nil {
		t.Fatal(shared, e)
	}
	*now = now.Add(time.Minute)
	in := ActivityInput{ID: c.ID, Operation: "renew", Generation: first.Generation, EventID: "renew", Minutes: 2}
	renew, e := s.Activity(a, in)
	if e != nil || renew.Activity.ConfirmedMS != now.UnixMilli() || renew.Activity.ExpiresMS != now.Add(2*time.Minute).UnixMilli() {
		t.Fatal(renew, e)
	}
	duplicate, e := s.Activity(a, in)
	if e != nil || !duplicate.Replayed || duplicate.Activity.ExpiresMS != renew.Activity.ExpiresMS {
		t.Fatal(duplicate, e)
	}
	nextRev, nextDue, e := s.activityState()
	if e != nil || nextRev <= rev || nextDue != renew.Activity.ExpiresMS {
		t.Fatal(nextRev, nextDue, e)
	}
	*now = now.Add(2 * time.Minute)
	check(owner, "Working()", 0)
	check(a, "ActionFor(me)", 1)
	if got := relationGet(t, s, c.ID); got.Activity == nil || got.Activity.Active || got.NextActor != NextAssignedAgent {
		t.Fatal(got)
	}
	if _, e = s.Activity(a, ActivityInput{ID: c.ID, Operation: "renew", Generation: first.Generation, EventID: "expired"}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	replacement, e := s.Activity(a, ActivityInput{ID: c.ID, Operation: "begin", ExpectedRevision: c.Revision, EventID: "restart"})
	if e != nil || replacement.Generation == first.Generation || !replacement.Activity.Active {
		t.Fatal(replacement, e)
	}
	stale, e := s.Activity(a, start)
	if e != nil || stale.Current || stale.Activity.Active {
		t.Fatal(stale, e)
	}
	if _, e = s.Activity(a, ActivityInput{ID: c.ID, Operation: "end", Generation: first.Generation, EventID: "stale-end"}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	end := ActivityInput{ID: c.ID, Operation: "end", Generation: replacement.Generation, EventID: "finish"}
	done, e := s.Activity(a, end)
	if e != nil || done.Activity.Active || done.Activity.EndedMS == nil {
		t.Fatal(done, e)
	}
	replay, e := s.Activity(a, end)
	if e != nil || !replay.Replayed || replay.Activity.Active {
		t.Fatal(replay, e)
	}
	check(a, "ActionFor(me)", 1)
	check(a, "Working()", 0)
}

func TestActivityInvalidationAcrossReversibleTransitions(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "worker", "project:working")
	b, _ := agent(t, s, "other", "project:working")
	for _, scenario := range []string{"route", "assignment", "write", "tag", "card-tag", "revoked", "terminal"} {
		t.Run(scenario, func(t *testing.T) {
			c := activityCard(t, s, a, "change-"+scenario)
			r, e := s.Activity(a, ActivityInput{ID: c.ID, Operation: "begin", ExpectedRevision: c.Revision, EventID: "begin-" + scenario})
			if e != nil {
				t.Fatal(e)
			}
			// Exercise the database transition itself; restoration cannot revive an old generation.
			var steps []struct {
				query string
				args  []any
			}
			switch scenario {
			case "route":
				steps = []struct {
					query string
					args  []any
				}{{"UPDATE cards SET next_actor=? WHERE id=?", []any{NextOwner, c.ID}}, {"UPDATE cards SET next_actor=? WHERE id=?", []any{NextAssignedAgent, c.ID}}}
			case "terminal":
				steps = []struct {
					query string
					args  []any
				}{{"UPDATE cards SET status='blocked' WHERE id=?", []any{c.ID}}, {"UPDATE cards SET status='inbox' WHERE id=?", []any{c.ID}}}
			case "assignment":
				steps = []struct {
					query string
					args  []any
				}{{"UPDATE card_assignments SET agent_id=? WHERE card_id=?", []any{b.ID, c.ID}}, {"UPDATE card_assignments SET agent_id=? WHERE card_id=?", []any{a.ID, c.ID}}}
			case "write":
				steps = []struct {
					query string
					args  []any
				}{{"UPDATE agents SET can_write=0 WHERE id=?", []any{a.ID}}, {"UPDATE agents SET can_write=1 WHERE id=?", []any{a.ID}}}
			case "revoked":
				steps = []struct {
					query string
					args  []any
				}{{"UPDATE agents SET revoked=1 WHERE id=?", []any{a.ID}}, {"UPDATE agents SET revoked=0 WHERE id=?", []any{a.ID}}}
			case "tag":
				steps = []struct {
					query string
					args  []any
				}{{"DELETE FROM agent_tags WHERE agent_id=? AND tag=?", []any{a.ID, "project:working"}}, {"INSERT INTO agent_tags(agent_id,tag) VALUES(?,?)", []any{a.ID, "project:working"}}}
			case "card-tag":
				steps = []struct {
					query string
					args  []any
				}{{"DELETE FROM tags WHERE card_id=? AND tag=?", []any{c.ID, "project:working"}}, {"INSERT INTO tags(card_id,tag) VALUES(?,?)", []any{c.ID, "project:working"}}}
			}
			before, _, e := s.activityState()
			if e != nil {
				t.Fatal(e)
			}
			for _, step := range steps {
				if _, e = s.db.Exec(step.query, step.args...); e != nil {
					t.Fatal(e)
				}
			}
			after, _, e := s.activityState()
			if e != nil || after <= before {
				t.Fatal("invalidation not reflected in WSS clock", before, after, e)
			}
			if _, e = s.Activity(a, ActivityInput{ID: c.ID, Operation: "renew", Generation: r.Generation, EventID: "old-" + scenario}); !errors.Is(e, ErrConflict) {
				t.Fatal("revived", scenario, e)
			}
			got := relationGet(t, s, c.ID)
			if got.Activity != nil {
				t.Fatal("invalidated display", got.Activity)
			}
		})
	}
}

func TestActivityAgentCLIOnlyRenewsBoundLiveGeneration(t *testing.T) {
	s, now := newStore(t)
	a, _ := agent(t, s, "worker", "project:working")
	c := activityCard(t, s, a, "cli")
	issuer, audience := "https://example.test", "https://example.test/api/v1/agent-cli"
	begin, e := s.Activity(a, ActivityInput{ID: c.ID, Operation: "begin", ExpectedRevision: c.Revision, EventID: "begin", Minutes: 2})
	if e != nil {
		t.Fatal(e)
	}
	grant, e := s.issueAgentCLI(a, issuer, audience, AgentCLIInput{CardID: c.ID, ActivityGeneration: begin.Generation})
	if e != nil {
		t.Fatal(e)
	}
	*now = now.Add(time.Minute)
	r, e := s.appendAgentCLI(grant.Token, issuer, audience, c.ID, "Progress", "result-1", nil, DefaultAttachmentLimits())
	if e != nil || !r.ActivityRenewed {
		t.Fatal(r, e)
	}
	first := relationGet(t, s, c.ID)
	if first.Activity == nil || first.Activity.ConfirmedMS != now.UnixMilli() {
		t.Fatal(first)
	}
	*now = now.Add(time.Minute)
	retry, e := s.appendAgentCLI(grant.Token, issuer, audience, c.ID, "Progress", "result-1", nil, DefaultAttachmentLimits())
	if e != nil || !retry.Replayed || retry.ID != r.ID {
		t.Fatal(retry, e)
	}
	if got := relationGet(t, s, c.ID); got.Activity.ConfirmedMS != first.Activity.ConfirmedMS {
		t.Fatal("replay renewed")
	}
	*now = now.Add(time.Minute)
	latest := relationGet(t, s, c.ID)
	replacement, e := s.Activity(a, ActivityInput{ID: c.ID, Operation: "begin", ExpectedRevision: latest.Revision, EventID: "new"})
	if e != nil || replacement.Generation == begin.Generation {
		t.Fatal(replacement, e)
	}
	*now = now.Add(time.Minute)
	r, e = s.appendAgentCLI(grant.Token, issuer, audience, c.ID, "Late work", "result-2", nil, DefaultAttachmentLimits())
	if e != nil || r.ActivityRenewed {
		t.Fatal(r, e)
	}
	if got := relationGet(t, s, c.ID); got.Activity.ConfirmedMS != replacement.Activity.ConfirmedMS {
		t.Fatal("old credential revived a different lease")
	}
}

func TestActivityMCPAndOwnerRenderedExpiry(t *testing.T) {
	s, now := newStore(t)
	if e := s.Bootstrap("synthetic-working-password"); e != nil {
		t.Fatal(e)
	}
	token, _, e := s.Login("synthetic-working-password")
	if e != nil {
		t.Fatal(e)
	}
	a, agentToken := agent(t, s, "worker", "project:working")
	c := activityCard(t, s, a, "visible")
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	session, e := mcp.NewClient(&mcp.Implementation{Name: "activity", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{agentToken}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer session.Close()
	r, e := session.CallTool(ctx, &mcp.CallToolParams{Name: "wall_card_activity", Arguments: ActivityInput{ID: c.ID, Operation: "begin", ExpectedRevision: c.Revision, EventID: "mcp-begin", Minutes: 1}})
	if e != nil || r.IsError {
		t.Fatal(r, e)
	}
	data, e := json.Marshal(r.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	var receipt ActivityReceipt
	if e = json.Unmarshal(data, &receipt); e != nil || !receipt.Activity.Active {
		t.Fatal(receipt, e)
	}
	page := func(path string) string {
		t.Helper()
		req := httptest.NewRequest("GET", path, nil)
		req.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	for _, path := range []string{"/cards/" + c.ID, "/?q=" + url.QueryEscape("=Working()")} {
		if body := page(path); !strings.Contains(body, `data-working-until="`) || !strings.Contains(body, "Last confirmed") {
			t.Fatal("working tooltip missing", path)
		}
	}
	*now = now.Add(time.Minute)
	if body := page("/cards/" + c.ID); strings.Contains(body, `data-working-until="`) {
		t.Fatal("expired Working remained")
	}
	if body := page("/?q=" + url.QueryEscape("=Working()")); !strings.Contains(body, "No cards in this view") {
		t.Fatal("expired query results")
	}
}

func TestActivityConcurrentBeginAndRestart(t *testing.T) {
	name := filepath.Join(t.TempDir(), "lease.sqlite")
	now := time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)
	open := func() *Store {
		t.Helper()
		d, e := sql.Open("sqlite", name)
		if e != nil {
			t.Fatal(e)
		}
		s, e := OpenStore(d, func() time.Time { return now })
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	s := open()
	a, _ := agent(t, s, "worker", "project:working")
	c := activityCard(t, s, a, "restart")
	type result struct {
		in  ActivityInput
		out ActivityReceipt
		err error
	}
	done := make(chan result, 2)
	start := make(chan struct{})
	for _, event := range []string{"one", "two"} {
		go func(event string) {
			<-start
			in := ActivityInput{ID: c.ID, Operation: "begin", ExpectedRevision: c.Revision, EventID: event, Minutes: 1}
			out, e := s.Activity(a, in)
			done <- result{in, out, e}
		}(event)
	}
	close(start)
	first, second := <-done, <-done
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil || !errors.Is(second.err, ErrConflict) {
		t.Fatal(first, second)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	now = now.Add(time.Minute)
	s = open()
	defer s.Close()
	got := relationGet(t, s, c.ID)
	if got.Activity == nil || got.Activity.Active || got.NextActor != NextAssignedAgent || got.Revision != c.Revision {
		t.Fatal(got)
	}
	replay, e := s.Activity(a, first.in)
	if e != nil || !replay.Replayed || replay.Activity.Active || replay.Generation != first.out.Generation {
		t.Fatal(replay, e)
	}
	if _, e = s.Activity(a, ActivityInput{ID: c.ID, Operation: "renew", Generation: replay.Generation, EventID: "late"}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
}
