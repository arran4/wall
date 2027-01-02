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

func TestWritableScopeTimerAndBlockerMCP(t *testing.T) {
	s, now := newStore(t)
	otherStore, _ := newStore(t)
	for i, store := range []*Store{s, otherStore} {
		if e := store.BootstrapAccount([]string{"synthetic-alice", "synthetic-bob"}[i], "synthetic-password-123"); e != nil {
			t.Fatal(e)
		}
	}
	writer, token := agent(t, s, "writer", "project:timer")
	assignee, peerToken := agent(t, s, "assigned", "project:timer")
	_, foreignToken := agent(t, otherStore, "foreign", "project:timer")
	_, invalidToken := agent(t, s, "unrelated", "project:other")
	_, readerToken, e := s.AddAgent("reader", []string{"project:timer"}, false)
	if e != nil {
		t.Fatal(e)
	}
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	tenantID := strings.Repeat("e", 32)
	a, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	other, e := NewApp(otherStore, Config{BaseURL: base, TenantID: tenantID})
	if e != nil {
		t.Fatal(e)
	}
	boundary, e := newTenantBoundary(a, map[string]*App{tenantID: other})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/t/") {
			boundary.serveProtocol(w, r)
			return
		}
		a.Handler().ServeHTTP(w, r)
	})
	server.Start()
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	connect := func(path, tok string) *mcp.ClientSession {
		t.Helper()
		c, e := mcp.NewClient(&mcp.Implementation{Name: "synthetic timer scope", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + path, HTTPClient: &http.Client{Transport: bearerTransport{tok}}, DisableStandaloneSSE: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	w := connect("/mcp", token)
	peer := connect("/mcp", peerToken)
	invalid := connect("/mcp", invalidToken)
	reader := connect("/mcp", readerToken)
	foreign := connect("/t/"+tenantID+"/mcp", foreignToken)
	call := func(c *mcp.ClientSession, name string, args any, dst any) {
		t.Helper()
		r, e := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || r.IsError {
			t.Fatal(name, r, e)
		}
		b, e := json.Marshal(r.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(b, dst); e != nil {
			t.Fatal(e)
		}
	}
	reject := func(c *mcp.ClientSession, name string, args any) {
		t.Helper()
		r, e := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e == nil && !r.IsError {
			t.Fatal("accepted", name, args)
		}
	}
	// Reproduce an assigned Gemini-style CI follow-up on an owner-routed
	// card through the public MCP entry point, rather than raw store calls.
	ciCard, e := s.Put(assignee, Put{Title: "CI follow-up", Namespace: "project:timer", ExternalID: "ci-followup", Tags: []string{"project:timer"}, NextActor: NextOwner})
	if e != nil {
		t.Fatal(e)
	}
	self := ScheduleInput{CardID: ciCard.ID, ExpectedRevision: ciCard.Revision, EventID: "ci-self-wake", DueMS: now.Add(time.Minute).UnixMilli(), Action: RelationAction{Status: "inbox"}}
	reject(w, "wall_schedule_card", self)
	reject(reader, "wall_schedule_card", self)
	var selfReceipt ScheduleReceipt
	call(peer, "wall_schedule_card", self, &selfReceipt)
	if selfReceipt.Card.Schedule == nil || selfReceipt.Card.Schedule.ReturnActor != NextAssignedAgent {
		t.Fatal(selfReceipt)
	}
	*now = now.Add(time.Minute)
	if ids, e := s.ProcessDueTimers(100); e != nil || len(ids) != 1 || ids[0] != ciCard.ID {
		t.Fatal(ids, e)
	}
	ciCard = relationGet(t, s, ciCard.ID)
	if ciCard.Status != "inbox" || ciCard.NextActor != NextAssignedAgent || ciCard.Assignment.AgentID != assignee.ID {
		t.Fatal(ciCard)
	}
	legacy := relationPut(t, s, "legacy unassigned", "inbox", "project:timer")
	args := ScheduleInput{CardID: legacy.ID, ExpectedRevision: legacy.Revision, EventID: "snooze", DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: NextOwner}}
	for _, c := range []*mcp.ClientSession{reader, invalid, foreign} {
		reject(c, "wall_schedule_card", args)
	}
	bad := args
	bad.Action.NextActor = NextAssignedAgent
	reject(w, "wall_schedule_card", bad)
	bad.Action.NextActor = ""
	reject(w, "wall_schedule_card", bad)
	var first, retry ScheduleReceipt
	call(w, "wall_schedule_card", args, &first)
	call(w, "wall_schedule_card", args, &retry)
	if first.TimerID != retry.TimerID || first.Card.Assignment != nil || first.Card.NextActor != NextOwner || first.Card.Status != "scheduled" {
		t.Fatal(first, retry)
	}
	stale := args
	stale.EventID = "stale"
	reject(w, "wall_schedule_card", stale)
	*now = now.Add(time.Hour)
	if ids, e := s.ProcessDueTimers(100); e != nil || len(ids) != 1 || ids[0] != legacy.ID {
		t.Fatal(ids, e)
	}
	if ids, e := s.ProcessDueTimers(100); e != nil || len(ids) != 0 {
		t.Fatal(ids, e)
	}
	legacy = relationGet(t, s, legacy.ID)
	if legacy.Status != "inbox" || legacy.NextActor != NextOwner || legacy.Assignment != nil {
		t.Fatal(legacy)
	}
	// Native status and reason, including reason correction without pretending
	// an existing blocked card changed workflow state.
	var blocked Card
	update := map[string]any{"id": legacy.ID, "expected_revision": legacy.Revision, "event_id": "block", "status": "blocked", "next_actor": "owner", "status_reason": "Waiting for prerequisite"}
	for _, c := range []*mcp.ClientSession{reader, invalid, foreign} {
		reject(c, "wall_update_card", update)
	}
	call(w, "wall_update_card", update, &blocked)
	if blocked.Status != "blocked" || blocked.StatusReason != "Waiting for prerequisite" || blocked.Assignment != nil {
		t.Fatal(blocked)
	}
	update["expected_revision"] = blocked.Revision
	update["event_id"] = "reason"
	update["status_reason"] = "Waiting for upstream release"
	call(w, "wall_update_card", update, &blocked)
	if blocked.StatusReason != "Waiting for upstream release" {
		t.Fatal(blocked)
	}
	blockedTimer := ScheduleInput{CardID: legacy.ID, ExpectedRevision: blocked.Revision, EventID: "blocked-recheck", DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "blocked"}}
	var check ScheduleReceipt
	call(w, "wall_schedule_card", blockedTimer, &check)
	*now = now.Add(time.Hour)
	if ids, e := s.ProcessDueTimers(100); e != nil || len(ids) != 1 {
		t.Fatal(ids, e)
	}
	blocked = relationGet(t, s, legacy.ID)
	if blocked.Status != "blocked" || blocked.StatusReason != "Waiting for upstream release" {
		t.Fatal(blocked)
	}
	// A peer may manage a timer while retaining the real responsible agent.
	assigned, e := s.Put(assignee, Put{Title: "Assigned", Namespace: "project:timer", ExternalID: "assigned", Tags: []string{"project:timer"}, NextActor: NextAssignedAgent})
	if e != nil {
		t.Fatal(e)
	}
	owned, e := s.ScheduleCard(owner, ScheduleInput{CardID: assigned.ID, ExpectedRevision: assigned.Revision, EventID: "owner-timer", DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: NextAssignedAgent, Add: []string{"due"}}})
	if e != nil {
		t.Fatal(e)
	}
	// Existing writer scope also allows cancelling an owner-created timer.
	ownerCancel := CancelScheduleInput{CardID: assigned.ID, ExpectedRevision: owned.Card.Revision, EventID: "cancel-owner"}
	for _, c := range []*mcp.ClientSession{reader, invalid, foreign} {
		reject(c, "wall_cancel_schedule", ownerCancel)
	}
	var ownerReturned Card
	call(w, "wall_cancel_schedule", ownerCancel, &ownerReturned)
	if ownerReturned.Assignment != nil || ownerReturned.NextActor != NextAssignedAgent || contains(ownerReturned.Labels, "due") {
		t.Fatal(ownerReturned)
	}
	owned, e = s.ScheduleCard(owner, ScheduleInput{CardID: assigned.ID, ExpectedRevision: ownerReturned.Revision, EventID: "owner-timer-2", DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: NextAssignedAgent}})
	if e != nil {
		t.Fatal(e)
	}
	incoming := ScheduleInput{CardID: assigned.ID, ExpectedRevision: owned.Card.Revision, EventID: "replace", DueMS: now.Add(2 * time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: NextOwner}}
	reject(w, "wall_schedule_card", incoming)
	incoming.Action.NextActor = NextAssignedAgent
	var replaced ScheduleReceipt
	call(w, "wall_schedule_card", incoming, &replaced)
	if replaced.Card.Assignment != nil || replaced.Card.NextActor != NextAssignedAgent || replaced.TimerID == owned.TimerID {
		t.Fatal(replaced)
	}
	cancelArgs := CancelScheduleInput{CardID: assigned.ID, ExpectedRevision: replaced.Card.Revision, EventID: "cancel"}
	var restored Card
	call(peer, "wall_cancel_schedule", cancelArgs, &restored)
	if restored.NextActor != NextAssignedAgent || restored.Assignment == nil || restored.Assignment.AgentID != assignee.ID || restored.Status != "inbox" {
		t.Fatal(restored)
	}
	incoming.ExpectedRevision = restored.Revision
	incoming.EventID = "revoked"
	incoming.DueMS = now.Add(time.Hour).UnixMilli()
	call(w, "wall_schedule_card", incoming, &replaced)
	if _, e = s.db.Exec("UPDATE agents SET revoked=1 WHERE id=?", writer.ID); e != nil {
		t.Fatal(e)
	}
	*now = now.Add(time.Hour)
	if ids, e := s.ProcessDueTimers(100); e != nil || len(ids) != 1 {
		t.Fatal(ids, e)
	}
	current := relationGet(t, s, assigned.ID)
	if current.Status != "scheduled" || current.Schedule == nil || current.Schedule.State != "needs_review" || current.Assignment.AgentID != assignee.ID {
		t.Fatal(current)
	}
	// Do not blindly execute an invalid/revoked creator's return.
	cancelArgs = CancelScheduleInput{CardID: assigned.ID, ExpectedRevision: current.Revision, EventID: "recover"}
	reject(peer, "wall_cancel_schedule", cancelArgs)
	cancelArgs.Action = RelationAction{Status: "inbox", NextActor: NextAssignedAgent}
	call(peer, "wall_cancel_schedule", cancelArgs, &restored)
	if restored.NextActor != NextAssignedAgent || restored.Assignment.AgentID != assignee.ID || restored.Status != "inbox" {
		t.Fatal(restored)
	}
	for _, status := range []string{"hold", "done", "failed", "skipped", "abandoned"} {
		card, e := s.Put(owner, Put{Title: "protected " + status, Status: status, StatusReason: "synthetic", Tags: []string{"project:timer"}})
		if e != nil {
			t.Fatal(e)
		}
		reject(peer, "wall_schedule_card", ScheduleInput{CardID: card.ID, ExpectedRevision: card.Revision, EventID: "protected-" + status, DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox"}})
	}
}
