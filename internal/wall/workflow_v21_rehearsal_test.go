package wall

import (
	_ "embed"
	"errors"
	"testing"
)

//go:embed schema-v21-rehearsal.sql
var schemaV21Rehearsal string

func TestWorkflowV21MigrationRehearsal(t *testing.T) {
	s, _ := newStore(t)
	before := Card{ID: "old-card", Revision: 1}
	_, e := s.db.Exec("INSERT INTO cards(id,title,status,namespace,external_id,created,updated,defer_until) VALUES(?,?,?,?,?,?,?,?)", before.ID, "original", "done", "", "", 1, 2, 123456)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("INSERT INTO tags VALUES(?,?)", before.ID, "test"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("PRAGMA foreign_keys=OFF"); e != nil {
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
	var actor, status string
	var time, rev int64
	if e = s.db.QueryRow("SELECT status,next_actor,defer_until,revision FROM cards WHERE id=?", before.ID).Scan(&status, &actor, &time, &rev); e != nil {
		t.Fatal(e)
	}
	if status != "done" || actor != "none" || time != 123456 || rev != before.Revision {
		t.Fatal(status, actor, time, rev)
	}
	var count int
	if e = s.db.QueryRow("SELECT count(*) FROM tags WHERE card_id=?", before.ID).Scan(&count); e != nil || count != 1 {
		t.Fatal(count, e)
	}
	if e = s.db.QueryRow("SELECT count(*) FROM pragma_foreign_key_check").Scan(&count); e != nil || count != 0 {
		t.Fatal(count, e)
	}
	if _, e = s.db.Exec("UPDATE cards SET status='deferred' WHERE id=?", before.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("UPDATE cards SET status='bogus' WHERE id=?", before.ID); e == nil {
		t.Fatal("invalid status accepted")
	}
}

func TestWorkflowStatusTransitionsAndAudit(t *testing.T) {
	s, _ := newStore(t)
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
	a, _ := agent(t, s, "test agent", "access:a")
	b, _ := agent(t, s, "other agent", "access:b")
	source, e := s.Put(owner, Put{Title: "source", Tags: []string{"access:a"}})
	if e != nil {
		t.Fatal(e)
	}
	target, e := s.Put(owner, Put{Title: "target", Tags: []string{"access:a"}})
	if e != nil {
		t.Fatal(e)
	}
	failed, done, inbox := "failed", "done", "inbox"
	if _, e = s.Update(a, Update{ID: target.ID, Status: &failed, StatusReason: "not worth continuing", ExpectedRevision: &target.Revision}); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if _, e = s.Update(owner, Update{ID: target.ID, Status: &failed, ExpectedRevision: &target.Revision}); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	if _, e = s.CreateRelation(owner, Relation{SourceID: source.ID, TargetID: target.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "failed", StatusReason: "owner-confirmed rule"}}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Update(a, Update{ID: source.ID, Status: &done, ExpectedRevision: &source.Revision}); e != nil {
		t.Fatal(e)
	}
	target = relationGet(t, s, target.ID)
	if target.Status != "failed" {
		t.Fatal(target)
	}
	if _, e = s.AppendEventWithMetadata(a, target.ID, "new action does not resurrect failed work", false, nil, "test:new", PostMetadata{Kind: CommentAction}); e != nil {
		t.Fatal(e)
	}
	if current := relationGet(t, s, target.ID); current.Status != "failed" {
		t.Fatal(current)
	}
	// Explicit owner decision reopens without resolving the outstanding comment.
	target = relationGet(t, s, target.ID)
	if _, e = s.Update(owner, Update{ID: target.ID, Status: &inbox, ExpectedRevision: &target.Revision, StatusReason: "retry approved"}); e != nil {
		t.Fatal(e)
	}
	history, e := s.StatusHistory(a, target.ID, 10)
	if e != nil || len(history) != 3 || history[0].To != "inbox" || history[1].To != "failed" || history[1].Reason != "owner-confirmed rule" || history[1].Source != "rule" {
		t.Fatal(history, e)
	}
	if _, e = s.StatusHistory(b, target.ID, 10); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
}
