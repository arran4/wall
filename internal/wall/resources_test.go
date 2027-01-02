package wall

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestResourceIdentityAndTypedStates(t *testing.T) {
	for _, x := range []struct{ provider, origin, repo, kind, id, parent, path, state string }{
		{"github", "", "example/repo", "issue", "1", "", "/issues/1", "completed"},
		{"github", "", "example/repo", "pull", "2", "", "/pull/2", "merged"},
		{"github", "", "example/repo", "release", "v1.2.3", "", "/releases/tag/v1.2.3", "published"},
		{"github", "", "example/repo", "tag", "nested/v1", "", "/tree/nested%2Fv1", "present"},
		{"github", "", "example/repo", "workflow", "3", "", "/actions/runs/3", "failure"},
		{"github", "", "example/repo", "job", "4", "3", "/actions/runs/3/job/4", "success"},
		{"gitlab", "https://gitlab.example.test", "group/sub/project", "issue", "1", "", "/-/issues/1", "closed_unknown"},
		{"gitlab", "https://gitlab.example.test", "group/sub/project", "merge_request", "2", "", "/-/merge_requests/2", "closed_unmerged"},
		{"gitlab", "https://gitlab.example.test", "group/sub/project", "release", "v1", "", "/-/releases/v1", "published"},
		{"gitlab", "https://gitlab.example.test", "group/sub/project", "tag", "v1", "", "/-/tags/v1", "present"},
		{"gitlab", "https://gitlab.example.test", "group/sub/project", "pipeline", "3", "", "/-/pipelines/3", "cancelled"},
		{"gitlab", "https://gitlab.example.test", "group/sub/project", "job", "4", "", "/-/jobs/4", "action_required"},
	} {
		v := Resource{Provider: x.provider, Origin: x.origin, Repository: x.repo, Kind: x.kind, Identifier: x.id, ParentID: x.parent}
		if e := v.validate(); e != nil || v.URL != v.Origin+"/"+v.Repository+x.path {
			t.Fatal(v, e)
		}
		if e := v.validateObservation(ObserveResourceInput{State: x.state, EvidenceURL: v.URL + "#evidence"}); e != nil {
			t.Fatal(x, e)
		}
		if e := v.validateObservation(ObserveResourceInput{State: "unknown", EvidenceURL: v.URL}); !errors.Is(e, ErrInvalid) {
			t.Fatal("ambiguous state accepted", e)
		}
		if e := v.validateObservation(ObserveResourceInput{State: x.state, EvidenceURL: "https://other.example.test/"}); !errors.Is(e, ErrInvalid) {
			t.Fatal("foreign evidence accepted", e)
		}
	}
	for _, v := range []Resource{
		{Provider: "github", Origin: "https://evil.example.test", Repository: "example/repo", Kind: "issue", Identifier: "1"},
		{Provider: "gitlab", Origin: "https://user:secret@gitlab.example.test", Repository: "example/repo", Kind: "issue", Identifier: "1"},
		{Provider: "gitlab", Origin: "https://gitlab.example.test/path", Repository: "example/repo", Kind: "issue", Identifier: "1"},
		{Provider: "github", Repository: "example/../repo", Kind: "issue", Identifier: "1"},
		{Provider: "github", Repository: "example/repo", Kind: "job", Identifier: "1"},
		{Provider: "github", Repository: "example/repo", Kind: "issue", Identifier: "01"},
	} {
		if e := v.validate(); !errors.Is(e, ErrInvalid) {
			t.Fatal("unsafe identity", v, e)
		}
	}
}
func resourceAdd(t *testing.T, s *Store, card Card, kind, id string) Resource {
	t.Helper()
	v, e := s.CreateResource(owner, Resource{CardID: card.ID, Provider: "github", Repository: "example/repo", Kind: kind, Identifier: id, CheckMinutes: 5})
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func resourceGet(t *testing.T, s *Store, p Principal, id string) ResourceView {
	t.Helper()
	page, e := s.ListResources(p, ResourceFilter{})
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range page.Resources {
		if v.ID == id {
			return v
		}
	}
	t.Fatal("missing resource", id)
	return ResourceView{}
}
func resourceObserve(t *testing.T, s *Store, p Principal, in ObserveResourceInput) ResourceObservation {
	t.Helper()
	o, e := s.ObserveResource(p, in)
	if e != nil {
		t.Fatal(e)
	}
	return o
}
func TestResourceOwnerConfirmationMappingAndScope(t *testing.T) {
	s, now := newStore(t)
	alpha, _ := agent(t, s, "alpha", "project:alpha")
	beta, _ := agent(t, s, "beta", "project:beta")
	card, e := s.Put(owner, Put{Title: "Synthetic source", Status: "blocked", StatusReason: "Fixture waiting reason", Tags: []string{"project:alpha"}, Labels: []string{"pending", "ready"}})
	if e != nil {
		t.Fatal(e)
	}
	child := relationPut(t, s, "Dependent", "blocked", "project:alpha")
	relationAdd(t, s, Relation{SourceID: card.ID, TargetID: child.ID, Condition: Condition{All: []string{"outcome:completed"}}, TargetCondition: Condition{Status: "blocked"}, Action: RelationAction{Status: "inbox"}})
	v := resourceAdd(t, s, card, "issue", "42")
	if _, e = s.CreateResource(alpha, v); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	due, e := s.ListResources(alpha, ResourceFilter{DueOnly: true})
	if e != nil || len(due.Resources) != 1 || !due.Resources[0].Pending {
		t.Fatal(due, e)
	}
	hidden, e := s.ListResources(beta, ResourceFilter{DueOnly: true})
	if e != nil || len(hidden.Resources) != 0 {
		t.Fatal(hidden, e)
	}
	rule := ResourceMapping{State: "completed", Condition: Condition{Status: "blocked", All: []string{"ready"}, None: []string{"hold"}}, Action: RelationAction{Status: "inbox", Add: []string{"outcome:completed", "project:beta"}, Remove: []string{"pending"}}}
	if e = s.SetResourceMapping(alpha, v.ID, v.Revision, rule); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if e = s.SetResourceMapping(owner, v.ID, v.Revision, rule); e != nil {
		t.Fatal(e)
	}
	v = resourceGet(t, s, owner, v.ID).Resource
	in := ObserveResourceInput{ResourceID: v.ID, ExpectedRevision: v.Revision, EventID: "provider:42:closed", State: "not_planned", EvidenceURL: v.URL, CheckedMS: now.UnixMilli(), ProviderUpdatedMS: now.UnixMilli() - 1}
	if _, e = s.ObserveResource(beta, in); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	first := resourceObserve(t, s, alpha, in)
	if first.Classification != "agent_reported" || relationGet(t, s, card.ID).Revision != 1 {
		t.Fatal(first)
	}
	if replay := resourceObserve(t, s, alpha, in); replay != first {
		t.Fatal("receipt replay", replay)
	}
	altered := in
	altered.State = "completed"
	if _, e = s.ObserveResource(alpha, altered); !errors.Is(e, ErrConflict) {
		t.Fatal("event collision", e)
	}
	if _, e = s.ConfirmResource(alpha, v.ID, first.ID, first.Revision, 1); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	c, e := s.ConfirmResource(owner, v.ID, first.ID, first.Revision, 1)
	if e != nil || c.Outcome != "no_mapping" || relationGet(t, s, card.ID).Status != "blocked" {
		t.Fatal(c, e)
	}
	*now = now.Add(time.Second)
	v = resourceGet(t, s, alpha, v.ID).Resource
	in = ObserveResourceInput{ResourceID: v.ID, ExpectedRevision: v.Revision, EventID: "provider:42:completed", State: "completed", EvidenceURL: v.URL, CheckedMS: now.UnixMilli(), ProviderUpdatedMS: now.UnixMilli()}
	second := resourceObserve(t, s, alpha, in)
	if got := relationGet(t, s, card.ID); got.Status != "blocked" || got.Revision != 1 {
		t.Fatal("agent report applied action", got)
	}
	if _, e = s.ConfirmResource(owner, v.ID, first.ID, second.Revision, 1); e != nil {
		t.Fatal("historical confirmation retry", e)
	}
	if _, e = s.ConfirmResource(owner, v.ID, second.ID, second.Revision, 999); !errors.Is(e, ErrConflict) {
		t.Fatal("stale card confirmation accepted", e)
	}
	c, e = s.ConfirmResource(owner, v.ID, second.ID, second.Revision, 1)
	if e != nil || c.Outcome != "applied" {
		t.Fatal(c, e)
	}
	got := relationGet(t, s, card.ID)
	if got.Status != "inbox" || got.DeferUntil != 0 || got.Revision != 2 || !reflect.DeepEqual(got.Tags, card.Tags) || !contains(got.Labels, "project:beta") || contains(got.Labels, "pending") {
		t.Fatal(got)
	}
	if _, e = s.Get(beta, card.ID, 0, 10); !errors.Is(e, ErrNotFound) {
		t.Fatal("workflow label granted access", e)
	}
	if got := relationGet(t, s, child.ID); got.Status != "inbox" {
		t.Fatal("linked cascade failed", got)
	}
	if replay, e := s.ConfirmResource(owner, v.ID, second.ID, second.Revision, 1); e != nil || replay != c {
		t.Fatal("confirmation replay", replay, e)
	}
	if view := resourceGet(t, s, alpha, v.ID); view.Pending || view.Verified.Classification != "owner_confirmed" || view.Due {
		t.Fatal(view)
	}
	v = resourceGet(t, s, alpha, v.ID).Resource
	old := in
	old.EventID = "older"
	old.ExpectedRevision = v.Revision
	old.CheckedMS--
	old.ProviderUpdatedMS--
	if _, e = s.ObserveResource(alpha, old); !errors.Is(e, ErrConflict) {
		t.Fatal("older check accepted", e)
	}
	*now = now.Add(time.Second)
	in.EventID = "provider:42:same"
	in.ExpectedRevision = v.Revision
	in.CheckedMS = now.UnixMilli()
	in.ProviderUpdatedMS = now.UnixMilli()
	same := resourceObserve(t, s, alpha, in)
	if c, e = s.ConfirmResource(owner, v.ID, same.ID, same.Revision, got.Revision); e != nil || c.Outcome != "unchanged_state" || relationGet(t, s, card.ID).Revision != 2 {
		t.Fatal(c, e)
	}
	*now = now.Add(6 * time.Minute)
	v = resourceGet(t, s, alpha, v.ID).Resource
	blocked := resourceObserve(t, s, alpha, ObserveResourceInput{ResourceID: v.ID, ExpectedRevision: v.Revision, EventID: "provider:42:rate-limit", Blocker: "rate_limited"})
	if _, e = s.ConfirmResource(owner, v.ID, blocked.ID, blocked.Revision, 2); !errors.Is(e, ErrInvalid) {
		t.Fatal("blocker verified", e)
	}
	if view := resourceGet(t, s, alpha, v.ID); !view.Pending || view.Latest.Blocker != "rate_limited" || view.Verified.State != "completed" {
		t.Fatal(view)
	}
	v = resourceGet(t, s, owner, v.ID).Resource
	if e = s.PauseResource(owner, v.ID, v.Revision, true); e != nil {
		t.Fatal(e)
	}
	*now = now.Add(6 * time.Minute)
	due, e = s.ListResources(alpha, ResourceFilter{DueOnly: true})
	if e != nil || len(due.Resources) != 0 {
		t.Fatal(due, e)
	}
}
func TestResourceConfirmationRollbackAndRestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "resource.db")
	open := func() *Store {
		db, e := sql.Open("sqlite", file)
		if e != nil {
			t.Fatal(e)
		}
		s, e := OpenStore(db)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	s := open()
	card := relationPut(t, s, "Source", "blocked")
	dependent := relationPut(t, s, "Dependent", "blocked")
	relationAdd(t, s, Relation{SourceID: card.ID, TargetID: dependent.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "inbox"}})
	v := resourceAdd(t, s, card, "pull", "17")
	if e := s.SetResourceMapping(owner, v.ID, v.Revision, ResourceMapping{State: "merged", Condition: Condition{Status: "blocked"}, Action: RelationAction{Status: "done"}}); e != nil {
		t.Fatal(e)
	}
	v = resourceGet(t, s, owner, v.ID).Resource
	in := ObserveResourceInput{ResourceID: v.ID, ExpectedRevision: v.Revision, EventID: "merge:17", State: "merged", EvidenceURL: v.URL}
	o := resourceObserve(t, s, owner, in)
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	s = open()
	defer s.Close()
	if got := resourceObserve(t, s, owner, in); got != o {
		t.Fatal("restart replay", got)
	}
	if _, e := s.db.Exec("CREATE TRIGGER fail_external BEFORE UPDATE ON cards WHEN NEW.id='" + dependent.ID + "' BEGIN SELECT RAISE(ABORT,'synthetic write failure'); END"); e != nil {
		t.Fatal(e)
	}
	if _, e := s.ConfirmResource(owner, v.ID, o.ID, o.Revision, card.Revision); e == nil {
		t.Fatal("cascade failure confirmed")
	}
	if got := relationGet(t, s, card.ID); got.Status != "blocked" {
		t.Fatal(got)
	}
	if view := resourceGet(t, s, owner, v.ID); view.Verified != nil || view.Revision != o.Revision {
		t.Fatal(view)
	}
	if _, e := s.db.Exec("DROP TRIGGER fail_external"); e != nil {
		t.Fatal(e)
	}
	if c, e := s.ConfirmResource(owner, v.ID, o.ID, o.Revision, card.Revision); e != nil || c.Outcome != "applied" {
		t.Fatal(c, e)
	}
	if got := relationGet(t, s, dependent.ID); got.Status != "inbox" {
		t.Fatal(got)
	}
}
func TestResourceHTTPAndMCP(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	cookie, session, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	_, token := agent(t, s, "alpha", "project:alpha")
	card := relationPut(t, s, "Scoped card", "blocked", "project:alpha")
	hidden := relationPut(t, s, "Hidden card", "blocked", "project:beta")
	resourceAdd(t, s, hidden, "issue", "100")
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	defer server.Close()
	form := func(path string, v url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(v.Encode()))
		req.Header.Set("Origin", base)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, req)
		return w
	}
	v := url.Values{"csrf": {session.CSRF}, "provider": {"github"}, "repository": {"example/repo"}, "kind": {"workflow"}, "identifier": {"123"}}
	route := "/cards/" + card.ID + "/resources"
	if w := form(route, v); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	mc := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	client, e := mc.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	result, e := client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_list_due_resource_checks", Arguments: map[string]any{}})
	if e != nil || result.IsError {
		t.Fatal(result, e)
	}
	b, e := json.Marshal(result.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	var page ResourcesPage
	if e = json.Unmarshal(b, &page); e != nil || len(page.Resources) != 1 || page.Resources[0].CardID != card.ID || strings.Contains(string(b), hidden.ID) {
		t.Fatal(string(b), e)
	}
	r := page.Resources[0]
	result, e = client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_observe_resource", Arguments: map[string]any{"resource_id": r.ID, "expected_revision": r.Revision, "event_id": "workflow:123:test", "state": "success", "evidence_url": r.URL}})
	if e != nil || result.IsError {
		t.Fatal(result, e)
	}
	req := httptest.NewRequest(http.MethodGet, "/cards/"+card.ID+"?tab=external", nil)
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	for _, needle := range []string{"External resource actions", "Pending owner verification", "agent_reported", "Confirm and apply matching action", "https://github.com/example/repo/actions/runs/123"} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), needle) {
			t.Fatal(w.Code, needle, w.Body.String())
		}
	}
	view := resourceGet(t, s, owner, r.ID)
	rule := formatResourceRule(r.ID, ResourceMapping{State: "success", Condition: Condition{Status: "blocked"}, Action: RelationAction{Status: "inbox"}})
	m := url.Values{"csrf": {session.CSRF}, "expected_revision": {strconv.FormatInt(view.Revision, 10)}, "expected_card_revision": {"1"}, "rule_text": {strings.Replace(rule, "VerifiedState:", "ReportedState:", 1)}}
	if w = form(route+"/"+r.ID+"/mapping", m); w.Code != 400 || !strings.Contains(w.Body.String(), "line 3") {
		t.Fatal(w.Code, w.Body.String())
	}
	m.Set("rule_text", rule)
	if w = form(route+"/"+r.ID+"/mapping", m); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	view = resourceGet(t, s, owner, r.ID)
	confirmation := url.Values{"csrf": {session.CSRF}, "expected_revision": {strconv.FormatInt(view.Revision, 10)}, "expected_card_revision": {"1"}, "observation_id": {view.Latest.ID}, "confirm": {"1"}}
	if w = form(route+"/"+r.ID+"/confirm", confirmation); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if c := relationGet(t, s, card.ID); c.Status != "inbox" {
		t.Fatal(c)
	}
	if v := resourceGet(t, s, owner, r.ID); v.Pending || v.Confirmation.Outcome != "applied" {
		t.Fatal(v)
	}

}

func TestResourceManualMoveAndStaleConfirmation(t *testing.T) {
	s, now := newStore(t)
	card := relationPut(t, s, "Source", "blocked")
	v := resourceAdd(t, s, card, "workflow", "1")
	if e := s.SetResourceMapping(owner, v.ID, v.Revision, ResourceMapping{State: "success", Condition: Condition{Status: "blocked"}, Action: RelationAction{Status: "done"}}); e != nil {
		t.Fatal(e)
	}
	v = resourceGet(t, s, owner, v.ID).Resource
	o := resourceObserve(t, s, owner, ObserveResourceInput{ResourceID: v.ID, ExpectedRevision: v.Revision, State: "success", EvidenceURL: v.URL})
	status := "inbox"
	card = relationUpdate(t, s, owner, Update{ID: card.ID, Status: &status})
	c, e := s.ConfirmResource(owner, v.ID, o.ID, o.Revision, card.Revision)
	if e != nil || c.Outcome != "target_condition_not_met" || relationGet(t, s, card.ID).Status != "inbox" {
		t.Fatal(c, e)
	}
	v = resourceGet(t, s, owner, v.ID).Resource
	o = resourceObserve(t, s, owner, ObserveResourceInput{ResourceID: v.ID, ExpectedRevision: v.Revision, State: "failure", EvidenceURL: v.URL})
	*now = now.Add(6 * time.Minute)
	if _, e = s.ConfirmResource(owner, v.ID, o.ID, o.Revision, card.Revision); !errors.Is(e, ErrConflict) {
		t.Fatal("stale observation confirmed", e)
	}
}
