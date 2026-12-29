package wall

import (
	_ "embed"
	"errors"
	"testing"
	"time"
)

//go:embed schema-v22-rehearsal.sql
var schemaV22Rehearsal string

func v22Store(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	s, now := newStore(t)
	if _, e := s.db.Exec("PRAGMA foreign_keys=OFF"); e != nil {
		t.Fatal(e)
	}
	tx, e := s.db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = tx.Exec(schemaV21Rehearsal); e != nil {
		_ = tx.Rollback()
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("PRAGMA foreign_keys=ON"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(schemaV22Rehearsal); e != nil {
		t.Fatal(e)
	}
	return s, now
}
func TestTimedActionBeforeAtAfterAndIdempotence(t *testing.T) {
	s, now := v22Store(t)
	a, _ := agent(t, s, "agent A", "access:a")
	b, _ := agent(t, s, "agent B", "access:b")
	c, e := s.Put(owner, Put{Title: "scheduled test", Tags: []string{"access:a"}})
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
	c, e := s.Put(owner, Put{Title: "scheduled test", Tags: []string{"access:a"}})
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
	if _, e = s.Update(owner, Update{ID: c.ID, ExpectedRevision: &y.Card.Revision, Status: &deferred}); e != nil {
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
	if current.Status != "scheduled" || current.DeferUntil != 0 {
		t.Fatal(current)
	}
	cancel, e := s.CancelSchedule(owner, CancelScheduleInput{CardID: c.ID, ExpectedRevision: current.Revision, EventID: "cancel", Action: RelationAction{Status: "blocked"}})
	if e != nil || cancel.Status != "blocked" {
		t.Fatal(cancel, e)
	}
}

func TestTimedActionMigratesLegacyDatesWithoutGuessing(t *testing.T) {
	s, now := newStore(t)
	for _, status := range []string{"inbox", "blocked", "scheduled", "done"} {
		if _, e := s.db.Exec("INSERT INTO cards(id,title,status,namespace,external_id,created,updated,defer_until) VALUES(?,?,?,?,?,?,?,?)", status, status, status, "", "", 1, 2, now.Add(time.Hour).UnixMilli()); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := s.db.Exec("PRAGMA foreign_keys=OFF"); e != nil {
		t.Fatal(e)
	}
	tx, e := s.db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = tx.Exec(schemaV21Rehearsal); e != nil {
		_ = tx.Rollback()
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("PRAGMA foreign_keys=ON"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(schemaV22Rehearsal); e != nil {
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
	*now = now.Add(time.Hour)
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
	src, e := s.Put(owner, Put{Title: "due source", Tags: []string{"access:a"}})
	if e != nil {
		t.Fatal(e)
	}
	dst, e := s.Put(owner, Put{Title: "waiting", Tags: []string{"access:a"}, Status: "blocked"})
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
	c, e := s.Put(owner, Put{Title: "parked", Status: "deferred", Tags: []string{"access:a"}})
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
