package wall

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParentContextScopedWindow(t *testing.T) {
	s, now := newStore(t)
	alpha, _ := agent(t, s, "alpha", "project:alpha")
	peer, _ := agent(t, s, "peer", "project:alpha")
	beta, _ := agent(t, s, "beta", "project:beta")
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	parent, e := s.Put(owner, Put{Title: "Parent", Status: "inbox", Tags: []string{"project:alpha"}})
	must(e)
	public, e := s.Append(owner, parent.ID, "Earlier public", false, nil)
	must(e)
	privateData := []byte("private proof")
	privateHash := sha256.Sum256(privateData)
	private, e := s.appendEventFiles(alpha, parent.ID, "Private parent note", true, nil, []FileInput{{Name: "private-proof.txt", Size: int64(len(privateData)), SHA256: hex.EncodeToString(privateHash[:]), Reader: bytes.NewReader(privateData)}}, "parent-context-private", false, nil, DefaultAttachmentLimits(), AppendAcknowledgement{})
	must(e)
	data := []byte("original proof")
	h := sha256.Sum256(data)
	source, e := s.appendEventFiles(alpha, parent.ID, "Source with attachment", false, nil, []FileInput{{Name: "proof.txt", Size: int64(len(data)), SHA256: hex.EncodeToString(h[:]), Reader: bytes.NewReader(data)}}, "parent-context-source", false, nil, DefaultAttachmentLimits(), AppendAcknowledgement{})
	must(e)
	child, e := s.Fork(owner, Fork{ID: parent.ID, PostID: source.ID, Title: "Child", RequestID: "parent-context-child"})
	must(e)
	*now = now.Add(time.Second)
	_, e = s.Append(alpha, parent.ID, "Later parent post", false, nil)
	must(e)
	must(s.MarkReadThrough(owner, parent.ID, public.ID))
	var readBefore int64
	must(s.db.QueryRow("SELECT last_post FROM reads WHERE card_id=? AND actor=?", parent.ID, owner.ID).Scan(&readBefore))
	before, e := s.Get(owner, parent.ID, 0, 100)
	must(e)
	got, e := s.ParentContext(owner, child.ID, 0, 2)
	must(e)
	if got.Parent.PostID != source.ID || got.Parent.URL != postURL(parent.ID, source.ID) || len(got.Posts) != 2 || got.Posts[0].ID != private.ID || got.Posts[1].ID != source.ID || got.Before != private.ID {
		t.Fatalf("bad bounded context: %+v", got)
	}
	if len(got.Posts[1].Attachments) != 1 || got.Posts[1].Attachments[0].ID != source.Attachments[0].ID {
		t.Fatal("original attachment not reused")
	}
	earlier, e := s.ParentContext(owner, child.ID, got.Before, 2)
	must(e)
	if len(earlier.Posts) != 1 || earlier.Posts[0].ID != public.ID || earlier.Before != 0 {
		t.Fatalf("earlier window: %+v", earlier)
	}
	scoped, e := s.ParentContext(peer, child.ID, 0, 10)
	must(e)
	if len(scoped.Posts) != 2 || scoped.Posts[0].ID != public.ID || scoped.Posts[1].ID != source.ID {
		t.Fatalf("private/later post leaked: %+v", scoped)
	}
	if _, _, e = s.attachmentRange(peer, attachmentReadArgs{ID: source.Attachments[0].ID}); e != nil {
		t.Fatal(e)
	}
	if len(got.Posts[0].Attachments) != 1 || got.Posts[0].Attachments[0].ID != private.Attachments[0].ID {
		t.Fatal("owner's private evidence not reused")
	}
	if _, _, e = s.attachmentRange(peer, attachmentReadArgs{ID: private.Attachments[0].ID}); !errors.Is(e, ErrNotFound) {
		t.Fatal("peer read private attachment", e)
	}
	if _, e = s.ParentContext(beta, child.ID, 0, 20); !errors.Is(e, ErrNotFound) {
		t.Fatal("foreign grant accepted", e)
	}
	if _, e = s.ParentContext(owner, child.ID, -1, 20); !errors.Is(e, ErrInvalid) {
		t.Fatal("negative cursor", e)
	}
	post, e := s.Append(owner, child.ID, "Child work", false, nil)
	must(e)
	must(s.SetPostDone(owner, child.ID, post.ID, true))
	status := "done"
	_, e = s.Update(owner, Update{ID: child.ID, Status: &status})
	must(e)
	after, e := s.Get(owner, parent.ID, 0, 100)
	must(e)
	if !reflect.DeepEqual(before.Card, after.Card) || !reflect.DeepEqual(before.Posts, after.Posts) || before.ReadThrough != after.ReadThrough {
		t.Fatalf("preview or child state changed parent card/posts/read: before=%+v after=%+v", before, after)
	}
	var readAfter int64
	must(s.db.QueryRow("SELECT last_post FROM reads WHERE card_id=? AND actor=?", parent.ID, owner.ID).Scan(&readAfter))
	if readAfter != readBefore {
		t.Fatalf("parent read cursor changed from %d to %d", readBefore, readAfter)
	}
	if len(after.Children) != 1 || after.Children[0].ID != child.ID || after.Children[0].Status != "done" {
		t.Fatal("child's independent relationship status not reflected", after.Children)
	}
	foreign, _ := newStore(t)
	if _, e = foreign.ParentContext(owner, child.ID, 0, 10); !errors.Is(e, ErrNotFound) {
		t.Fatal("foreign tenant", e)
	}
	// Private source remains invisible even when a child is explicitly retagged.
	privateChild, e := s.Fork(owner, Fork{ID: parent.ID, PostID: private.ID, Title: "Private fork", RequestID: "private-context"})
	must(e)
	tags := []string{"project:alpha"}
	_, e = s.Update(owner, Update{ID: privateChild.ID, Tags: &tags})
	must(e)
	if _, e = s.ParentContext(peer, privateChild.ID, 0, 20); !errors.Is(e, ErrNotFound) {
		t.Fatal("private source leaked", e)
	}
	tags = []string{"project:beta"}
	_, e = s.Update(owner, Update{ID: parent.ID, Tags: &tags})
	must(e)
	if _, e = s.ParentContext(peer, child.ID, 0, 20); !errors.Is(e, ErrNotFound) {
		t.Fatal("parent grant revoked", e)
	}
	if _, _, e = s.attachmentRange(peer, attachmentReadArgs{ID: source.Attachments[0].ID}); !errors.Is(e, ErrNotFound) {
		t.Fatal("source attachment grant revoked", e)
	}
}

func TestParentContextBrowserReadOnly(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "a", "project:one")
	parent, e := s.Put(owner, Put{Title: "Parent fixture", Tags: []string{"project:one"}})
	if e != nil {
		t.Fatal(e)
	}
	post, e := s.Append(a, parent.ID, "Original source", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	child, e := s.Fork(owner, Fork{ID: parent.ID, PostID: post.ID, Title: "Child fixture", RequestID: "browser-context"})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	token, _, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	before, e := s.Get(owner, parent.ID, 0, 100)
	if e != nil {
		t.Fatal(e)
	}
	path := "/cards/" + child.ID + "/parent-context"
	for _, fragment := range []bool{false, true} {
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		if fragment {
			r.Header.Set("X-Wall-Fragment", "1")
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, "Original source") || !strings.Contains(body, "Source comment") || !strings.Contains(body, postURL(parent.ID, post.ID)) || !strings.Contains(body, `data-card=""`) || strings.Contains(body, `data-read-through`) || strings.Contains(body, `action="/cards/`+parent.ID+`/posts`) || strings.Contains(body, `id="reply"`) {
			t.Fatalf("read-only view (%v) invalid: %d %s", fragment, w.Code, body)
		}
	}
	after, e := s.Get(owner, parent.ID, 0, 100)
	if e != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("parent read/revision changed", e)
	}
	if got := loginDestination(path + "?before=2&token=ignored"); got != path+"?before=2" {
		t.Fatal(got)
	}
}

func TestWholeCardParentContextUsesForkTime(t *testing.T) {
	s, now := newStore(t)
	parent, e := s.Put(owner, Put{Title: "Parent"})
	if e != nil {
		t.Fatal(e)
	}
	earlier, e := s.Append(owner, parent.ID, "Earlier", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	*now = now.Add(time.Second)
	child, e := s.Fork(owner, Fork{ID: parent.ID, Title: "Whole card fork", RequestID: "whole-fork"})
	if e != nil {
		t.Fatal(e)
	}
	*now = now.Add(time.Second)
	if _, e = s.Append(owner, parent.ID, "Later", false, nil); e != nil {
		t.Fatal(e)
	}
	ctx, e := s.ParentContext(owner, child.ID, 0, 20)
	if e != nil || ctx.Parent.PostID != 0 || len(ctx.Posts) != 1 || ctx.Posts[0].ID != earlier.ID {
		t.Fatalf("whole-card context bounds: %+v %v", ctx, e)
	}
}
