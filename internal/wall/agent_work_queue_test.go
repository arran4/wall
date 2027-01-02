package wall

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAgentWorkQueueAndCompactGuidanceMCP(t *testing.T) {
	s, now := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	p, token := agent(t, s, "worker", "project:compact")
	peer, _ := agent(t, s, "peer", "project:compact")
	outsider, _ := agent(t, s, "elsewhere", "project:foreign")
	_, readerToken, e := s.AddAgent("reader", []string{"project:compact"}, true)
	if e != nil {
		t.Fatal(e)
	}
	reader, e := s.Authenticate(readerToken)
	if e != nil {
		t.Fatal(e)
	}
	put := func(pr Principal, title, status, next string) Card {
		t.Helper()
		tag := "project:compact"
		if pr.ID == outsider.ID {
			tag = "project:foreign"
		}
		c, e := s.PutWithInitialPostKind(pr, Put{Title: title, ExternalID: title, Namespace: tag, Tags: []string{tag}, Status: status, NextActor: next}, "Fixture body not returned in queue", CommentAction)
		if e != nil {
			t.Fatal(title, e)
		}
		return c
	}
	first := put(p, "Own first", "inbox", NextAssignedAgent)
	second := put(p, "Own second", "inbox", NextAssignedAgent)
	_ = put(peer, "Peer actionable", "inbox", NextAssignedAgent)
	_ = put(outsider, "Out of scope", "inbox", NextAssignedAgent)
	_ = put(p, "Owner review", "inbox", NextOwner)
	closed, e := s.PutWithInitialPostKind(p, Put{Title: "Closed own", ExternalID: "closed", Namespace: "project:compact", Tags: []string{"project:compact"}, NextActor: NextNone}, "Completed context", CommentInformation)
	if e != nil {
		t.Fatal(e)
	}
	done := "done"
	if _, e = s.Update(owner, Update{ID: closed.ID, Status: &done, ExpectedRevision: &closed.Revision}); e != nil {
		t.Fatal(e)
	}

	_ = put(p, "Planned own", "planned", NextNone)
	held := put(p, "Hold own", "inbox", NextAssignedAgent)
	hold := "hold"
	if _, e = s.Update(owner, Update{ID: held.ID, Status: &hold, ExpectedRevision: &held.Revision}); e != nil {
		t.Fatal(e)
	}
	capture, e := s.Capture(Put{Title: "Assigned capture"}, "Capture fixture editable body", &CardAssignment{AgentID: p.ID, Tag: "project:compact"})
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.Capture(Put{Title: "Peer capture"}, "Other agent", &CardAssignment{AgentID: peer.ID, Tag: "project:compact"})
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.Capture(Put{Title: "Read-only capture"}, "read-only assignment", &CardAssignment{AgentID: reader.ID, Tag: "project:compact"})
	if e != nil {
		t.Fatal(e)
	}
	blocked := put(p, "Own blocked", "inbox", NextAssignedAgent)
	bstate := "blocked"
	reason := "Waiting for external reply"
	waitKind := WaitingExternalReply
	blocked, e = s.Update(p, Update{ID: blocked.ID, Status: &bstate, StatusReason: reason, WaitingKind: &waitKind, ExpectedRevision: &blocked.Revision, EventID: "typed-wait"})
	if e != nil {
		t.Fatal(e)
	}
	_ = put(peer, "Peer blocked", "blocked", NextNone)
	legacyWait := put(reader, "Reader blocked", "inbox", NextAssignedAgent)
	legacyWait, e = s.Update(reader, Update{ID: legacyWait.ID, Status: &bstate, StatusReason: "Legacy unclassified wait", ExpectedRevision: &legacyWait.Revision})
	if e != nil {
		t.Fatal(e)
	}
	// A real permission change can make an existing own assignment
	// ineligible without inferring a typed reason or changing its revision.
	if _, e = s.db.Exec("UPDATE agents SET can_write=0 WHERE id=?", reader.ID); e != nil {
		t.Fatal(e)
	}

	scheduled := put(p, "Own scheduled", "inbox", NextAssignedAgent)
	due := now.Add(time.Hour).UnixMilli()
	receipt, e := s.ScheduleCard(p, ScheduleInput{CardID: scheduled.ID, ExpectedRevision: scheduled.Revision, EventID: "schedule-synthetic", DueMS: due, Action: RelationAction{Status: "inbox"}})
	if e != nil {
		t.Fatal(e)
	}
	scheduled = receipt.Card
	offer := put(p, "First available", "inbox", NextOwner)
	_, e = s.appendBrowserReply(offer.ID, "Offer work", "offer-event", PostMetadata{Kind: CommentInformation, ReplyDisposition: ReplyQueueAgent, ReplyAgent: firstAvailableAgent, ExpectedRevision: &offer.Revision}, nil, DefaultAttachmentLimits())
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.SetGuidance(owner, "", "Exact shared synthetic conventions; retain every byte.\nSecond line.", true)
	if e != nil {
		t.Fatal(e)
	}
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base, Version: "test"})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	defer server.Close()
	// Each operation has the same deadline, independent of preceding calls.
	// StreamableClientTransport detaches session lifetime from Connect's context;
	// session cleanup and the enclosing go test timeout still bound the fixture.
	const requestTimeout = 10 * time.Second
	connect := func(tok string) *mcp.ClientSession {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), requestTimeout)
		defer cancel()
		sess, e := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{tok}}, DisableStandaloneSSE: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { sess.Close() })
		return sess
	}
	client, readClient := connect(token), connect(readerToken)
	call := func(c *mcp.ClientSession, name string, args map[string]any) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), requestTimeout)
		defer cancel()
		r, e := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || r.IsError {
			t.Fatal(name, r, e)
		}
		b, e := json.Marshal(r.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	reject := func(name string, args map[string]any) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), requestTimeout)
		defer cancel()
		r, e := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if ctx.Err() != nil {
			t.Fatal("request expired rather than being rejected", name, args, ctx.Err())
		}
		if e == nil && (r == nil || !r.IsError) {
			t.Fatal("expected failure", name, args)
		}
	}
	// Observe actual persisted read/exposure/offer counts and revisions before
	// any queue call. Neither projection nor pagination may mutate them.
	snapshot := func() string {
		t.Helper()
		var a, b, c, d int
		var revisions string
		for q, out := range map[string]*int{"SELECT count(*) FROM reads": &a, "SELECT count(*) FROM owner_comment_edits WHERE agent_seen_ms IS NOT NULL": &b, "SELECT count(*) FROM card_claim_offers": &c, "SELECT count(*) FROM card_assignments": &d} {
			if e := s.db.QueryRow(q).Scan(out); e != nil {
				t.Fatal(e)
			}
		}
		if e := s.db.QueryRow("SELECT group_concat(id||':'||revision,',') FROM (SELECT id,revision FROM cards ORDER BY id)").Scan(&revisions); e != nil {
			t.Fatal(e)
		}
		return fmt.Sprint(a, b, c, d, revisions)
	}
	before := snapshot()
	b := call(client, "wall_get_work_queue", map[string]any{"include_waiting": true})
	var q WorkQueue
	if e = json.Unmarshal(b, &q); e != nil {
		t.Fatal(e)
	}
	if !q.WriteAvailable || q.Blocked == nil || q.Scheduled == nil {
		t.Fatal(q)
	}
	ids := func(p WorkQueuePage) []string {
		var out []string
		for _, c := range p.Cards {
			if c.Revision <= 0 || c.URL != base+"/cards/"+c.ID || c.Title == "" {
				t.Fatal(c)
			}
			out = append(out, c.ID)
		}
		return out
	}
	contains := func(p WorkQueuePage, id string) bool {
		for _, x := range ids(p) {
			if x == id {
				return true
			}
		}
		return false
	}
	if !contains(q.Actionable, first.ID) || !contains(q.Actionable, second.ID) || !reflect.DeepEqual(ids(q.Capture), []string{capture.ID}) || !reflect.DeepEqual(ids(q.Claimable), []string{offer.ID}) || !reflect.DeepEqual(ids(*q.Blocked), []string{blocked.ID}) || !reflect.DeepEqual(ids(*q.Scheduled), []string{scheduled.ID}) || q.Blocked.Cards[0].StatusReason != reason || q.Blocked.Cards[0].WaitingKind != WaitingExternalReply || q.Blocked.Cards[0].RoutingIssue != "" || q.Scheduled.Cards[0].DueMS != due || q.Scheduled.Cards[0].WaitingKind != "" || !q.Claimable.Cards[0].CanClaim {
		t.Fatal(q)
	}
	if strings.Contains(string(b), "Peer") || strings.Contains(string(b), "Out of scope") || strings.Contains(string(b), "Fixture body") || strings.Contains(string(b), "Reader blocked") || strings.Contains(string(b), "assigned_agent_not_eligible") {
		t.Fatal("unneeded content or wrong scope", string(b))
	}
	legacyCalls := 0
	legacyBytes := 0
	for _, v := range []struct {
		f  map[string]any
		pg WorkQueuePage
	}{
		{map[string]any{"status": "all", "search": "ActionFor(me)"}, q.Actionable},
		{map[string]any{"status": "inbox", "triage_pending": true}, q.Capture},
		{map[string]any{"status": "all", "search": "Claimable()"}, q.Claimable},
	} {
		raw := call(client, "wall_list_cards", v.f)
		legacyCalls++
		legacyBytes += len(raw)
		var page Page
		if e = json.Unmarshal(raw, &page); e != nil {
			t.Fatal(e)
		}
		var want []string
		for _, c := range page.Cards {
			want = append(want, c.ID)
		}
		if !reflect.DeepEqual(ids(v.pg), want) {
			t.Fatal(v.f, want, v.pg)
		}
	}
	compactDefault := call(client, "wall_get_work_queue", map[string]any{})
	if len(compactDefault) >= legacyBytes {
		t.Fatal("compact queue did not reduce bytes", len(compactDefault), legacyBytes)
	}
	t.Logf("Polling: %d calls/%d structured JSON bytes -> 1 call/%d bytes (same active views)", legacyCalls, legacyBytes, len(compactDefault))
	paged := func(args map[string]any) WorkQueue {
		var x WorkQueue
		if e = json.Unmarshal(call(client, "wall_get_work_queue", args), &x); e != nil {
			t.Fatal(e)
		}
		return x
	}
	page1 := paged(map[string]any{"limit": 1})
	if page1.Actionable.NextOffset == nil || len(page1.Actionable.Cards) != 1 || page1.Blocked != nil || page1.Scheduled != nil {
		t.Fatal(page1)
	}
	page2 := paged(map[string]any{"limit": 1, "actionable_offset": *page1.Actionable.NextOffset})
	if len(page2.Actionable.Cards) != 1 || page1.Actionable.Cards[0].ID == page2.Actionable.Cards[0].ID || !reflect.DeepEqual(page1.Capture, page2.Capture) {
		t.Fatal(page1, page2)
	}
	for _, args := range []map[string]any{{"limit": 51}, {"actionable_offset": -1}, {"blocked_offset": 1}} {
		reject("wall_get_work_queue", args)
	}
	var read WorkQueue
	if e = json.Unmarshal(call(readClient, "wall_get_work_queue", map[string]any{"include_waiting": true}), &read); e != nil || read.WriteAvailable || len(read.Claimable.Cards) != 0 || len(read.Capture.Cards) != 1 || len(read.Actionable.Cards) != 0 || read.Blocked == nil || len(read.Blocked.Cards) != 1 || read.Blocked.Cards[0].ID != legacyWait.ID || read.Blocked.Cards[0].WaitingKind != WaitingUnknown || read.Blocked.Cards[0].RoutingIssue != "assigned_agent_not_eligible" || read.Blocked.Cards[0].Revision != legacyWait.Revision {
		t.Fatal(read, e)
	}
	if before != snapshot() {
		t.Fatal("polling mutated persisted state")
	}
	// The no-argument response remains byte-for-byte the original Guidance
	// representation; owner additions and revision survive all opt-in views.
	full := call(client, "wall_get_guidance", map[string]any{})
	expected, e := s.GetGuidance(p)
	if e != nil {
		t.Fatal(e)
	}
	expected.AppVersion = "test"
	expectedRaw, e := json.Marshal(expected)
	if e != nil {
		t.Fatal(e)
	}
	var fullMap, wantMap map[string]any
	if e = json.Unmarshal(full, &fullMap); e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(expectedRaw, &wantMap); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(fullMap, wantMap) {
		t.Fatal("legacy output changed", len(full), len(expectedRaw))
	}
	compact := call(client, "wall_get_guidance", map[string]any{"format": "compact"})
	var view GuidanceView
	if e = json.Unmarshal(compact, &view); e != nil {
		t.Fatal(e)
	}
	if view.Format != "compact" || view.ViewVersion != compactGuidanceVersion || view.EffectiveRevision != expected.EffectiveRevision || !reflect.DeepEqual(view.Owner, expected.Owner) || !reflect.DeepEqual(view.AllowedTags, expected.AllowedTags) || len(compact)*2 >= len(full) {
		t.Fatal("compact guidance regression", len(compact), len(full), view)
	}
	for _, term := range []string{"expected_revision", "event_id", "supersedes_post_ids", "current_ownership", "Blocked", "Scheduled", "Hold", "overall objective", "no additional permission", "wall_get_work_queue", "short bold callout and exact request", "No action required", "meaningful optional labels", "owner_attention is only a directed notice, not an owner task", "verified completion, real blocker, fixed scheduled wait or owner question", "continue other actionable cards", "leave runnable work queued", "follow pagination and include read cards", "any genuine question requiring the owner's answer", "route next_actor=owner atomically", "Reuse a pending question", "don't route rhetorical, internal or agent-directed questions"} {
		if !strings.Contains(view.Defaults, term) {
			t.Fatal("missing critical invariant", term)
		}
	}
	t.Logf("Guidance structured JSON: full %d bytes -> compact %d bytes, exact owner additions retained", len(full), len(compact))
	var collected []string
	for _, topic := range view.Topics {
		var detail GuidanceView
		if e = json.Unmarshal(call(client, "wall_get_guidance", map[string]any{"format": "topic", "topic": topic.ID}), &detail); e != nil {
			t.Fatal(e)
		}
		if detail.Topic != topic.ID || detail.Format != "topic" || detail.Defaults == "" || !reflect.DeepEqual(detail.Owner, expected.Owner) || detail.EffectiveRevision != expected.EffectiveRevision {
			t.Fatal(topic, detail)
		}
		// Communication details remain discoverable in their canonical topics.
		want := map[string][]string{
			"routing":  {"short bold callout", "**Decision needed:**", "separate relevant context and evidence", "Whenever you ask a genuine question requiring the owner's answer", "atomically set next_actor=owner on wall_append_post with the current expected_revision and stable event_id", "rhetorical, internal and agent-directed questions are not owner actions"},
			"workflow": {"Keep progressing your own eligible assigned_agent cards, including read cards", "never filter actionable work to unread only", "Then continue other actionable cards", "keep runnable work in your queue"},
			"comments": {"what comes next", "No action required", "must not be mistaken for owner tasks", "Bold prose and comment labels alone do not create, route or resolve actions"},
			"scope":    {"decision for a choice", "review for a review request", "command for an operator instruction", "report for a result or update", "not a mandatory ontology"},
		}[topic.ID]
		for _, phrase := range want {
			if !strings.Contains(detail.Defaults, phrase) {
				t.Fatalf("guidance topic %s missing %q", topic.ID, phrase)
			}
		}
		collected = append(collected, strings.Split(detail.Defaults, "\n\n")...)
	}
	// Every canonical paragraph is discoverable verbatim in precisely one topic.
	for _, paragraph := range strings.Split(expected.Defaults, "\n\n") {
		n := 0
		for _, x := range collected {
			if x == paragraph {
				n++
			}
		}
		if n != 1 {
			t.Fatal("missing/duplicated topic paragraph", n, paragraph[:40])
		}
	}
	reject("wall_get_guidance", map[string]any{"format": "topic", "topic": "unknown"})
	reject("wall_get_guidance", map[string]any{"format": "full", "topic": "scope"})
	if _, e = s.SetGuidance(owner, expected.Owner.ID, "private installation text", false); e != nil {
		t.Fatal(e)
	}
	var privateView GuidanceView
	if e = json.Unmarshal(call(client, "wall_get_guidance", map[string]any{"format": "compact"}), &privateView); e != nil || privateView.Owner != nil || privateView.EffectiveRevision != defaultGuidanceVersion {
		t.Fatal("private owner revision leaked", e)
	}
	if _, e = s.GetWorkQueue(owner, WorkQueueArgs{}, true); e == nil {
		t.Fatal("owner received agent-only queue")
	}
	if e = s.Revoke(p.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.GetWorkQueue(p, WorkQueueArgs{}, true); e == nil {
		t.Fatal("revoked agent received queue")
	}

}
