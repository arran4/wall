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

func TestDeclarativePrerequisitesSDK(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-prerequisite-password"); e != nil {
		t.Fatal(e)
	}
	cookie, _, e := s.Login("synthetic-prerequisite-password")
	if e != nil {
		t.Fatal(e)
	}
	p, token := agent(t, s, "builder", "access:pilot")
	_, peerToken := agent(t, s, "peer", "access:pilot")
	_, outsideToken := agent(t, s, "outside", "access:other")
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
		c, e := mcp.NewClient(&mcp.Implementation{Name: "synthetic prerequisites", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	a, b, peer := connect(token), connect(outsideToken), connect(peerToken)
	call := func(c *mcp.ClientSession, n string, args map[string]any, out any) {
		t.Helper()
		r, e := c.CallTool(ctx, &mcp.CallToolParams{Name: n, Arguments: args})
		if e != nil || r == nil || r.IsError {
			t.Fatal(n, r, e)
		}
		raw, e := json.Marshal(r.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(raw, out); e != nil {
			t.Fatal(e)
		}
	}
	deny := func(c *mcp.ClientSession, n string, args map[string]any) {
		t.Helper()
		r, e := c.CallTool(ctx, &mcp.CallToolParams{Name: n, Arguments: args})
		if e == nil && (r == nil || !r.IsError) {
			t.Fatal("unexpected success", n, r)
		}
	}
	create := func(name string, d any) Card {
		t.Helper()
		args := map[string]any{"title": name, "next_actor": "assigned_agent", "namespace": "access:pilot", "external_id": name, "tags": []string{"access:pilot"}, "initial_kind": "action", "initial_post": "Verify work before completion."}
		if d != nil {
			args["prerequisites"] = d
			args["event_id"] = "create:" + name
		}
		var c Card
		call(a, "wall_upsert_card", args, &c)
		return c
	}
	get := func(c Card) Thread {
		t.Helper()
		var th Thread
		call(a, "wall_get_card", map[string]any{"id": c.ID}, &th)
		return th
	}
	done := func(c Card) {
		t.Helper()
		th := get(c)
		var res PostResolution
		call(a, "wall_set_post_done", map[string]any{"id": c.ID, "post_id": th.Posts[0].ID, "done": true, "evidence": "Synthetic independent verification passed."}, &res)
		after := get(c).Card
		if !res.Done || after.Status != th.Card.Status || after.NextActor != th.Card.NextActor || after.OpenActions != 0 {
			t.Fatal("comment resolution changed card", after)
		}
		var closed Card
		call(a, "wall_update_card", map[string]any{"id": c.ID, "status": "done", "expected_revision": after.Revision, "event_id": "explicit-close:" + c.ID}, &closed)
		if closed.Status != "done" {
			t.Fatal(closed)
		}
	}
	src1, src2 := create("first", nil), create("second", nil)
	dec := PrerequisiteDeclaration{Operation: "create", All: []PrerequisiteSource{{ID: src1.ID, ExpectedRevision: src1.Revision}, {ID: src2.ID, ExpectedRevision: src2.Revision}}, OnSuccess: RelationAction{Status: "inbox", NextActor: NextAssignedAgent}}
	target := create("dependent", dec)
	if target.Status != "blocked" {
		t.Fatal(target)
	}
	th := get(target)
	if len(th.Prerequisites) != 1 || len(th.Prerequisites[0].Members) != 2 || th.Prerequisites[0].Satisfied != 0 {
		t.Fatal(th.Prerequisites)
	}
	g := th.Prerequisites[0]
	if g.TargetURL != base+"/cards/"+target.ID || g.Members[0].SourceCardURL == "" || g.Members[0].ID == 0 {
		t.Fatal(g)
	}
	var granular RelationList
	call(a, "wall_list_relations", map[string]any{"id": target.ID}, &granular)
	if len(granular.Relations) != 2 || granular.Relations[0].GroupID != g.ID || granular.Relations[0].ID != g.Members[0].ID {
		t.Fatal(granular)
	}
	req := httptest.NewRequest(http.MethodGet, "/cards/"+target.ID+"?tab=relationships", nil)
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "0 of 2 conditions satisfied") || !strings.Contains(w.Body.String(), "first") || !strings.Contains(w.Body.String(), "Awaiting prerequisites") {
		t.Fatal("missing aggregate UI", w.Code)
	}

	deny(b, "wall_get_card", map[string]any{"id": target.ID})
	done(src1)
	th = get(target)
	if th.Card.Status != "blocked" || th.Prerequisites[0].Satisfied != 1 {
		t.Fatal(th)
	}
	done(src2)
	th = get(target)
	if th.Card.Status != "inbox" || th.Card.NextActor != NextAssignedAgent || !th.Prerequisites[0].Released || th.Prerequisites[0].Satisfied != 2 || th.Card.OpenActions != 1 {
		t.Fatal(th)
	}
	src1 = get(src1).Card
	title := "reopened"
	inbox := "inbox"
	if _, e = s.Update(owner, Update{ID: src1.ID, Status: &inbox, Title: &title, ExpectedRevision: &src1.Revision}); e != nil {
		t.Fatal(e)
	}
	th = get(target)
	if th.Card.Status != "inbox" || !th.Prerequisites[0].ReviewRequired {
		t.Fatal(th)
	}
	// Corrected typed declaration on existing card must use current source and
	// target revisions. A stale member must roll back unrelated title updates.
	updateTitle := "must roll back"
	target = th.Card
	stale := dec
	stale.Operation = "replace"
	stale.GroupID = g.ID
	deny(a, "wall_update_card", map[string]any{"id": target.ID, "expected_revision": target.Revision, "event_id": "stale", "title": updateTitle, "prerequisites": stale})
	th = get(target)
	if th.Card.Title == updateTitle || th.Card.Revision != target.Revision || th.Prerequisites[0].ID != g.ID {
		t.Fatal(th)
	}
	fresh := PrerequisiteDeclaration{Operation: "replace", GroupID: g.ID, All: []PrerequisiteSource{{ID: src1.ID, ExpectedRevision: get(src1).Card.Revision}}, OnSuccess: dec.OnSuccess}
	args := map[string]any{"id": target.ID, "expected_revision": target.Revision, "event_id": "replace", "prerequisites": fresh}
	var changed, replay Card
	call(a, "wall_update_card", args, &changed)
	call(a, "wall_update_card", args, &replay)
	if changed.Revision != replay.Revision || changed.Status != "blocked" || get(changed).Prerequisites[0].ID != g.ID {
		t.Fatal(changed, replay)
	}
	args["title"] = "different"
	deny(a, "wall_update_card", args)
	// Owner granular customization retains group identity and changes only
	// this generated member, not a separately authored generic rule.
	th = get(target)
	member := th.Prerequisites[0].Members[0]
	if _, invalidErr := s.ReplaceRelation(owner, member.ID, target.ID, formatRuleDSL(Condition{Status: "done"}, Condition{Status: "blocked"}, dec.OnSuccess, &RelationInvalidation{AfterApplied: true}), th.Card.Revision); invalidErr == nil {
		t.Fatal("group member accepted invalidation")
	}
	if _, e = s.ReplaceRelation(owner, member.ID, target.ID, formatRuleDSL(Condition{Status: "done", All: []string{"qualified"}}, Condition{Status: "blocked"}, dec.OnSuccess), th.Card.Revision); e != nil {
		t.Fatal(e)
	}
	th = get(target)
	if !th.Prerequisites[0].Customized || th.Prerequisites[0].ID != g.ID || th.Prerequisites[0].Members[0].ID == member.ID {
		t.Fatal(th)
	}
	// Manual Hold must detach pending group release; completing a source no
	// longer changes owner-managed work.
	hold := "hold"
	if _, e = s.Update(owner, Update{ID: target.ID, Status: &hold, StatusReason: "Fixture owner review", ExpectedRevision: &th.Card.Revision}); e != nil {
		t.Fatal(e)
	}
	th = get(target)
	if !th.Prerequisites[0].Overridden || th.Card.Status != "hold" {
		t.Fatal(th)
	}
	// Clear selects only this declaration and leaves actual state alone.
	clear := PrerequisiteDeclaration{Operation: "clear", GroupID: g.ID}
	if _, e = s.Update(owner, Update{ID: target.ID, ExpectedRevision: &th.Card.Revision, Prerequisites: &clear}); e != nil {
		t.Fatal(e)
	}
	th = get(target)
	if len(th.Prerequisites) != 0 || th.Card.Status != "hold" {
		t.Fatal(th)
	}
	// Already-successful source skips an artificial Blocked interval. A direct
	// create replay reuses the same card/edges despite the source's later revision.
	already := PrerequisiteDeclaration{Operation: "create", All: []PrerequisiteSource{{ID: src2.ID, ExpectedRevision: get(src2).Card.Revision}}, OnSuccess: dec.OnSuccess}
	ready := create("already verified", already)
	if ready.Status != "inbox" || !get(ready).Prerequisites[0].Released {
		t.Fatal(ready)
	}
	history, e := s.StatusHistory(owner, ready.ID, 50)
	if e != nil {
		t.Fatal(e)
	}
	for _, h := range history {
		if h.To == "blocked" {
			t.Fatal("invented Blocked interval", history)
		}
	}
	again := create("already verified", already)
	if ready.ID != again.ID || len(get(again).Prerequisites) != 1 {
		t.Fatal(again)
	}
	deny(a, "wall_upsert_card", map[string]any{"title": "modified create", "next_actor": "assigned_agent", "namespace": "access:pilot", "external_id": "already verified", "tags": []string{"access:pilot"}, "initial_kind": "action", "initial_post": "Verify work before completion.", "prerequisites": already, "event_id": "create:already verified"})
	// A terminal waiver is distinct from Done and must be accepted explicitly.
	waived := create("waived source", nil)
	skipped := "skipped"
	if _, e = s.Update(owner, Update{ID: waived.ID, Status: &skipped, StatusReason: "Optional alternative accepted", ExpectedRevision: &waived.Revision}); e != nil {
		t.Fatal(e)
	}
	waived = get(waived).Card
	waiver := PrerequisiteDeclaration{Operation: "create", All: []PrerequisiteSource{{ID: waived.ID, ExpectedRevision: waived.Revision}}, OnSuccess: dec.OnSuccess}
	strict := create("strict waiver", waiver)
	if strict.Status != "blocked" {
		t.Fatal(strict)
	}
	waiver.All[0].AcceptSkipped = true
	optional := create("accepted waiver", waiver)
	if optional.Status != "inbox" {
		t.Fatal(optional)
	}
	// Existing generic edge participates in cycle detection. A declaration
	// rejected for a cycle must not change target metadata.
	cycleA, cycleB := create("cycle A", nil), create("cycle B", nil)
	if _, e = s.CreateRelation(owner, Relation{SourceID: cycleA.ID, TargetID: cycleB.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "inbox"}}); e != nil {
		t.Fatal(e)
	}
	cycle := PrerequisiteDeclaration{Operation: "create", All: []PrerequisiteSource{{ID: cycleB.ID, ExpectedRevision: cycleB.Revision}}, OnSuccess: RelationAction{Status: "inbox", NextActor: NextOwner}}
	deny(a, "wall_update_card", map[string]any{"id": cycleA.ID, "expected_revision": cycleA.Revision, "event_id": "cycle", "prerequisites": cycle})
	if get(cycleA).Card.Revision != cycleA.Revision {
		t.Fatal("cycle changed target")
	}

	// Scope denial and batch rollback must not leave a card, rule, or receipt.
	hidden := relationPut(t, s, "hidden prerequisite", "inbox", "access:other")
	beforeCount := 0
	if e = s.db.QueryRow("SELECT count(*) FROM relation_groups").Scan(&beforeCount); e != nil {
		t.Fatal(e)
	}
	hiddenDec := PrerequisiteDeclaration{Operation: "create", All: []PrerequisiteSource{{ID: hidden.ID, ExpectedRevision: hidden.Revision}}, OnSuccess: dec.OnSuccess}
	deny(a, "wall_upsert_card", map[string]any{"title": "bad group", "next_actor": "assigned_agent", "namespace": "access:pilot", "external_id": "bad group", "tags": []string{"access:pilot"}, "initial_kind": "action", "initial_post": "Verify work", "prerequisites": hiddenDec, "event_id": "hidden"})
	if _, e = s.db.Exec("CREATE TRIGGER fail_group_batch_post BEFORE INSERT ON posts WHEN NEW.body='forced group rollback' BEGIN SELECT RAISE(ABORT,'forced'); END"); e != nil {
		t.Fatal(e)
	}
	batch := map[string]any{"items": []any{map[string]any{"event_id": "batch-rollback", "namespace": "access:pilot", "external_id": "batch fail", "create": map[string]any{"title": "batch fail", "next_actor": "assigned_agent", "initial_post": "Verify", "initial_kind": "action", "tags": []string{"access:pilot"}, "prerequisites": already}, "posts": []any{map[string]any{"body": "forced group rollback", "agent_note": false, "kind": "information"}}}}}
	var receipt CardBatchReceipt
	call(a, "wall_apply_card_batch", batch, &receipt)
	if len(receipt.Items) != 1 || receipt.Items[0].Status != "error" {
		t.Fatal(receipt)
	}
	var afterCount int
	if e = s.db.QueryRow("SELECT count(*) FROM relation_groups").Scan(&afterCount); e != nil || afterCount != beforeCount {
		t.Fatal(afterCount, beforeCount, e)
	}
	// Grant changes after creation redact all group membership from peers and
	// prevent a revoked creator from causing automatic release.
	revSrc := create("revocation source", nil)
	revDec := PrerequisiteDeclaration{Operation: "create", All: []PrerequisiteSource{{ID: revSrc.ID, ExpectedRevision: revSrc.Revision}}, OnSuccess: dec.OnSuccess}
	revTarget := create("revocation dependent", revDec)
	tags := []string{"access:pilot", "access:other"}
	if _, e = s.Update(owner, Update{ID: revTarget.ID, Tags: &tags, ExpectedRevision: &revTarget.Revision}); e != nil {
		t.Fatal(e)
	}
	var scoped Thread
	call(b, "wall_get_card", map[string]any{"id": revTarget.ID}, &scoped)
	if len(scoped.Prerequisites) != 0 {
		t.Fatal("hidden member leaked", scoped.Prerequisites)
	}
	if e = s.Revoke(p.ID); e != nil {
		t.Fatal(e)
	}
	// Resolve source by owner; existing agent token can no longer act.
	revTh, e := s.Get(owner, revSrc.ID, 0, 100)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.SetPostDoneWithEvidence(owner, revSrc.ID, revTh.Posts[0].ID, true, "Synthetic verified outcome"); e != nil {
		t.Fatal(e)
	}
	var visible Thread
	call(peer, "wall_get_card", map[string]any{"id": revTarget.ID}, &visible)
	if visible.Card.Status != "blocked" {
		t.Fatal("revoked creator released", visible)
	}

}
