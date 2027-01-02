package wall

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func v22Store(t *testing.T) (*Store, *time.Time) { t.Helper(); return newStore(t) }
func TestTimedActionBeforeAtAfterAndIdempotence(t *testing.T) {
	s, now := v22Store(t)
	a, _ := agent(t, s, "agent A", "access:a")
	b, _ := agent(t, s, "agent B", "access:b")
	c, e := s.Put(a, Put{Title: "scheduled test", Tags: []string{"access:a"}, Namespace: "access:a", ExternalID: "scheduled-test", NextActor: NextAssignedAgent})
	if e != nil {
		t.Fatal(e)
	}
	in := ScheduleInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: "schedule-1", DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox", Add: []string{"due"}}}
	x, e := s.ScheduleCard(a, in)
	if e != nil || x.Card.Status != "scheduled" || x.Card.DeferUntil != in.DueMS {
		t.Fatal(x, e)
	}
	if _, e = s.ScheduleCard(b, in); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	before, e := s.ProcessDueTimers(100)
	if e != nil || len(before) != 0 {
		t.Fatal(before, e)
	}
	*now = now.Add(time.Hour)
	due, e := s.ProcessDueTimers(100)
	if e != nil || len(due) != 1 || due[0] != c.ID {
		t.Fatal(due, e)
	}
	after := relationGet(t, s, c.ID)
	if after.Status != "inbox" || after.DeferUntil != 0 || !contains(after.Labels, "due") {
		t.Fatal(after)
	}
	retry, e := s.ScheduleCard(a, in)
	if e != nil || retry.TimerID != x.TimerID {
		t.Fatal(retry, e)
	}
	if again, e := s.ProcessDueTimers(100); e != nil || len(again) != 0 {
		t.Fatal(again, e)
	}
	page, e := s.List(a, Filter{Search: "=Status(inbox)"})
	if e != nil || len(page.Cards) != 1 {
		t.Fatal(page, e)
	}
	audit, e := s.TimerAudit(owner, 100)
	if e != nil || len(audit) != 0 {
		t.Fatal(audit, e)
	}
}
func TestTimedActionCancelRescheduleAndRevocation(t *testing.T) {
	s, now := v22Store(t)
	a, _ := agent(t, s, "agent A", "access:a")
	c, e := s.Put(a, Put{Title: "scheduled test", Tags: []string{"access:a"}, Namespace: "access:a", ExternalID: "scheduled-test", NextActor: NextAssignedAgent})
	if e != nil {
		t.Fatal(e)
	}
	in := ScheduleInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: "schedule-1", DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox"}}
	x, e := s.ScheduleCard(a, in)
	if e != nil {
		t.Fatal(e)
	}
	in.ExpectedRevision = x.Card.Revision
	in.EventID = "schedule-2"
	in.DueMS = now.Add(2 * time.Hour).UnixMilli()
	y, e := s.ScheduleCard(a, in)
	if e != nil || y.TimerID == x.TimerID {
		t.Fatal(y, e)
	}
	*now = now.Add(time.Hour)
	if ids, e := s.ProcessDueTimers(10); e != nil || len(ids) != 0 {
		t.Fatal(ids, e)
	}
	deferred := "deferred"
	if _, e = s.Update(owner, Update{ID: c.ID, ExpectedRevision: &y.Card.Revision, Status: &deferred, StatusReason: "Fixture owner review"}); e != nil {
		t.Fatal(e)
	}
	*now = now.Add(2 * time.Hour)
	if ids, e := s.ProcessDueTimers(10); e != nil || len(ids) != 0 {
		t.Fatal(ids, e)
	}
	parked := relationGet(t, s, c.ID)
	if parked.Status != "hold" || parked.DeferUntil != 0 {
		t.Fatal(parked)
	}
	inbox := "inbox"
	parked, e = s.Update(owner, Update{ID: c.ID, Status: &inbox, ExpectedRevision: &parked.Revision})
	if e != nil {
		t.Fatal(e)
	}
	in.ExpectedRevision = parked.Revision
	in.EventID = "schedule-3"
	in.DueMS = now.Add(time.Hour).UnixMilli()
	z, e := s.ScheduleCard(a, in)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("UPDATE agents SET revoked=1 WHERE id=?", a.ID); e != nil {
		t.Fatal(e)
	}
	*now = now.Add(time.Hour)
	if ids, e := s.ProcessDueTimers(10); e != nil || len(ids) != 1 {
		t.Fatal(ids, e)
	}
	audit, e := s.TimerAudit(owner, 10)
	if e != nil || len(audit) != 1 || audit[0].TimerID != z.TimerID {
		t.Fatal(audit, e)
	}
	current := relationGet(t, s, c.ID)
	if current.Status != "scheduled" || current.DeferUntil != in.DueMS || current.Schedule == nil || current.Schedule.State != "needs_review" {
		t.Fatal(current)
	}
	cancel, e := s.CancelSchedule(owner, CancelScheduleInput{CardID: c.ID, ExpectedRevision: current.Revision, EventID: "cancel", Action: RelationAction{Status: "blocked", StatusReason: "Fixture waiting reason", NextActor: NextOwner}})
	if e != nil || cancel.Status != "blocked" {
		t.Fatal(cancel, e)
	}
}

func TestTimedActionMigratesLegacyDatesWithoutGuessing(t *testing.T) {
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	now := time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)
	tx, e := db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	if e = applyLegacy(tx, 0, legacySchemaVersion, false); e != nil {
		t.Fatal(e)
	}
	if _, e = tx.Exec("PRAGMA user_version=17"); e != nil {
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	for _, status := range []string{"inbox", "blocked", "scheduled", "done"} {
		if _, e = db.Exec("INSERT INTO cards(id,title,status,namespace,external_id,created,updated,defer_until) VALUES(?,?,?,?,?,?,?,?)", status, status, status, "", "", 1, 2, now.Add(time.Hour).UnixMilli()); e != nil {
			t.Fatal(e)
		}
	}
	s, e := OpenStore(db, func() time.Time { return now })
	if e != nil {
		t.Fatal(e)
	}
	for _, status := range []string{"inbox", "blocked", "scheduled", "done"} {
		var state string
		var due int64
		if e = s.db.QueryRow("SELECT state,due_ms FROM timed_actions WHERE card_id=?", status).Scan(&state, &due); e != nil || due != now.Add(time.Hour).UnixMilli() {
			t.Fatal(status, state, due, e)
		}
		want := map[string]string{"inbox": "pending", "blocked": "pending", "scheduled": "needs_review", "done": "cancelled"}[status]
		if state != want {
			t.Fatal(status, state)
		}
	}
	audit, e := s.TimerAudit(owner, 100)
	if e != nil || len(audit) != 1 || audit[0].TimerID != "legacy-scheduled" || audit[0].DueMS != now.Add(time.Hour).UnixMilli() || !strings.Contains(audit[0].Issue, "timestamp preserved") || audit[0].ReturnStatus != "" || audit[0].ReturnActor != "" {
		t.Fatal("legacy audit lost parsed time or missing destination", audit, e)
	}
	now = now.Add(time.Hour)
	ids, e := s.ProcessDueTimers(100)
	if e != nil || len(ids) != 2 {
		t.Fatal(ids, e)
	}
	for _, status := range []string{"inbox", "blocked", "scheduled", "done"} {
		var got string
		if e = s.db.QueryRow("SELECT status FROM cards WHERE id=?", status).Scan(&got); e != nil || got != status {
			t.Fatal(status, got, e)
		}
	}
}
func TestTimedActionDueUsesSharedRelationAndChangeFeed(t *testing.T) {
	s, now := v22Store(t)
	a, _ := agent(t, s, "agent A", "access:a")
	src, e := s.Put(a, Put{Title: "due source", Tags: []string{"access:a"}, Namespace: "access:a", ExternalID: "due-source", NextActor: NextAssignedAgent})
	if e != nil {
		t.Fatal(e)
	}
	dst, e := s.Put(owner, Put{Title: "waiting", Tags: []string{"access:a"}, Status: "blocked", StatusReason: "Fixture waiting reason"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.CreateRelation(owner, Relation{SourceID: src.ID, TargetID: dst.ID, Condition: Condition{All: []string{"due"}}, Action: RelationAction{Status: "inbox"}}); e != nil {
		t.Fatal(e)
	}
	x, e := s.ScheduleCard(a, ScheduleInput{CardID: src.ID, ExpectedRevision: src.Revision, EventID: "schedule", DueMS: now.Add(time.Minute).UnixMilli(), Action: RelationAction{Status: "inbox", Add: []string{"due"}}})
	if e != nil {
		t.Fatal(e)
	}
	*now = now.Add(time.Minute)
	if ids, e := s.ProcessDueTimers(10); e != nil || len(ids) != 1 {
		t.Fatal(ids, e)
	}
	if out := relationGet(t, s, dst.ID); out.Status != "inbox" {
		t.Fatal(out)
	}
	if got := relationGet(t, s, src.ID); got.Revision <= x.Card.Revision {
		t.Fatal(got)
	}
	history, e := s.ListTimedActions(a, src.ID, 10)
	if e != nil || len(history) != 1 || history[0].State != "applied" {
		t.Fatal(history, e)
	}
}

func TestHoldCanonicalCompatibilityAndExplicitOwnerResume(t *testing.T) {
	s, now := v22Store(t)
	a, _ := agent(t, s, "agent A", "access:a")
	c, e := s.Put(owner, Put{Title: "parked", Status: "deferred", StatusReason: "Fixture owner review", Tags: []string{"access:a"}})
	if e != nil || c.Status != "hold" || c.DeferUntil != 0 {
		t.Fatal(c, e)
	}
	if _, e = s.db.Exec("UPDATE cards SET status='deferred' WHERE id=?", c.ID); e == nil {
		t.Fatal("duplicate stored status accepted")
	}
	for _, f := range []Filter{
		{Status: "hold"}, {Status: "deferred"}, {Deferred: true}, {Status: "all", Search: "=Status(hold)"}, {Status: "all", Search: "=Status(deferred)"}, {Status: "all", Search: "=Deferred()"},
	} {
		result, e := s.List(a, f)
		if e != nil || len(result.Cards) != 1 || result.Cards[0].Status != "hold" {
			t.Fatal(f, result, e)
		}
	}
	formula, _, e := canonicalCardSearch("=Deferred() OrderBy(Deferred, desc)")
	if e != nil || formula != "status(\"hold\")" {
		t.Fatal(formula, e)
	}
	inbox := "inbox"
	if _, e = s.Update(a, Update{ID: c.ID, Status: &inbox, ExpectedRevision: &c.Revision}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if _, e = s.ScheduleCard(a, ScheduleInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: "agent-tries-resume", DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox"}}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if _, e = s.AppendEventWithMetadata(a, c.ID, "new actionable comment", false, nil, "action", PostMetadata{Kind: CommentAction}); e != nil {
		t.Fatal(e)
	}
	c = relationGet(t, s, c.ID)
	if c.Status != "hold" {
		t.Fatal(c)
	}
	audit, e := s.TimerAudit(owner, 10)
	if e != nil || len(audit) != 0 {
		t.Fatal(audit, e)
	}
	c, e = s.Update(owner, Update{ID: c.ID, Status: &inbox, ExpectedRevision: &c.Revision})
	if e != nil || c.Status != "inbox" {
		t.Fatal(c, e)
	}
}

func TestTimerRestartAndAssignedQueue(t *testing.T) {
	now := time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)
	f := filepath.Join(t.TempDir(), "wall.sqlite")
	open := func() *Store {
		db, e := sql.Open("sqlite", f)
		if e != nil {
			t.Fatal(e)
		}
		s, e := OpenStore(db, func() time.Time { return now })
		if e != nil {
			db.Close()
			t.Fatal(e)
		}
		return s
	}
	s := open()
	a, _ := agent(t, s, "Assigned", "project:timer")
	peer, _ := agent(t, s, "Visible peer", "project:timer")
	c, e := s.Put(a, Put{Title: "Resume after restart", Tags: []string{"project:timer"}, Namespace: "project:timer", ExternalID: "resume", NextActor: NextAssignedAgent})
	if e != nil {
		t.Fatal(e)
	}
	in := ScheduleInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: "restart-due", DueMS: now.Add(time.Minute).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: NextAssignedAgent}}
	hijack := in
	hijack.Action.NextActor = NextOwner
	if _, e = s.ScheduleCard(peer, hijack); !errors.Is(e, ErrScope) {
		t.Fatal("scoped peer redirected another agent's card", e)
	}
	x, e := s.ScheduleCard(a, in)
	if e != nil {
		t.Fatal(e)
	}
	if p, e := s.List(a, Filter{Status: "all", Search: "=ActionFor(assigned_agent)"}); e != nil || len(p.Cards) != 0 {
		t.Fatal(p, e)
	}
	if e = s.db.Close(); e != nil {
		t.Fatal(e)
	}
	now = now.Add(time.Minute)
	s = open()
	defer s.db.Close()
	ids, e := s.ProcessDueTimers(10)
	if e != nil || len(ids) != 1 || ids[0] != c.ID {
		t.Fatal(ids, e)
	}
	if p, e := s.List(a, Filter{Status: "all", Search: "=ActionFor(assigned_agent)"}); e != nil || len(p.Cards) != 1 || p.Cards[0].NextActor != NextAssignedAgent {
		t.Fatal(p, e)
	}
	if p, e := s.List(peer, Filter{Status: "all", Search: "=ActionFor(assigned_agent)"}); e != nil || len(p.Cards) != 0 {
		t.Fatal(p, e)
	}
	if again, e := s.ScheduleCard(a, in); e != nil || again.TimerID != x.TimerID {
		t.Fatal(again, e)
	}
	if ids, e = s.ProcessDueTimers(10); e != nil || len(ids) != 0 {
		t.Fatal(ids, e)
	}
}

func TestCancelDoesNotExecuteScheduledLabels(t *testing.T) {
	s, now := newStore(t)
	c, e := s.Put(owner, Put{Title: "Cancel is not execution", Labels: []string{"retain"}})
	if e != nil {
		t.Fatal(e)
	}
	schedule := func(event string) (ScheduleReceipt, error) {
		return s.ScheduleCard(owner, ScheduleInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: event, DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: NextOwner, Add: []string{"fired"}, Remove: []string{"retain"}}})
	}
	x, e := schedule("first")
	if e != nil {
		t.Fatal(e)
	}
	c, e = s.CancelSchedule(owner, CancelScheduleInput{CardID: c.ID, ExpectedRevision: x.Card.Revision, EventID: "cancel"})
	if e != nil || !contains(c.Labels, "retain") || contains(c.Labels, "fired") || c.Status != "inbox" {
		t.Fatal(c, e)
	}
	x, e = schedule("second")
	if e != nil {
		t.Fatal(e)
	}
	c, e = s.CancelSchedule(owner, CancelScheduleInput{CardID: c.ID, ExpectedRevision: x.Card.Revision, EventID: "return", ReturnNow: true})
	if e != nil || contains(c.Labels, "retain") || !contains(c.Labels, "fired") || c.Status != "inbox" {
		t.Fatal(c, e)
	}
}

func TestBlockedRescheduleCannotInventCompletion(t *testing.T) {
	s, now := newStore(t)
	c, e := s.Put(owner, Put{Title: "Await a real prerequisite", Status: "blocked", StatusReason: "Fixture waiting reason"})
	if e != nil {
		t.Fatal(e)
	}
	in := ScheduleInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: "blocked-schedule", DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "blocked", NextActor: NextOwner}}
	x, e := s.ScheduleCard(owner, in)
	if e != nil {
		t.Fatal(e)
	}
	in.ExpectedRevision = x.Card.Revision
	in.EventID = "invalid-reschedule"
	in.DueMS = now.Add(2 * time.Hour).UnixMilli()
	in.Action.Status = "inbox"
	if _, e = s.ScheduleCard(owner, in); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	c = relationGet(t, s, c.ID)
	if c.Revision != x.Card.Revision || c.Schedule == nil || c.Schedule.ReturnStatus != "blocked" || c.Schedule.DueMS != x.Card.Schedule.DueMS {
		t.Fatal(c)
	}
	*now = now.Add(time.Hour)
	if ids, e := s.ProcessDueTimers(10); e != nil || len(ids) != 1 {
		t.Fatal(ids, e)
	}
	if c = relationGet(t, s, c.ID); c.Status != "blocked" {
		t.Fatal(c)
	}
}
