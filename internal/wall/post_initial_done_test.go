package wall

import (
	"errors"
	"testing"
)

func TestAppendInitialDone(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "agent", "project:example")
	peer, _ := agent(t, s, "peer", "project:example")
	c, e := s.Put(owner, Put{Title: "Example", Tags: []string{"project:example"}, Status: "inbox"})
	if e != nil {
		t.Fatal(e)
	}
	post, e := s.AppendEventWithDone(p, c.ID, "Resolved matter", false, nil, "event1", true)
	if e != nil || !post.Done {
		t.Fatal(post, e)
	}
	got, e := s.Get(peer, c.ID, 0, 10)
	if e != nil || !got.Posts[0].Done || got.Card.Status != "inbox" {
		t.Fatal(got, e)
	}
	if e = s.SetPostDone(owner, c.ID, post.ID, false); e != nil {
		t.Fatal(e)
	}
	if retry, e := s.AppendEventWithDone(p, c.ID, post.Body, false, nil, "event1", true); e != nil || retry.ID != post.ID {
		t.Fatal(retry, e)
	}
	got, e = s.Get(peer, c.ID, 0, 10)
	if e != nil || len(got.Posts) != 1 || got.Posts[0].Done {
		t.Fatal("retry changed owner resolution", got, e)
	}
	if _, e = s.AppendEventWithDone(p, c.ID, post.Body, false, nil, "event1", false); !errors.Is(e, ErrConflict) {
		t.Fatal("done omitted from idempotency hash", e)
	}
	// Legacy false event digests must remain compatible before/after upgrade.
	legacyDigest, e := mutationDigest("old", struct {
		Body    string
		Private bool
		Images  []ImageInput
	}{"Old request", false, nil})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.AppendEvent(p, c.ID, "Old request", false, nil, "old"); e != nil {
		t.Fatal(e)
	}
	var stored string
	if e = s.db.QueryRow("SELECT digest FROM mutation_receipts WHERE event_id='old'").Scan(&stored); e != nil || stored != legacyDigest {
		t.Fatal("legacy receipt invalidated", stored, e)
	}
	secret, e := s.AppendEventWithDone(p, c.ID, "Private resolved", true, nil, "private", true)
	if e != nil || !secret.Done {
		t.Fatal(secret, e)
	}
	got, e = s.Get(peer, c.ID, 0, 10)
	if e != nil || len(got.Posts) != 2 {
		t.Fatal("private resolution leaked", got, e)
	}
	if _, e = s.db.Exec("CREATE TRIGGER fail_done BEFORE INSERT ON post_done BEGIN SELECT RAISE(ABORT, 'fixture'); END"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.AppendEventWithDone(p, c.ID, "Atomic fail", false, nil, "fail", true); e == nil {
		t.Fatal("expected transaction rollback")
	}
	got, e = s.Get(owner, c.ID, 0, 10)
	if e != nil || len(got.Posts) != 3 {
		t.Fatal("post survived failed resolution", got, e)
	}
}
