package wall

import (
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

func TestChangeCursorFixedSliceAndReplay(t *testing.T) {
	s, _ := newStore(t) // all events occur in the same millisecond
	a, _ := agent(t, s, "alpha", "pilot:shared")
	card, e := s.Put(owner, Put{Title: "Example", Tags: []string{"pilot:shared"}})
	if e != nil {
		t.Fatal(e)
	}
	title := "Revised"
	u := Update{ID: card.ID, Title: &title, ExpectedRevision: &card.Revision, EventID: "source:update"}
	updated, e := s.Update(a, u)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Update(a, u); e != nil {
		t.Fatal(e)
	}
	post, e := s.AppendEvent(a, card.ID, "Shared", false, nil, "source:post")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.AppendEvent(a, card.ID, "Shared", false, nil, "source:post"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Update(a, Update{ID: card.ID, Title: &title, ExpectedRevision: &updated.Revision, EventID: "source:no-op"}); e != nil {
		t.Fatal(e)
	}
	first, e := s.ListChanges(a, ChangeFilter{Limit: 1})
	if e != nil || !first.HasMore || first.ResyncRequired || len(first.Changes) != 1 || first.Changes[0].Kind != "card_created" {
		t.Fatal(first, e)
	}
	// This new event occurs while the first fixed slice is being traversed.
	if e = s.SetPostDone(owner, card.ID, post.ID, true); e != nil {
		t.Fatal(e)
	}
	second, e := s.ListChanges(a, ChangeFilter{Limit: 1, Cursor: first.NextCursor})
	if e != nil || !second.HasMore || len(second.Changes) != 1 || second.Changes[0].Kind != "card_updated" {
		t.Fatal(second, e)
	}
	replay, e := s.ListChanges(a, ChangeFilter{Limit: 1, Cursor: first.NextCursor})
	if e != nil || !reflect.DeepEqual(second.Changes, replay.Changes) {
		t.Fatal("event ID changed on replay", replay, e)
	}
	third, e := s.ListChanges(a, ChangeFilter{Limit: 1, Cursor: second.NextCursor})
	if e != nil || third.HasMore || len(third.Changes) != 1 || third.Changes[0].Kind != "post_appended" || third.Changes[0].PostID != post.ID {
		t.Fatal(third, e)
	}
	fourth, e := s.ListChanges(a, ChangeFilter{Limit: 1, Cursor: third.NextCursor})
	if e != nil || fourth.HasMore || len(fourth.Changes) != 1 || fourth.Changes[0].Kind != "post_resolved" {
		t.Fatal(fourth, e)
	}
	empty, e := s.ListChanges(a, ChangeFilter{Cursor: fourth.NextCursor})
	if e != nil || empty.HasMore || len(empty.Changes) != 0 || len(empty.NextCursor) != len(first.NextCursor) {
		t.Fatal(empty, e)
	}
	if e = s.SetPostDone(owner, card.ID, post.ID, true); e != nil {
		t.Fatal(e)
	}
	empty, e = s.ListChanges(a, ChangeFilter{Cursor: empty.NextCursor})
	if e != nil || len(empty.Changes) != 0 {
		t.Fatal("no-op resolution emitted event", empty, e)
	}
}

func TestChangeScopeAndPrivacy(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "alpha", "pilot:alpha")
	peer, _ := agent(t, s, "peer", "pilot:shared")
	b, _ := agent(t, s, "beta", "pilot:beta")
	card, e := s.Put(owner, Put{Title: "Visible", Tags: []string{"pilot:alpha", "pilot:shared"}})
	if e != nil {
		t.Fatal(e)
	}
	hidden, e := s.Put(owner, Put{Title: "Hidden", Tags: []string{"pilot:beta"}})
	if e != nil {
		t.Fatal(e)
	}
	private, e := s.Append(a, card.ID, "Private note", true, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.SetPostDone(owner, card.ID, private.ID, true); e != nil {
		t.Fatal(e)
	}
	privateFork, e := s.Fork(owner, Fork{ID: card.ID, PostID: private.ID, Title: "Private fork", RequestID: "private"})
	if e != nil {
		t.Fatal(e)
	}
	aPage, e := s.ListChanges(a, ChangeFilter{})
	if e != nil || len(aPage.Changes) != 3 || aPage.Changes[1].PostID != private.ID || aPage.Changes[2].Kind != "post_resolved" {
		t.Fatal(aPage, e)
	}
	pPage, e := s.ListChanges(peer, ChangeFilter{})
	if e != nil || len(pPage.Changes) != 1 || pPage.Changes[0].CardID != card.ID {
		t.Fatal("private event leaked", pPage, e)
	}
	bPage, e := s.ListChanges(b, ChangeFilter{})
	if e != nil || len(bPage.Changes) != 1 || bPage.Changes[0].CardID != hidden.ID {
		t.Fatal(bPage, e)
	}
	if _, e = s.ListChanges(peer, ChangeFilter{Cursor: aPage.NextCursor}); !errors.Is(e, ErrInvalid) {
		t.Fatal("cross-principal cursor", e)
	}
	if _, e = s.ListChanges(a, ChangeFilter{Cursor: aPage.NextCursor + "X"}); !errors.Is(e, ErrInvalid) {
		t.Fatal("tampered cursor", e)
	}
	// Change visibility of an existing card; peer sees it throughout.
	tags := []string{"pilot:shared", "pilot:beta"}
	if _, e = s.Update(owner, Update{ID: card.ID, Tags: &tags}); e != nil {
		t.Fatal(e)
	}
	for _, v := range []struct {
		p Principal
		c string
	}{{a, aPage.NextCursor}, {b, bPage.NextCursor}} {
		got, e := s.ListChanges(v.p, ChangeFilter{Cursor: v.c})
		if e != nil || !got.ResyncRequired || len(got.Changes) != 0 || got.NextCursor != "" {
			t.Fatal("scope epoch did not invalidate", got, e)
		}
	}
	got, e := s.ListChanges(peer, ChangeFilter{Cursor: pPage.NextCursor})
	if e != nil || got.ResyncRequired || len(got.Changes) != 1 || got.Changes[0].CardID != card.ID || got.Changes[0].Kind != "card_updated" {
		t.Fatal("unaffected scope", got, e)
	}
	got, e = s.ListChanges(a, ChangeFilter{})
	if e != nil || len(got.Changes) != 0 {
		t.Fatal("scope loss disclosed ID", got, e)
	}
	got, e = s.ListChanges(b, ChangeFilter{})
	if e != nil || len(got.Changes) != 3 {
		t.Fatal("scope gain baseline", got, e)
	}
	for _, v := range got.Changes {
		if v.PostID == private.ID || v.CardID == privateFork.ID || v.Kind == "fork_linked" {
			t.Fatal("private event leaked after retag", v)
		}
	}
	if e = s.Revoke(b.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.ListChanges(b, ChangeFilter{Cursor: got.NextCursor}); !errors.Is(e, ErrScope) {
		t.Fatal("revoked cursor", e)
	}
}

func TestChangeCursorV3MigrationRestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "change.sqlite")
	db, e := sql.Open("sqlite", file)
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{schema, schemaV2, schemaV3,
		"INSERT INTO cards(id,title,status,link,namespace,external_id,created,updated,defer_until,revision) VALUES('old','Old','done','','','',1,1,0,3)",
		"INSERT INTO posts VALUES(7,'old','owner','Owner','old body',0,1)",
	} {
		if _, e = db.Exec(stmt); e != nil {
			t.Fatal(e)
		}
	}
	s, e := OpenStore(db)
	if e != nil {
		t.Fatal(e)
	}
	first, e := s.ListChanges(owner, ChangeFilter{})
	if e != nil || len(first.Changes) != 1 || first.Changes[0].CardID != "old" || first.HasMore {
		t.Fatal(first, e)
	}
	thread, e := s.Get(owner, "old", 0, 20)
	if e != nil || thread.Card.Revision != 3 || thread.Card.Status != "done" || len(thread.Posts) != 1 || thread.Posts[0].ID != 7 {
		t.Fatal("migration state", thread, e)
	}
	if _, e = s.Append(owner, "old", "new body", false, nil); e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	db, e = sql.Open("sqlite", file)
	if e != nil {
		t.Fatal(e)
	}
	s, e = OpenStore(db)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	page, e := s.ListChanges(owner, ChangeFilter{Cursor: first.NextCursor})
	if e != nil || len(page.Changes) != 1 || page.Changes[0].Kind != "post_appended" || page.Changes[0].PostID == 7 {
		t.Fatal(page, e)
	}
	replay, e := s.ListChanges(owner, ChangeFilter{Cursor: first.NextCursor})
	if e != nil || !reflect.DeepEqual(page.Changes, replay.Changes) {
		t.Fatal("restart replay", replay, e)
	}
	var v int
	if e = db.QueryRow("PRAGMA user_version").Scan(&v); e != nil || v != gooseBaselineVersion {
		t.Fatal(v, e)
	}
}

func TestRelatedCardScopeAndAtomicChangeLog(t *testing.T) {
	s, _ := newStore(t)
	peer, _ := agent(t, s, "peer", "pilot:one")
	other, _ := agent(t, s, "other", "pilot:two")
	card, e := s.Put(owner, Put{Title: "Parent", Tags: []string{"pilot:one"}})
	if e != nil {
		t.Fatal(e)
	}
	child, e := s.Fork(owner, Fork{ID: card.ID, Title: "Child", RequestID: "fork:1"})
	if e != nil {
		t.Fatal(e)
	}
	before, e := s.ListChanges(peer, ChangeFilter{})
	if e != nil || len(before.Changes) != 3 || before.Changes[2].Kind != "fork_linked" {
		t.Fatal(before, e)
	}
	tags := []string{"pilot:two"}
	if _, e = s.Update(owner, Update{ID: child.ID, Tags: &tags}); e != nil {
		t.Fatal(e)
	}
	invalid, e := s.ListChanges(peer, ChangeFilter{Cursor: before.NextCursor})
	if e != nil || !invalid.ResyncRequired || len(invalid.Changes) != 0 {
		t.Fatal(invalid, e)
	}
	after, e := s.ListChanges(peer, ChangeFilter{})
	if e != nil || len(after.Changes) != 1 || after.Changes[0].CardID != card.ID {
		t.Fatal("inaccessible child relationship", after, e)
	}
	otherPage, e := s.ListChanges(other, ChangeFilter{})
	if e != nil || len(otherPage.Changes) != 2 || otherPage.Changes[0].CardID != child.ID || otherPage.Changes[1].CardID != child.ID {
		t.Fatal("inaccessible parent relationship", otherPage, e)
	}

	// Failure to record an event must roll back the corresponding mutation.
	if _, e = s.db.Exec("CREATE TRIGGER fail_change BEFORE INSERT ON card_changes BEGIN SELECT RAISE(ABORT,'fixture'); END"); e != nil {
		t.Fatal(e)
	}
	title := "Aborted"
	if _, e = s.Update(peer, Update{ID: card.ID, Title: &title, ExpectedRevision: &card.Revision, EventID: "update:aborted"}); e == nil {
		t.Fatal("unlogged update accepted")
	}
	if _, e = s.AppendEvent(peer, card.ID, "Aborted", false, nil, "post:aborted"); e == nil {
		t.Fatal("unlogged append accepted")
	}
	x, e := s.Get(peer, card.ID, 0, 20)
	if e != nil || x.Card.Title != card.Title || x.Card.Revision != card.Revision || len(x.Posts) != 0 {
		t.Fatal(x, e)
	}
	empty, e := s.ListChanges(peer, ChangeFilter{Cursor: after.NextCursor})
	if e != nil || len(empty.Changes) != 0 {
		t.Fatal("rolled-back event visible", empty, e)
	}
	if _, e = s.db.Exec("DROP TRIGGER fail_change"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Update(peer, Update{ID: card.ID, Title: &title, ExpectedRevision: &card.Revision, EventID: "update:aborted"}); e != nil {
		t.Fatal("safe retry", e)
	}
	changed, e := s.ListChanges(peer, ChangeFilter{Cursor: empty.NextCursor})
	if e != nil || len(changed.Changes) != 1 || changed.Changes[0].Kind != "card_updated" {
		t.Fatal(changed, e)
	}
	if e = s.MarkRead(peer, card.ID, 0); e != nil {
		t.Fatal(e)
	}
	empty, e = s.ListChanges(peer, ChangeFilter{Cursor: changed.NextCursor})
	if e != nil || len(empty.Changes) != 0 {
		t.Fatal("read state entered shared feed", empty, e)
	}
	// Simulate loss of the latest committed event from an older backup.
	if _, e = s.db.Exec("DELETE FROM card_changes WHERE seq=(SELECT MAX(seq) FROM card_changes)"); e != nil {
		t.Fatal(e)
	}
	restored, e := s.ListChanges(peer, ChangeFilter{Cursor: empty.NextCursor})
	if e != nil || !restored.ResyncRequired || len(restored.Changes) != 0 {
		t.Fatal("lost event not detected", restored, e)
	}
}
