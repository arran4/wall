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
