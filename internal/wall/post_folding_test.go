package wall

import (
	"fmt"
	"reflect"
	"testing"
)

func TestHistoricalUserRuns(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "agent", "project:test")
	peer, _ := agent(t, s, "peer", "project:test")
	c := relationPut(t, s, "historical user runs", "inbox", "project:test")
	appendPost := func(who Principal, kind string, private bool) Post {
		t.Helper()
		meta := PostMetadata{Kind: kind}
		if kind == CommentSummary {
			meta.SourceRefs = []string{"source:user-chat"}
		}
		post, e := s.AppendEventWithMetadata(who, c.ID, "comment", private, nil, fmt.Sprintf("historical:%d", len(mustHistory(t, s, owner, c.ID))), meta)
		if e != nil {
			t.Fatal(e)
		}
		return post
	}
	a := appendPost(p, CommentInformation, false)
	u1 := appendPost(owner, CommentLegacy, false)
	u2 := appendPost(owner, CommentInformation, false)
	u3 := appendPost(p, CommentSummary, false)
	b := appendPost(p, CommentInformation, false)
	assertFold := func(who Principal, after int64, limit int, want map[int64]bool) {
		t.Helper()
		thread, e := s.Get(who, c.ID, after, limit)
		if e != nil {
			t.Fatal(e)
		}
		for _, post := range thread.Posts {
			if exp, ok := want[post.ID]; ok && post.Folded != exp {
				t.Fatalf("post %d folded=%t want %t: %+v", post.ID, post.Folded, exp, thread.Posts)
			}
		}
	}
	assertFold(owner, 0, 100, map[int64]bool{a.ID: false, u1.ID: false, u2.ID: false, u3.ID: false, b.ID: false})
	present := func(who Principal) {
		t.Helper()
		var ids []int64
		for _, post := range mustHistory(t, s, who, c.ID) {
			ids = append(ids, post.ID)
		}
		if e := s.MarkPresented(who, c.ID, ids); e != nil {
			t.Fatal(e)
		}
	}
	present(owner)
	assertFold(owner, 0, 100, map[int64]bool{a.ID: true, u1.ID: false, u2.ID: false, u3.ID: false, b.ID: false})
	before := relationGet(t, s, c.ID)
	tail := appendPost(owner, CommentLegacy, false)
	assertFold(owner, 0, 100, map[int64]bool{a.ID: true, u1.ID: true, u2.ID: true, u3.ID: true, b.ID: true, tail.ID: false})
	assertFold(owner, u1.ID, 1, map[int64]bool{u2.ID: true})
	assertFold(owner, a.ID, 1, map[int64]bool{u1.ID: true})
	assertFold(owner, u2.ID, 1, map[int64]bool{u3.ID: true})
	for _, post := range mustHistory(t, s, owner, c.ID) {
		if post.Done {
			t.Fatal("projection completed a post")
		}
		if post.ID == u1.ID || post.ID == u2.ID || post.ID == u3.ID {
			if !post.HistoryFold {
				t.Fatal("history fold label missing")
			}
		}
	}
	if after := relationGet(t, s, c.ID); after.Status != before.Status || after.NextActor != before.NextActor || after.OpenActions != before.OpenActions {
		t.Fatal("presentation changed routing")
	}
	// A private open agent note changes the owner's visible run only. Peers
	// must select the nearest *authorized* agent, with no hidden boundary leak.
	hidden := appendPost(p, CommentLegacy, true)
	u4 := appendPost(owner, CommentLegacy, false)
	next := appendPost(p, CommentInformation, false)
	_ = appendPost(owner, CommentLegacy, false)
	present(owner)
	present(peer)
	assertFold(owner, tail.ID, 100, map[int64]bool{hidden.ID: false, u4.ID: false, next.ID: true})
	assertFold(peer, tail.ID, 100, map[int64]bool{u4.ID: true, next.ID: true})
	assertFold(peer, tail.ID, 1, map[int64]bool{u4.ID: true})
	// A genuinely unresolved agent action is not folded merely because a later
	// owner reply exists. An explicitly actionable owner stays open even when
	// bounded by old information panels.
	action := appendPost(p, CommentAction, false)
	actionOwner := appendPost(owner, CommentAction, false)
	openUser := appendPost(owner, CommentLegacy, false)
	end := appendPost(p, CommentInformation, false)
	_ = appendPost(owner, CommentLegacy, false)
	present(owner)
	assertFold(owner, action.ID-1, 100, map[int64]bool{action.ID: false, actionOwner.ID: false, openUser.ID: false, end.ID: true})
	if e := s.SetPostDoneWithEvidence(p, c.ID, action.ID, true, "verified specific result"); e != nil {
		t.Fatal(e)
	}
	assertFold(owner, action.ID-1, 100, map[int64]bool{action.ID: true, actionOwner.ID: false, openUser.ID: true, end.ID: true})
	thread := mustHistory(t, s, owner, c.ID)
	if thread[len(thread)-4].Done {
		t.Fatal("owner action silently resolved")
	}
	// A bounded parent preview at b must not use a later parent reply to fold
	// b (or the user run before it). Earlier parent pages retain same defaults.
	child, e := s.Fork(owner, Fork{ID: c.ID, PostID: b.ID, Title: "Parent preview", RequestID: "historical-parent"})
	if e != nil {
		t.Fatal(e)
	}
	preview, e := s.ParentContext(owner, child.ID, 0, 2)
	if e != nil {
		t.Fatal(e)
	}
	if preview.Posts[0].ID != u3.ID || preview.Posts[0].Folded || preview.Posts[1].Folded {
		t.Fatalf("future parent activity influenced snapshot: %+v", preview.Posts)
	}
	older, e := s.ParentContext(owner, child.ID, preview.Before, 2)
	if e != nil {
		t.Fatal(e)
	}
	if older.Posts[0].ID != u1.ID || older.Posts[0].Folded || older.Posts[1].Folded {
		t.Fatalf("parent boundary inconsistent: %+v", older.Posts)
	}
	// Merely computing the presentation never affects the durable post/read state.
	beforePosts := mustHistory(t, s, owner, c.ID)
	beforeRead := testReadCursor(t, s, owner.ID, c.ID)
	_ = mustHistory(t, s, owner, c.ID)
	if !reflect.DeepEqual(beforePosts, mustHistory(t, s, owner, c.ID)) || beforeRead != testReadCursor(t, s, owner.ID, c.ID) {
		t.Fatal("reading projection mutated data")
	}
}

func mustHistory(t *testing.T, s *Store, p Principal, id string) []Post {
	t.Helper()
	thread, e := s.Get(p, id, 0, 100)
	if e != nil {
		t.Fatal(e)
	}
	return thread.Posts
}

func TestDirectedSummaryBreaksHistoricalFoldWithoutPeerReadLeak(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "writer", "project:notice")
	peer, _ := agent(t, s, "peer", "project:notice")
	c := relationPut(t, s, "notice boundary", "inbox", "project:notice")
	add := func(who Principal, kind string, attention bool, body string) Post {
		t.Helper()
		meta := PostMetadata{Kind: kind, OwnerAttention: attention}
		if kind == CommentSummary {
			meta.SourceRefs = []string{"source:chat"}
		}
		post, e := s.AppendEventWithMetadata(who, c.ID, body, false, nil, body, meta)
		if e != nil {
			t.Fatal(e)
		}
		return post
	}
	a := add(p, CommentInformation, false, "earlier information")
	user := add(owner, CommentLegacy, false, "owner comment")
	notice := add(p, CommentSummary, true, "directed summary")
	_ = add(p, CommentInformation, false, "later information")
	_ = add(owner, CommentLegacy, false, "tail")
	page, e := s.Get(owner, c.ID, a.ID, 1)
	if e != nil || len(page.Posts) != 1 || page.Posts[0].ID != user.ID || page.Posts[0].Folded {
		t.Fatal(page, e)
	}
	page, e = s.Get(owner, c.ID, user.ID, 1)
	if e != nil || len(page.Posts) != 1 || page.Posts[0].ID != notice.ID || page.Posts[0].Folded || !page.Posts[0].AttentionPending {
		t.Fatal(page, e)
	}
	peerBefore, e := s.Get(peer, c.ID, 0, 100)
	if e != nil {
		t.Fatal(e)
	}
	child, e := s.Fork(owner, Fork{ID: c.ID, PostID: notice.ID, Title: "Notice source", RequestID: "notice-fork"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.ParentContext(owner, child.ID, 0, 20); e != nil {
		t.Fatal(e)
	}
	page, e = s.Get(owner, c.ID, user.ID, 1)
	if e != nil || len(page.AttentionPosts) != 1 {
		t.Fatal(page, e)
	}
	if e = s.MarkOpened(owner, c.ID, page.ReadThrough, page.AttentionPosts); e != nil {
		t.Fatal(e)
	}
	ackNoticePage(t, s, c.ID, user.ID, page.AttentionPosts)
	peerAfter, e := s.Get(peer, c.ID, 0, 100)
	if e != nil || !reflect.DeepEqual(peerBefore.Posts, peerAfter.Posts) {
		t.Fatal("owner notice acknowledgment leaked into peer projection", e)
	}
}
