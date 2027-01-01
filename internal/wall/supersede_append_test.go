package wall

import (
	"errors"
	"reflect"
	"testing"
)

func TestAppendAtomicallySupersedesSelectedActions(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "Agent", "project:test")
	outside, _ := agent(t, s, "Outside", "project:outside")
	c := relationPut(t, s, "Workstream", "inbox", "project:test")
	other := relationPut(t, s, "Other", "inbox", "project:test")
	appendAction := func(card, event string, metadata PostMetadata) Post {
		t.Helper()
		post, e := s.AppendEventWithMetadata(p, card, event, false, nil, event, metadata)
		if e != nil {
			t.Fatal(e)
		}
		return post
	}
	a := appendAction(c.ID, "a", PostMetadata{Kind: CommentAction})
	b := appendAction(c.ID, "b", PostMetadata{Kind: CommentAction})
	unrelated := appendAction(c.ID, "unrelated", PostMetadata{Kind: CommentAction})
	note := appendAction(c.ID, "info", PostMetadata{Kind: CommentInformation})
	cross := appendAction(other.ID, "cross", PostMetadata{Kind: CommentAction})
	private, e := s.AppendEventWithMetadata(p, c.ID, "Private note", true, nil, "private", PostMetadata{Kind: CommentLegacy})
	if e != nil {
		t.Fatal(e)
	}
	meta := PostMetadata{Kind: CommentAction, SupersedesPostIDs: []int64{a.ID, b.ID}, SupersedeReason: "Corrected procedure replaces both instructions"}
	baseline := relationGet(t, s, c.ID)
	assertUnchanged := func() {
		t.Helper()
		th, err := s.Get(owner, c.ID, 0, 100)
		if err != nil || len(th.Posts) != 5 || th.Posts[0].Done || th.Posts[1].Done || th.Card.OpenActions != baseline.OpenActions {
			t.Fatal(th, err)
		}
	}
	for _, ids := range [][]int64{{a.ID, cross.ID}, {a.ID, note.ID}, {a.ID, private.ID}, {a.ID, a.ID}, {a.ID, 9999999}, {a.ID, -1}} {
		invalid := meta
		invalid.SupersedesPostIDs = ids
		if _, err := s.AppendEventWithMetadata(p, c.ID, "invalid", false, nil, "bad-event", invalid); !errors.Is(err, ErrInvalid) {
			t.Fatal(ids, err)
		}
		assertUnchanged()
	}
	invalid := meta
	invalid.SupersedeReason = ""
	if _, err := s.AppendEventWithMetadata(p, c.ID, "invalid", false, nil, "bad-event", invalid); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	invalid = meta
	invalid.Kind = CommentInformation
	if _, err := s.AppendEventWithMetadata(p, c.ID, "invalid", false, nil, "bad-event", invalid); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := s.AppendEventWithMetadata(p, c.ID, "invalid", false, nil, "", meta); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := s.AppendEventWithMetadata(outside, c.ID, "invalid", false, nil, "bad-event", meta); err == nil {
		t.Fatal("scope bypass")
	}
	// A later-stage close refusal rolls back both the new post and old resolutions.
	closeMeta := meta
	closeMeta.ReplyDisposition = ReplyComplete
	closeMeta.ExpectedRevision = &baseline.Revision
	if _, err := s.AppendEventWithMetadata(owner, c.ID, "wrong close", false, nil, "close", closeMeta); err == nil {
		t.Fatal("closed card with a new action")
	}
	assertUnchanged()
	post, e := s.AppendEventWithMetadata(p, c.ID, "Corrected command", false, nil, "replace", meta)
	if e != nil || post.Done || !reflect.DeepEqual(post.SupersededPostIDs, []int64{a.ID, b.ID}) {
		t.Fatal(post, e)
	}
	th, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || len(th.Posts) != 6 || th.Card.OpenActions != 2 || th.Card.Status != baseline.Status || th.Card.NextActor != baseline.NextActor {
		t.Fatal(th, e)
	}
	for _, x := range th.Posts {
		if x.ID == a.ID || x.ID == b.ID {
			if !x.Done || x.ResolutionOutcome != "superseded" || x.FollowUpPostID != post.ID || x.ResolvedEvidence != meta.SupersedeReason || x.ResolvedBy != p.ID {
				t.Fatal(x)
			}
			var n int
			if e = s.db.QueryRow("SELECT COUNT(*) FROM post_resolution_history WHERE post_id=? AND outcome='superseded' AND follow_up_post_id=?", x.ID, post.ID).Scan(&n); e != nil || n != 1 {
				t.Fatal(n, e)
			}
		} else if x.ID == unrelated.ID || x.ID == post.ID {
			if x.Done {
				t.Fatal("unrelated/new action resolved", x)
			}
		}
	}
	// Receipt lookup precedes target validation, including after resolving the replacement.
	if _, e = s.SetPostResolution(p, c.ID, post.ID, ResolutionInput{Done: true, Outcome: "completed", Evidence: "Verified actual result"}); e != nil {
		t.Fatal(e)
	}
	retry, e := s.AppendEventWithMetadata(p, c.ID, "Corrected command", false, nil, "replace", meta)
	if e != nil || retry.ID != post.ID || !reflect.DeepEqual(retry.SupersededPostIDs, post.SupersededPostIDs) {
		t.Fatal(retry, e)
	}
	conflict := meta
	conflict.SupersedeReason = "Different reason"
	if _, e = s.AppendEventWithMetadata(p, c.ID, "Corrected command", false, nil, "replace", conflict); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if _, e = s.AppendEventWithMetadata(p, c.ID, "Another action", false, nil, "new-replace", meta); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
}
