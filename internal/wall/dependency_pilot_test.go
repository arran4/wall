package wall

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestScopedDependencyEvaluationChain(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-dependency-password"); e != nil {
		t.Fatal(e)
	}
	cookie, _, e := s.Login("synthetic-dependency-password")
	if e != nil {
		t.Fatal(e)
	}
	p, token := agent(t, s, "builder", "access:pilot")
	_, peer := agent(t, s, "peer", "access:pilot")
	_, outside := agent(t, s, "outside", "access:other")
	srv := httptest.NewUnstartedServer(nil)
	base := "http://" + srv.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	srv.Config.Handler = app.Handler()
	srv.Start()
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	connect := func(token string) *mcp.ClientSession {
		c, e := mcp.NewClient(&mcp.Implementation{Name: "synthetic dependency", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	a, b, o := connect(token), connect(peer), connect(outside)
	call := func(c *mcp.ClientSession, name string, args map[string]any, out any) {
		t.Helper()
		result, e := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || result == nil || result.IsError {
			t.Fatal(name, result, e)
		}
		raw, e := json.Marshal(result.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(raw, out); e != nil {
			t.Fatal(name, e)
		}
	}
	deny := func(c *mcp.ClientSession, name string, args map[string]any) {
		t.Helper()
		result, e := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e == nil && (result == nil || !result.IsError) {
			t.Fatal("unexpected permission", name, result)
		}
	}
	tools, e := a.ListTools(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	names := map[string]bool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = true
		if tool.Name == "wall_validate_relation_rule" && !strings.Contains(tool.Description, "Target.SetNextActor(assigned_agent)") {
			t.Fatal("missing discoverable routing", tool.Description)
		}
	}
	for _, name := range []string{"wall_validate_relation_rule", "wall_create_relation_rule", "wall_disable_own_relation", "wall_list_relations", "wall_update_card", "wall_set_post_done"} {
		if !names[name] {
			t.Fatal("missing", name)
		}
	}
	var guidance Guidance
	call(a, "wall_get_guidance", map[string]any{}, &guidance)
	if !strings.Contains(guidance.Defaults, "wall_create_relation_rule") || !strings.Contains(guidance.Defaults, "Target.SetNextActor(assigned_agent)") || !strings.Contains(guidance.Defaults, "single-source rule is not an all-of-graph barrier") {
		t.Fatal("missing guidance")
	}
	create := func(title, status, next, body string) Card {
		t.Helper()
		var c Card
		call(a, "wall_upsert_card", map[string]any{"title": title, "status": status, "status_reason": fixtureWaitingReason(status), "next_actor": next, "namespace": "access:pilot", "external_id": title, "tags": []string{"access:pilot"}, "labels": []string{"project:synthetic"}, "initial_kind": "action", "initial_post": body}, &c)
		if c.URL != base+"/cards/"+c.ID || c.Assignment == nil || c.Assignment.AgentID != p.ID {
			t.Fatal(c)
		}
		return c
	}
	fetch := func(c Card) Thread {
		var th Thread
		call(a, "wall_get_card", map[string]any{"id": c.ID}, &th)
		return th
	}
	src := create("Merge reviewed PR", "inbox", "owner", "Action for owner: merge the exact reviewed PR")
	eval := create("Evaluate release readiness", "blocked", "assigned_agent", "Agent: independently evaluate release readiness after merge")
	release := create("Publish if ready", "blocked", "owner", "Only publish after verified readiness and explicit decision")
	rule := "if\n - Source: Status(done)\n - Target: Status(blocked)\nthen\n - Target.SetStatus(inbox)\n - Target.SetNextActor(assigned_agent)"
	var normalized ruleTextArgs
	call(a, "wall_validate_relation_rule", map[string]any{"rule_text": rule}, &normalized)
	if !strings.Contains(normalized.RuleText, "SetNextActor") {
		t.Fatal(normalized)
	}
	createRule := func(from, to Card, event, rule string) Relation {
		t.Helper()
		var r, replay Relation
		args := map[string]any{"source_id": from.ID, "target_id": to.ID, "source_revision": from.Revision, "target_revision": to.Revision, "event_id": event, "rule_text": rule}
		call(a, "wall_create_relation_rule", args, &r)
		call(a, "wall_create_relation_rule", args, &replay)
		if r.ID == 0 || r.ID != replay.ID || r.SourceCardURL != from.URL || r.TargetCardURL != to.URL {
			t.Fatal(r, replay)
		}
		return r
	}
	first := createRule(src, eval, "merge-to-eval", rule)
	second := createRule(eval, release, "eval-to-release", strings.ReplaceAll(rule, "assigned_agent", "owner"))
	deny(b, "wall_disable_own_relation", map[string]any{"id": first.ID})
	deny(o, "wall_list_relations", map[string]any{"id": src.ID})
	deny(b, "wall_create_relation_rule", map[string]any{"source_id": src.ID, "target_id": eval.ID, "source_revision": src.Revision, "target_revision": eval.Revision, "event_id": "peer", "rule_text": rule})
	// An ordinary evidence label cannot substitute for actual status or verified action.
	var card Card
	call(a, "wall_update_card", map[string]any{"id": src.ID, "labels": []string{"project:synthetic", "merged"}, "expected_revision": src.Revision, "event_id": "report-only"}, &card)
	if fetch(eval).Card.Status != "blocked" {
		t.Fatal("label falsely unblocked")
	}
	closeAction := func(c Card, evidence string) {
		t.Helper()
		th := fetch(c)
		var r PostResolution
		call(a, "wall_set_post_done", map[string]any{"id": c.ID, "post_id": th.Posts[0].ID, "done": true, "evidence": evidence}, &r)
		if !r.Done || r.CardURL != c.URL {
			t.Fatal(r)
		}
		after := fetch(c).Card
		if after.Status != th.Card.Status || after.NextActor != th.Card.NextActor || after.OpenActions != 0 {
			t.Fatal("comment resolution changed lifecycle", after)
		}
		if fetch(eval).Card.Status != "blocked" && c.ID == src.ID {
			t.Fatal("comment resolution released evaluation")
		}
		if fetch(release).Card.Status != "blocked" {
			t.Fatal("comment resolution released dependent")
		}
		var closed Card
		call(a, "wall_update_card", map[string]any{"id": c.ID, "status": "done", "expected_revision": after.Revision, "event_id": "explicit-close:" + c.ID}, &closed)
		if closed.Status != "done" {
			t.Fatal(closed)
		}
	}
	closeAction(src, "Synthetic provider confirms the selected merge SHA")
	active := fetch(eval).Card
	if active.Status != "inbox" || active.NextActor != "assigned_agent" || active.OpenActions != 1 || fetch(release).Card.Status != "blocked" {
		t.Fatal("wrong intermediate route", active)
	}
	var queue Page
	call(a, "wall_list_cards", map[string]any{"status": "all", "search": "ActionFor(me)"}, &queue)
	if len(queue.Cards) != 1 || queue.Cards[0].ID != eval.ID {
		t.Fatal("wrong agent queue", queue)
	}
	call(b, "wall_list_cards", map[string]any{"status": "all", "search": "ActionFor(me)"}, &queue)
	if len(queue.Cards) != 0 {
		t.Fatal("peer received work")
	}
	var relations RelationList
	call(a, "wall_list_relations", map[string]any{"id": eval.ID}, &relations)
	if len(relations.Relations) != 2 {
		t.Fatal(relations)
	}
	for _, r := range relations.Relations {
		if r.ID == first.ID && r.LastOutcome != "applied" {
			t.Fatal("creator cannot read outcome", r)
		}
	}
	relations = RelationList{}
	call(b, "wall_list_relations", map[string]any{"id": eval.ID}, &relations)
	for _, r := range relations.Relations {
		if r.ID != 0 || r.CreatorID != "" || r.LastOutcome != "" {
			t.Fatal("peer audit leaked", r)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/cards/"+eval.ID+"?tab=relationships", nil)
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, needle := range []string{"Upstream rules", "Downstream rules", src.Title, release.Title, "Last action: applied", "Waiting for this card"} {
		if !strings.Contains(w.Body.String(), needle) {
			t.Fatal("missing owner relationship UI", needle)
		}
	}
	req = httptest.NewRequest(http.MethodGet, "/cards/"+eval.ID+"?tab=rules", nil)
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	w = httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Next actor: assigned_agent") || !strings.Contains(w.Body.String(), "Next actor: owner") {
		t.Fatal("missing rule routing UI", w.Code)
	}
	closeAction(eval, "Synthetic independent release readiness evaluation passed")
	ready := fetch(release).Card
	if ready.Status != "inbox" || ready.NextActor != "owner" || ready.OpenActions != 1 {
		t.Fatal("wrong release route", ready)
	}
	var disabled map[string]bool
	call(a, "wall_disable_own_relation", map[string]any{"id": second.ID}, &disabled)
	if !disabled["disabled"] {
		t.Fatal(disabled)
	}
	// An explicitly failed prerequisite does not satisfy a success rule;
	// owner reopen alone is also not completion.
	failed := create("Failed source", "inbox", "assigned_agent", "Attempt the operation")
	waiting := create("Still waiting", "blocked", "assigned_agent", "Evaluate only after success")
	createRule(failed, waiting, "failure-does-not-succeed", rule)
	failedStatus := "failed"
	if _, e = s.Update(owner, Update{ID: failed.ID, Status: &failedStatus, ExpectedRevision: &failed.Revision, StatusReason: "Synthetic permanent failure"}); e != nil {
		t.Fatal(e)
	}
	if fetch(waiting).Card.Status != "blocked" {
		t.Fatal("failed unblocked waiting")
	}
	reopen := "inbox"
	failed = fetch(failed).Card
	if _, e = s.Update(owner, Update{ID: failed.ID, Status: &reopen, ExpectedRevision: &failed.Revision}); e != nil {
		t.Fatal(e)
	}
	if fetch(waiting).Card.Status != "blocked" {
		t.Fatal("reopen unblocked waiting")
	}
	// An already successful source is not replayed by inserting a rule.
	later := create("Late dependent", "blocked", "assigned_agent", "Independently evaluate prior merge")
	createRule(fetch(src).Card, later, "late-rule", rule)
	if fetch(later).Card.Status != "blocked" {
		t.Fatal("retroactive replay")
	}

}
