package wall

import (
	"errors"
	"testing"
)

func TestPostPresentationSeparateFromReadAndResolution(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "writer", "project:seen")
	peer, _ := agent(t, s, "peer", "project:seen")
	card := relationPut(t, s, "presentation", "blocked", "project:seen")
	done := true
	add := func(who Principal, body, kind string, priv bool) Post {
		t.Helper()
		m := PostMetadata{Kind: kind}
		if kind == CommentAction {
			m.Done = &done
			m.ResolutionEvidence = "observed proof"
		}
		if kind == CommentSummary {
			m.SourceRefs = []string{"source:chat"}
		}
		post, e := s.AppendEventWithMetadata(who, card.ID, body, priv, nil, body, m)
		if e != nil {
			t.Fatal(e)
		}
		return post
	}
	resolved := add(a, "resolved before viewing", CommentAction, false)
	info := add(owner, "own info", CommentInformation, false)
	summary := add(a, "summary on behalf", CommentSummary, false)
	other := add(a, "later information", CommentInformation, false)
	hidden := add(a, "private", CommentLegacy, true)
	if e := s.MarkRead(owner, card.ID, 0); e != nil {
		t.Fatal(e)
	}
	if e := s.MarkPresented(a, card.ID, []int64{resolved.ID}); e != nil {
		t.Fatal(e)
	}
	before := mustHistory(t, s, owner, card.ID)
	for _, post := range before {
		if post.Presented || post.Folded {
			t.Fatal("read/agent acknowledgment leaked", post.ID)
		}
	}
	page, e := s.Get(owner, card.ID, 0, 1)
	if e != nil || page.ReadThrough != page.Posts[0].ID || page.ReadThrough >= hidden.ID {
		t.Fatal("not page bounded", page, e)
	}
	oldRead := testReadCursor(t, s, owner.ID, card.ID)
	if e = s.MarkPresented(owner, card.ID, []int64{resolved.ID, info.ID, summary.ID, other.ID}); e != nil {
		t.Fatal(e)
	}
	if e = s.MarkPresented(owner, card.ID, []int64{resolved.ID}); e != nil {
		t.Fatal(e)
	}
	if oldRead != testReadCursor(t, s, owner.ID, card.ID) {
		t.Fatal("presentation changed read cursor")
	}
	for _, post := range mustHistory(t, s, owner, card.ID) {
		if post.ID == resolved.ID || post.ID == info.ID || post.ID == summary.ID || post.ID == other.ID {
			if !post.Presented || !post.Folded {
				t.Fatal("seen eligible still open", post.ID)
			}
		} else if post.Presented || post.Folded {
			t.Fatal("unseen folded", post.ID)
		}
	}
	if e = s.MarkPresented(peer, card.ID, []int64{resolved.ID, hidden.ID}); !errors.Is(e, ErrNotFound) {
		t.Fatal("private visibility", e)
	}
	for _, post := range mustHistory(t, s, peer, card.ID) {
		if post.Presented || post.Folded {
			t.Fatal("partial/other viewer presentation leaked", post.ID)
		}
	}
}
