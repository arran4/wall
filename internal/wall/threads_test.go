package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"testing"
)

func TestThreadResolutionAndForks(t *testing.T) {
	s, _ := newStore(t)
	alpha, _ := agent(t, s, "alpha", "project:alpha")
	beta, _ := agent(t, s, "beta", "project:beta")
	peer, _ := agent(t, s, "peer", "project:alpha")
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	parent, e := s.Put(owner, Put{Title: "Parent", Link: "https://example.com/parent", Tags: []string{"project:alpha"}})
	must(e)
	secret, e := s.Append(alpha, parent.ID, "private content", true, nil)
	must(e)
	public, e := s.Append(owner, parent.ID, "original content", false, nil)
	must(e)
	other, e := s.Put(owner, Put{Title: "Other", Tags: []string{"project:beta"}})
	must(e)
	for _, p := range []Principal{alpha, owner, peer} {
		must(s.SetPostDone(p, parent.ID, public.ID, true))
	}
	if e = s.SetPostDone(peer, parent.ID, secret.ID, true); !errors.Is(e, ErrNotFound) {
		t.Fatal("private post", e)
	}
	if e = s.SetPostDone(beta, parent.ID, public.ID, true); !errors.Is(e, ErrNotFound) {
		t.Fatal("other scope", e)
	}
	if e = s.SetPostDone(owner, other.ID, public.ID, true); !errors.Is(e, ErrNotFound) {
		t.Fatal("wrong card", e)
	}
	thread, e := s.Get(owner, parent.ID, 0, 20)
	must(e)
	if len(thread.Posts) != 2 || thread.Posts[0].Done || !thread.Posts[1].Done || thread.Posts[1].Body != "original content" {
		t.Fatalf("resolution changed history: %+v", thread)
	}
	must(s.SetPostDone(owner, parent.ID, public.ID, false))
	must(s.SetPostDone(owner, parent.ID, public.ID, false))
	thread, e = s.Get(alpha, parent.ID, 0, 20)
	must(e)
	// Resolution/reopening preserves body identity, but irreversible agent
	// exposure is deliberately independent of the resolution lifecycle.
	if thread.Posts[1].BodyRevision != 1 || thread.Posts[1].AgentSeenAt == 0 || thread.Posts[1].OwnerEditable {
		t.Fatalf("agent exposure unexpectedly lost: %+v", thread.Posts[1])
	}
	public.BodyRevision = thread.Posts[1].BodyRevision
	public.AgentSeenAt = thread.Posts[1].AgentSeenAt
	if !reflect.DeepEqual(thread.Posts[1], public) {
		t.Fatalf("reopen differs from original: %+v / %+v", thread.Posts[1], public)
	}
	v := Fork{ID: parent.ID, PostID: public.ID, Title: "Follow up", RequestID: "request-1"}
	child, e := s.Fork(alpha, v)
	must(e)
	if child.Link != "" || child.Namespace != "" || child.ExternalID != "" || child.Status != "inbox" || !reflect.DeepEqual(child.Tags, parent.Tags) {
		t.Fatalf("fork inherited unexpected fields: %+v", child)
	}
	v.Title = "Retry changed title"
	retry, e := s.Fork(alpha, v)
	must(e)
	if !reflect.DeepEqual(retry, child) {
		t.Fatalf("retry changed card: %+v", retry)
	}
	ct, e := s.Get(peer, child.ID, 0, 20)
	must(e)
	wantParent := &ForkLink{ID: parent.ID, Title: parent.Title, Status: parent.Status, URL: fmt.Sprintf("/cards/%s?after=%d#post-%d", parent.ID, public.ID-1, public.ID), PostID: public.ID}
	if !reflect.DeepEqual(ct.Parent, wantParent) || len(ct.Posts) != 0 {
		t.Fatalf("wrong backlink / copied content: %+v", ct)
	}
	pt, e := s.Get(peer, parent.ID, 0, 20)
	must(e)
	if !reflect.DeepEqual(pt.Children, []ForkLink{{ID: child.ID, Title: child.Title, Status: child.Status, URL: child.URL, PostID: public.ID}}) {
		t.Fatalf("child navigation: %+v", pt.Children)
	}
	if _, e = s.Get(beta, child.ID, 0, 20); !errors.Is(e, ErrNotFound) {
		t.Fatal("cross scope child", e)
	}
	if _, e = s.Fork(alpha, Fork{ID: parent.ID, PostID: secret.ID, Title: "Private", RequestID: "p"}); !errors.Is(e, ErrScope) {
		t.Fatal("agent private fork", e)
	}
	if _, e = s.Fork(owner, Fork{ID: other.ID, PostID: public.ID, Title: "Wrong card", RequestID: "p"}); !errors.Is(e, ErrNotFound) {
		t.Fatal("wrong card fork", e)
	}
	privateChild, e := s.Fork(owner, Fork{ID: parent.ID, PostID: secret.ID, Title: "Private", RequestID: "p"})
	must(e)
	if len(privateChild.Tags) != 0 {
		t.Fatalf("private fork shared tags: %+v", privateChild)
	}
	if _, e = s.Get(alpha, privateChild.ID, 0, 20); !errors.Is(e, ErrNotFound) {
		t.Fatal("private fork visible", e)
	}
	// Retag a child as owner; the link must not reveal either endpoint to an
	// otherwise authorized agent once the endpoint leaves their scope.
	tags := []string{"project:beta"}
	_, e = s.Update(owner, Update{ID: child.ID, Tags: &tags})
	must(e)
	pt, e = s.Get(alpha, parent.ID, 0, 20)
	must(e)
	if len(pt.Children) != 0 {
		t.Fatalf("invisible fork links: %+v", pt.Children)
	}
	ct, e = s.Get(beta, child.ID, 0, 20)
	must(e)
	if ct.Parent != nil {
		t.Fatalf("invisible parent link: %+v", ct.Parent)
	}
	if _, e = s.Fork(alpha, v); !errors.Is(e, ErrNotFound) {
		t.Fatal("retry bypasses new scope", e)
	}
	// A private note fork shared explicitly later must not reveal the private
	// source note or relation to an agent who cannot read that note.
	tags = []string{"project:alpha"}
	_, e = s.Update(owner, Update{ID: privateChild.ID, Tags: &tags})
	must(e)
	ct, e = s.Get(peer, privateChild.ID, 0, 20)
	must(e)
	if ct.Parent != nil {
		t.Fatalf("private backlink leaked: %+v", ct.Parent)
	}
	pt, e = s.Get(peer, parent.ID, 0, 20)
	must(e)
	if len(pt.Children) != 0 {
		t.Fatalf("private source relation leaked: %+v", pt.Children)
	}
}

func TestSchemaV1Migration(t *testing.T) {
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(schema); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO cards VALUES('old','Old','inbox','','','',1,1,0); INSERT INTO posts VALUES(7,'old','owner','Owner','old body',0,1)"); e != nil {
		t.Fatal(e)
	}
	s, e := OpenStore(db)
	if e != nil {
		t.Fatal(e)
	}
	x, e := s.Get(owner, "old", 0, 20)
	if e != nil || x.Card.Revision != 1 || len(x.Posts) != 1 || x.Posts[0].ID != 7 || x.Posts[0].Body != "old body" || x.Posts[0].Done {
		t.Fatal("migration", x, e)
	}
	if e = s.SetPostDone(owner, "old", 7, true); e != nil {
		t.Fatal(e)
	}
	if _, e = OpenStore(db); e != nil {
		t.Fatal("restart", e)
	}
	x, e = s.Get(owner, "old", 0, 20)
	if e != nil || !x.Posts[0].Done {
		t.Fatal("restart preservation", x, e)
	}
	var v int
	if e = db.QueryRow("PRAGMA user_version").Scan(&v); e != nil || v != gooseBaselineVersion {
		t.Fatal(v, e)
	}
}
