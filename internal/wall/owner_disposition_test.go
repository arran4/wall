package wall

import (
	"errors"
	"testing"
)

func TestOptionsDispositionAtomicReceiptNoComment(t *testing.T) {
	s, _ := newStore(t)
	c, e := s.Put(owner, Put{Title: "Standalone proof", NextActor: NextOwner})
	if e != nil {
		t.Fatal(e)
	}
	in := optionDispositionInput{Revision: c.Revision, Disposition: ReplyComplete, Navigation: navStay}
	one, e := s.applyOptionDisposition(c.ID, "option-proof", in)
	if e != nil || one.Revision <= c.Revision {
		t.Fatal(one, e)
	}
	two, e := s.applyOptionDisposition(c.ID, "option-proof", in)
	if e != nil || one != two {
		t.Fatal(two, e)
	}
	after, e := s.Get(owner, c.ID, 0, 20)
	if e != nil || after.Card.Status != "done" || len(after.Posts) != 0 {
		t.Fatal(after, e)
	}
	in.Navigation = navBack
	if _, e = s.applyOptionDisposition(c.ID, "option-proof", in); !errors.Is(e, errMutationEventConflict) {
		t.Fatal(e)
	}
	if _, e = s.applyOptionDisposition(c.ID, "stale-new", in); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	in = optionDispositionInput{Revision: after.Card.Revision, Disposition: ReplyUnchanged, Navigation: navStay}
	noop, e := s.applyOptionDisposition(c.ID, "none", in)
	if e != nil || noop.Revision != after.Card.Revision {
		t.Fatal(noop, e)
	}
}

func TestRapidOwnerDispositionSelectedActionAndNotice(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "writer", "project:rapid")
	c, e := s.PutWithInitialPostKind(p, Put{Title: "Rapid selected action", Namespace: "project:rapid", ExternalID: "rapid", Tags: []string{"project:rapid"}, NextActor: NextOwner}, "One owner task", CommentAction)
	if e != nil {
		t.Fatal(e)
	}
	appendPost := func(body, kind, route string, attention bool) Post {
		t.Helper()
		now, e := s.Get(owner, c.ID, 0, 100)
		if e != nil {
			t.Fatal(e)
		}
		meta := PostMetadata{Kind: kind, NextActor: route, OwnerAttention: attention}
		if route != "" {
			meta.ExpectedRevision = &now.Card.Revision
		}
		post, e := s.AppendEventWithMetadata(p, c.ID, body, false, nil, body, meta)
		if e != nil {
			t.Fatal(e)
		}
		return post
	}
	initial, e := s.Get(owner, c.ID, 0, 100)
	if e != nil {
		t.Fatal(e)
	}
	a := initial.Posts[0]
	b := appendPost("Another owner task", CommentAction, NextOwner, false)
	n := appendPost("Directed report", CommentInformation, "", true)
	if a.IntendedActor != NextOwner || b.IntendedActor != NextOwner {
		t.Fatalf("bad fixture: %+v %+v", a, b)
	}
	thread, e := s.Get(owner, c.ID, 0, 100)
	if e != nil {
		t.Fatal(e)
	}
	base := optionDispositionInput{Revision: thread.Card.Revision, Disposition: ReplyUnchanged, Navigation: navStay}
	done := base
	done.CompletePostID = a.ID
	invalid := done
	invalid.Disposition = ReplyComplete
	if _, e = s.applyOptionDisposition(c.ID, "cannot-close", invalid); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	invalid = done
	invalid.CompletePostID = n.ID
	if _, e = s.applyOptionDisposition(c.ID, "not-action", invalid); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	invalid = done
	invalid.PageAfter = a.ID
	if _, e = s.applyOptionDisposition(c.ID, "not-visible", invalid); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	invalid = done
	invalid.Disposition = ReplyQueueAgent
	invalid.Agent = "missing-agent"
	if _, e = s.applyOptionDisposition(c.ID, "invalid-route", invalid); e == nil {
		t.Fatal("invalid route accepted")
	}
	after, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || after.Posts[0].Done {
		t.Fatal(after, e)
	}
	one, e := s.applyOptionDisposition(c.ID, "selected", done)
	if e != nil || !one.PostChanged {
		t.Fatal(one, e)
	}
	two, e := s.applyOptionDisposition(c.ID, "selected", done)
	if e != nil || one != two {
		t.Fatal(two, e)
	}
	invalid = done
	invalid.CompletePostID = b.ID
	if _, e = s.applyOptionDisposition(c.ID, "selected", invalid); !errors.Is(e, errMutationEventConflict) {
		t.Fatal(e)
	}
	after, e = s.Get(owner, c.ID, 0, 100)
	if e != nil || len(after.Posts) != 3 || !after.Posts[0].Done || after.Posts[1].Done || after.Card.Status != thread.Card.Status || after.Card.NextActor != thread.Card.NextActor || !after.Card.OwnerAttention {
		t.Fatal(after, e)
	}
	ack := optionDispositionInput{Revision: after.Card.Revision, Disposition: ReplyUnchanged, Navigation: navStay, NoticeIDs: []int64{n.ID}}
	invalid = ack
	invalid.NoticeIDs = []int64{n.ID, b.ID}
	if _, e = s.applyOptionDisposition(c.ID, "mixed-notice", invalid); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	ackReceipt, e := s.applyOptionDisposition(c.ID, "ack", ack)
	if e != nil || !ackReceipt.PostChanged {
		t.Fatal(ackReceipt, e)
	}
	retried, e := s.applyOptionDisposition(c.ID, "ack", ack)
	if e != nil || retried != ackReceipt {
		t.Fatal(retried, e)
	}
	after, e = s.Get(owner, c.ID, 0, 100)
	if e != nil || after.Card.OwnerAttention || after.Posts[1].Done || after.Card.NextActor != thread.Card.NextActor || len(after.Posts) != 3 {
		t.Fatal(after, e)
	}
}
