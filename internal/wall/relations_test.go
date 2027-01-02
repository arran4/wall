package wall

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func relationPut(t *testing.T, s *Store, title, status string, tags ...string) Card {
	t.Helper()
	access, labels := []string{}, []string{}
	for _, tag := range tags {
		if strings.HasPrefix(tag, "project:") {
			access = append(access, tag)
		} else {
			labels = append(labels, tag)
		}
	}
	c, e := s.Put(owner, Put{Title: title, Status: status, StatusReason: fixtureWaitingReason(status), Tags: access, Labels: labels})
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func relationGet(t *testing.T, s *Store, id string) Card {
	t.Helper()
	x, e := s.Get(owner, id, 0, 10)
	if e != nil {
		t.Fatal(e)
	}
	return x.Card
}
func relationAdd(t *testing.T, s *Store, v Relation) Relation {
	t.Helper()
	x, e := s.CreateRelation(owner, v)
	if e != nil {
		t.Fatal(e)
	}
	return x
}
func relationUpdate(t *testing.T, s *Store, p Principal, v Update) Card {
	t.Helper()
	c, e := s.Update(p, v)
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func TestRelationCompoundEligibilityAndChain(t *testing.T) {
	s, _ := newStore(t)
	source := relationPut(t, s, "Source", "inbox", "project:alpha", "hold")
	target := relationPut(t, s, "Dependent", "blocked", "project:alpha", "pending")
	child := relationPut(t, s, "Next dependent", "blocked", "project:alpha")
	r := relationAdd(t, s, Relation{SourceID: source.ID, TargetID: target.ID, Condition: Condition{Status: "done", All: []string{"checks:passed", "ready"}, None: []string{"hold"}, Any: []string{"merged", "approved"}}, TargetCondition: Condition{Status: "blocked", All: []string{"pending"}}, Action: RelationAction{Status: "inbox", Add: []string{"released"}, Remove: []string{"pending"}}})
	relationAdd(t, s, Relation{SourceID: target.ID, TargetID: child.ID, Condition: Condition{Status: "inbox", All: []string{"released"}}, TargetCondition: Condition{Status: "blocked"}, Action: RelationAction{Status: "inbox"}})
	if _, e := s.CreateRelation(owner, Relation{SourceID: child.ID, TargetID: source.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "inbox"}}); !errors.Is(e, ErrConflict) {
		t.Fatal("cycle accepted", e)
	}
	status := "done"
	source = relationUpdate(t, s, owner, Update{ID: source.ID, Status: &status})
	for _, tags := range [][]string{{"hold", "checks:passed"}, {"hold", "checks:passed", "ready"}, {"hold", "checks:passed", "ready", "approved"}} {
		source = relationUpdate(t, s, owner, Update{ID: source.ID, Labels: &tags})
		if c := relationGet(t, s, target.ID); c.Revision != 1 || c.Status != "blocked" {
			t.Fatal("premature", c)
		}
	}
	before, _ := s.ListChanges(owner, ChangeFilter{})
	tags := []string{"checks:passed", "ready", "approved"}
	rev := source.Revision
	v := Update{ID: source.ID, Labels: &tags, ExpectedRevision: &rev, EventID: "completion:1"}
	source = relationUpdate(t, s, owner, v)
	c := relationGet(t, s, target.ID)
	if c.Status != "inbox" || c.Revision != 2 || !contains(c.Labels, "released") || contains(c.Labels, "pending") {
		t.Fatal(c)
	}
	if c := relationGet(t, s, child.ID); c.Status != "inbox" || c.Revision != 2 {
		t.Fatal(c)
	}
	changes, e := s.ListChanges(owner, ChangeFilter{Cursor: before.NextCursor})
	if e != nil || len(changes.Changes) != 3 {
		t.Fatal(changes, e)
	}
	if replay := relationUpdate(t, s, owner, v); !reflect.DeepEqual(replay, source) {
		t.Fatal("lost-response replay", replay)
	}
	title := "Unrelated edit"
	source = relationUpdate(t, s, owner, Update{ID: source.ID, Title: &title})
	if c := relationGet(t, s, target.ID); c.Revision != 2 {
		t.Fatal("already true repeated", c)
	}
	tags = append(tags, "merged")
	source = relationUpdate(t, s, owner, Update{ID: source.ID, Labels: &tags})
	if c := relationGet(t, s, target.ID); c.Revision != 2 {
		t.Fatal("OR switch repeated", c)
	}
	var count int
	if e = s.db.QueryRow("SELECT count(*) FROM relation_runs WHERE rule_id=?", r.ID).Scan(&count); e != nil || count != 1 {
		t.Fatal(count, e)
	}
	// Re-enter eligibility, but do not overwrite manually advanced target.
	status = "inbox"
	source = relationUpdate(t, s, owner, Update{ID: source.ID, Status: &status})
	status = "done"
	source = relationUpdate(t, s, owner, Update{ID: source.ID, Status: &status})
	rules, e := s.ListRelations(owner, source.ID)
	if e != nil || len(rules.Relations) != 1 || rules.Relations[0].LastOutcome != "target_condition_not_met" {
		t.Fatal(rules, e)
	}
	if _, e = s.Update(owner, Update{ID: source.ID, Status: &status, ExpectedRevision: v.ExpectedRevision}); !errors.Is(e, ErrConflict) {
		t.Fatal("stale source accepted", e)
	}
}
func TestRelationScopeAndAtomicRollback(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "alpha", "project:alpha")
	beta, _ := agent(t, s, "beta", "project:beta")
	source := relationPut(t, s, "Source", "inbox", "project:alpha")
	hidden := relationPut(t, s, "Private unrelated", "blocked", "project:beta")
	target := relationPut(t, s, "Scoped", "blocked", "project:alpha")
	secret := relationAdd(t, s, Relation{SourceID: source.ID, TargetID: hidden.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "inbox"}})
	relationAdd(t, s, Relation{SourceID: source.ID, TargetID: target.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "inbox"}})
	if _, e := s.CreateRelation(p, Relation{}); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if e := s.DisableRelation(p, secret.ID, source.ID); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	list, e := s.ListRelations(p, source.ID)
	if e != nil || len(list.Relations) != 1 || list.Relations[0].TargetID != target.ID || list.Relations[0].LastOutcome != "" || list.Relations[0].SourceStatus != "inbox" || list.Relations[0].TargetStatus != "blocked" {
		t.Fatal(list, e)
	}
	status := "done"
	v := Update{ID: source.ID, Status: &status, ExpectedRevision: &source.Revision, EventID: "complete:once"}
	if _, e = s.db.Exec("CREATE TRIGGER fail_relation BEFORE UPDATE ON cards WHEN NEW.id='" + target.ID + "' BEGIN SELECT RAISE(ABORT,'synthetic failed target'); END"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Update(p, v); e == nil {
		t.Fatal("failed cascade committed")
	}
	if c := relationGet(t, s, source.ID); c.Status != "inbox" || c.Revision != 1 {
		t.Fatal("source not rolled back", c)
	}
	if _, e = s.db.Exec("DROP TRIGGER fail_relation"); e != nil {
		t.Fatal(e)
	}
	relationUpdate(t, s, p, v)
	if c := relationGet(t, s, target.ID); c.Status != "inbox" {
		t.Fatal(c)
	}
	if c := relationGet(t, s, hidden.ID); c.Status != "blocked" {
		t.Fatal("unscoped action applied", c)
	}
	var outcome string
	if e = s.db.QueryRow("SELECT outcome FROM relation_runs WHERE rule_id=?", secret.ID).Scan(&outcome); e != nil || outcome != "scope_denied" {
		t.Fatal(outcome, e)
	}
	// Workflow labels with names matching access tags never expand visibility.
	source2 := relationPut(t, s, "Source two", "inbox", "project:alpha")
	relationAdd(t, s, Relation{SourceID: source2.ID, TargetID: target.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Add: []string{"project:beta"}}})
	relationUpdate(t, s, p, Update{ID: source2.ID, Status: &status})
	if c := relationGet(t, s, target.ID); contains(c.Tags, "project:beta") || !contains(c.Labels, "project:beta") {
		t.Fatal("label/access mixup", c)
	}
	if _, e = s.Get(beta, target.ID, 0, 10); !errors.Is(e, ErrNotFound) {
		t.Fatal("label granted visibility", e)
	}
}
func TestRelationRestartDisableAndNoRetroactiveTrigger(t *testing.T) {
	file := filepath.Join(t.TempDir(), "wall.db")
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
	source := relationPut(t, s, "Source", "done")
	target := relationPut(t, s, "Dependent", "blocked")
	r := relationAdd(t, s, Relation{SourceID: source.ID, TargetID: target.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "inbox"}})
	if c := relationGet(t, s, target.ID); c.Status != "blocked" {
		t.Fatal(c)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	s = open()
	defer s.Close()
	status := "inbox"
	source = relationUpdate(t, s, owner, Update{ID: source.ID, Status: &status})
	status = "done"
	source = relationUpdate(t, s, owner, Update{ID: source.ID, Status: &status})
	if c := relationGet(t, s, target.ID); c.Status != "inbox" {
		t.Fatal(c)
	}
	if e := s.DisableRelation(owner, r.ID, target.ID); e != nil {
		t.Fatal(e)
	}
	list, e := s.ListRelations(owner, source.ID)
	if e != nil || len(list.Relations) != 1 || list.Relations[0].Enabled || list.Relations[0].LastOutcome != "applied" {
		t.Fatal(list, e)
	}
}
func TestRelationOwnerFormAndMCPVisibility(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	cookie, session, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	_, token := agent(t, s, "alpha", "project:alpha")
	peer, _ := agent(t, s, "peer", "project:alpha")
	source := relationPut(t, s, "Source", "inbox", "project:alpha", "ready")
	target := relationPut(t, s, "Target", "blocked", "project:alpha")
	hidden := relationPut(t, s, "Hidden card", "blocked", "project:beta")
	relationAdd(t, s, Relation{SourceID: source.ID, TargetID: hidden.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "inbox"}})
	if _, e = s.Append(peer, target.ID, "private-secret-text", true, nil); e != nil {
		t.Fatal(e)
	}
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	defer server.Close()
	route := "/cards/" + source.ID + "/relations"
	form := url.Values{"csrf": {session.CSRF}, "rule_event": {strings.Repeat("b", 32)}, "direction": {"outgoing"}, "other": {base + "/cards/" + target.ID}, "all": {"ready, checks:passed"}, "none": {"hold"}, "any": {"approved,merged"}, "target_status": {"blocked"}, "set_status": {"inbox"}}
	req := httptest.NewRequest(http.MethodPost, route, strings.NewReader(form.Encode()))
	req.Header.Set("Origin", base)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	if w.Code != 303 {
		t.Fatalf("create relation HTTP %d %s", w.Code, w.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/cards/"+source.ID+"?tab=rules", nil)
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	w = httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	for _, needle := range []string{"Linked card actions", "Has ready", "Has checks:passed", "Not hold", "Any: approved, merged", "Waiting for conditions", "Set status: inbox"} {
		if !strings.Contains(w.Body.String(), needle) {
			t.Fatalf("missing %q in owner UI", needle)
		}
	}
	for _, tc := range []struct{ card, title, direction, status string }{
		{source.ID, target.Title, "Downstream rules", "blocked"},
		{target.ID, source.Title, "Upstream rules", "inbox"},
	} {
		req = httptest.NewRequest(http.MethodGet, "/cards/"+tc.card+"?tab=relationships", nil)
		req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		w = httptest.NewRecorder()
		app.Handler().ServeHTTP(w, req)
		if w.Code != 200 || !strings.Contains(w.Body.String(), tc.title) || !strings.Contains(w.Body.String(), tc.direction) || !strings.Contains(w.Body.String(), "state-pill "+tc.status) || strings.Contains(w.Body.String(), "private-secret-text") || strings.Contains(w.Body.String(), `data-wall-frame="rules"`) {
			t.Fatal("relationship view", w.Code, w.Body.String())
		}
	}
	// Verify the compact DSL form and error feedback, preserving the legacy
	// relation fixture for MCP scope assertions below.
	view, e := s.ListRelations(owner, source.ID)
	if e != nil || len(view.Relations) != 2 {
		t.Fatal(view, e)
	}
	var visible RelationView
	for _, v := range view.Relations {
		if v.TargetID == target.ID {
			visible = v
		}
	}
	if visible.RuleText == "" || !strings.Contains(visible.RuleText, "Source:") {
		t.Fatal(visible)
	}
	bad := url.Values{"csrf": {session.CSRF}, "rule_text": {"if\n - Source: Link.Host(github.com)\nthen\n - Target.SetStatus(inbox)"}}
	req = httptest.NewRequest(http.MethodPost, route+"/"+fmt.Sprint(visible.ID)+"/replace", strings.NewReader(bad.Encode()))
	req.Header.Set("Origin", base)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	w = httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "line 2") {
		t.Fatal(w.Code, w.Body.String())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mc := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	client, e := mc.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	result, e := client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_list_relations", Arguments: map[string]any{"id": source.ID}})
	if e != nil || result.IsError {
		t.Fatal(result, e)
	}
	b, e := json.Marshal(result.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	var list RelationList
	if e = json.Unmarshal(b, &list); e != nil || len(list.Relations) != 1 || list.Relations[0].TargetID != target.ID || strings.Contains(string(b), "private-secret-text") || strings.Contains(string(b), hidden.ID) {
		t.Fatal(string(b), e)
	}
}

func TestRelationPrerequisitesAcrossCardsAndDeferral(t *testing.T) {
	s, _ := newStore(t)
	first := relationPut(t, s, "First prerequisite", "inbox")
	second := relationPut(t, s, "Second prerequisite", "inbox")
	checklist := relationPut(t, s, "Checklist", "inbox", "hold")
	dependent, e := s.Put(owner, Put{Title: "Dependent", Status: "blocked", StatusReason: "Fixture waiting reason"})
	if e != nil {
		t.Fatal(e)
	}
	for _, x := range []struct{ id, label string }{{first.ID, "first:done"}, {second.ID, "second:done"}} {
		relationAdd(t, s, Relation{SourceID: x.id, TargetID: checklist.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Add: []string{x.label}}})
		relationAdd(t, s, Relation{SourceID: x.id, TargetID: checklist.ID, Condition: Condition{Status: "inbox"}, Action: RelationAction{Remove: []string{x.label}}})
	}
	relationAdd(t, s, Relation{SourceID: checklist.ID, TargetID: dependent.ID, Condition: Condition{All: []string{"first:done", "second:done"}, None: []string{"hold", "outcome:failed"}}, TargetCondition: Condition{Status: "blocked"}, Action: RelationAction{Status: "inbox"}})
	done, inbox := "done", "inbox"
	relationUpdate(t, s, owner, Update{ID: first.ID, Status: &done})
	relationUpdate(t, s, owner, Update{ID: first.ID, Status: &inbox})
	relationUpdate(t, s, owner, Update{ID: second.ID, Status: &done})
	if c := relationGet(t, s, checklist.ID); contains(c.Labels, "first:done") || !contains(c.Labels, "second:done") {
		t.Fatal("reopen not reflected", c)
	}
	relationUpdate(t, s, owner, Update{ID: first.ID, Status: &done})
	if c := relationGet(t, s, dependent.ID); c.Status != "blocked" {
		t.Fatal("hold ignored", c)
	}
	labels := []string{"first:done", "second:done", "outcome:failed"}
	relationUpdate(t, s, owner, Update{ID: checklist.ID, Labels: &labels})
	if c := relationGet(t, s, dependent.ID); c.Status != "blocked" {
		t.Fatal("failure ignored", c)
	}
	labels = []string{"first:done", "second:done"}
	relationUpdate(t, s, owner, Update{ID: checklist.ID, Labels: &labels})
	if c := relationGet(t, s, dependent.ID); c.Status != "inbox" || c.DeferUntil != dependent.DeferUntil || c.Revision != 2 {
		t.Fatal(c)
	}
}

func TestRelationV4MigrationPreservesExistingMetadataAndCursor(t *testing.T) {
	file := filepath.Join(t.TempDir(), "v4.db")
	db, e := sql.Open("sqlite", file)
	if e != nil {
		t.Fatal(e)
	}
	// Build the exact prior schema, including an existing cursor key and card.
	for _, ddl := range []string{schema, schemaV2, schemaV3, schemaV4} {
		if _, e = db.Exec(ddl); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = db.Exec("INSERT INTO change_cursor_key(id,secret) VALUES(1,randomblob(32)); INSERT INTO cards(id,title,status,link,namespace,external_id,created,updated) VALUES('existing','Existing card','blocked','','','',1,1); INSERT INTO tags VALUES('existing','project:alpha'); INSERT INTO card_changes(card_id,kind) VALUES('existing','card_created')"); e != nil {
		t.Fatal(e)
	}
	var key []byte
	if e = db.QueryRow("SELECT secret FROM change_cursor_key WHERE id=1").Scan(&key); e != nil {
		t.Fatal(e)
	}
	cursor, e := encodeChangeCursor(key, owner, changeCursor{after: 1})
	if e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	db, e = sql.Open("sqlite", file)
	if e != nil {
		t.Fatal(e)
	}
	s, e := OpenStore(db)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	old := relationGet(t, s, "existing")
	if old.Title != "Existing card" || old.Status != "blocked" || !contains(old.Tags, "project:alpha") || len(old.Labels) != 0 || old.Revision != 1 {
		t.Fatal(old)
	}
	labels := []string{"project:beta", "checks:passed"}
	c := relationUpdate(t, s, owner, Update{ID: old.ID, Labels: &labels})
	if c.Revision != 2 || !reflect.DeepEqual(c.Tags, old.Tags) {
		t.Fatal(c)
	}
	page, e := s.ListChanges(owner, ChangeFilter{Cursor: cursor})
	if e != nil || len(page.Changes) != 1 || page.Changes[0].Kind != "card_updated" {
		t.Fatal(page, e)
	}
}

func TestRelationshipFragmentTracksCurrentVisibleEndpointStatus(t *testing.T) {
	s, _ := newStore(t)
	source := relationPut(t, s, "Source", "inbox", "project:alpha")
	target := relationPut(t, s, "Downstream", "blocked", "project:alpha")
	relationAdd(t, s, Relation{SourceID: source.ID, TargetID: target.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "inbox"}})
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	_, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	r := httptest.NewRequest(http.MethodGet, "https://example.test/ws", nil)
	sub := fragmentSubscription{Path: "/cards/" + source.ID + "?tab=relationships", Generation: 7}
	before := app.renderWallFragment(r, session, sub)
	if before.Type != "fragment" || !strings.Contains(before.HTML, `state-pill blocked">blocked`) {
		t.Fatal(before.Type, before.HTML)
	}
	due := s.stamp() + 60000
	if _, e = s.Update(owner, Update{ID: target.ID, DeferUntil: &due}); e != nil {
		t.Fatal(e)
	}
	after := app.renderWallFragment(r, session, sub)
	if after.Type != "fragment" || after.Generation != 7 || !strings.Contains(after.HTML, `state-pill scheduled">scheduled`) {
		t.Fatal(after.Type, after.HTML)
	}
	if current := relationGet(t, s, source.ID); current.Status != "inbox" || current.Revision != source.Revision {
		t.Fatal("view changed task", current)
	}
	p, _ := agent(t, s, "scoped", "project:alpha")
	if e = s.Revoke(p.ID); e != nil {
		t.Fatal(e)
	}
	if list, e := s.ListRelations(p, source.ID); e == nil || len(list.Relations) != 0 {
		t.Fatal("revoked relation exposed", list, e)
	}
}
