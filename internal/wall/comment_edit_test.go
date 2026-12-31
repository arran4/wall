package wall

import (
	"errors"
	"sync"
	"testing"
)

func TestOwnerCommentEditExposure(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "edit-agent", "project:edit")
	b, _ := agent(t, s, "outsider", "project:other")
	c, e := s.Put(owner, Put{Title: "Edit", Status: "inbox", Tags: []string{"project:edit"}})
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.Append(owner, c.ID, "original", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	q, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || !q.Posts[0].OwnerEditable {
		t.Fatalf("editable: %+v %v", q.Posts, e)
	}
	if e = s.editOwnerComment(owner, c.ID, p.ID, 1, "corrected"); e != nil {
		t.Fatal(e)
	}
	if e = s.editOwnerComment(owner, c.ID, p.ID, 1, "corrected"); e != nil {
		t.Fatal("retry", e)
	}
	if e = s.editOwnerComment(owner, c.ID, p.ID, 1, "stale"); !errors.Is(e, ErrConflict) {
		t.Fatal("stale", e)
	}
	if _, e = s.Get(b, c.ID, 0, 100); !errors.Is(e, ErrNotFound) {
		t.Fatal("outsider", e)
	}
	got, e := s.Get(a, c.ID, 0, 100)
	if e != nil || got.Posts[0].Body != "corrected" || !got.ExposureChanged {
		t.Fatalf("exposure: %+v %v", got, e)
	}
	if e = s.MarkUnread(a, c.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.editOwnerComment(owner, c.ID, p.ID, 2, "too late"); !errors.Is(e, errCommentSeen) {
		t.Fatal("seen", e)
	}
	q, e = s.Get(owner, c.ID, 0, 100)
	if e != nil || q.Posts[0].OwnerEditable || q.Posts[0].AgentSeenAt == 0 || q.Posts[0].EditedAt == 0 || q.Posts[0].ID != p.ID {
		t.Fatalf("projected: %+v %v", q.Posts, e)
	}
	if e = s.editOwnerComment(a, c.ID, p.ID, 2, "agent edit"); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
}
func TestOwnerCommentEditRace(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "agent", "project:edit")
	c, e := s.Put(owner, Put{Title: "Race", Status: "inbox", Tags: []string{"project:edit"}})
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.Append(owner, c.ID, "old", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	var edit, read error
	var got Thread
	go func() { defer wg.Done(); edit = s.editOwnerComment(owner, c.ID, p.ID, 1, "new") }()
	go func() { defer wg.Done(); got, read = s.Get(a, c.ID, 0, 100) }()
	wg.Wait()
	if read != nil {
		t.Fatal(read)
	}
	if edit == nil && got.Posts[0].Body != "new" {
		t.Fatal("edit won but stale body returned")
	}
	if edit != nil && (!errors.Is(edit, errCommentSeen) || got.Posts[0].Body != "old") {
		t.Fatalf("race exposure: %v %+v", edit, got)
	}
}

func TestOwnerCommentEditBoundedAcknowledgments(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "agent", "project:edit")
	c, e := s.Put(owner, Put{Title: "Bounds", Status: "inbox", Tags: []string{"project:edit"}})
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.Append(owner, c.ID, "first", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	q, e := s.Append(owner, c.ID, "second", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	r, e := s.Append(owner, c.ID, "third", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	got, e := s.Get(a, c.ID, 0, 1)
	if e != nil || len(got.Posts) != 1 || got.Posts[0].ID != p.ID {
		t.Fatalf("%+v %v", got, e)
	}
	if e = s.editOwnerComment(owner, c.ID, q.ID, 1, "not returned"); e != nil {
		t.Fatal("unreturned page froze", e)
	}
	if e = s.MarkReadThrough(a, c.ID, q.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.editOwnerComment(owner, c.ID, q.ID, 2, "acknowledged"); !errors.Is(e, errCommentSeen) {
		t.Fatal("acknowledgment did not freeze", e)
	}
	if e = s.editOwnerComment(owner, c.ID, r.ID, 1, "still unseen"); e != nil {
		t.Fatal(e)
	}
	// Legacy comments intentionally have no optimistic edit state. A late
	// observed body must never grant a new editing window.
	if _, e = s.db.Exec("DELETE FROM owner_comment_edits WHERE post_id=?", r.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.editOwnerComment(owner, c.ID, r.ID, 1, "legacy rewrite"); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
}
