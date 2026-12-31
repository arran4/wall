package wall

import (
	"errors"
	"testing"
)

func TestFirstAvailableAtomicClaim(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "first", "project:claim")
	b, _ := agent(t, s, "second", "project:claim")
	read, _ := agent(t, s, "reader", "project:claim")
	if _, e := s.db.Exec("UPDATE agents SET can_write=0 WHERE id=?", read.ID); e != nil {
		t.Fatal(e)
	}
	outsider, _ := agent(t, s, "other", "project:other")
	c, e := s.PutWithInitialPostKind(a, Put{Title: "Claim proof", Namespace: "project:claim", ExternalID: "claim-proof", Tags: []string{"project:claim"}, NextActor: NextOwner}, "Owner review", CommentAction)
	if e != nil {
		t.Fatal(e)
	}
	meta := PostMetadata{Kind: CommentInformation, ReplyDisposition: ReplyQueueAgent, ReplyAgent: firstAvailableAgent, ExpectedRevision: &c.Revision}
	post, e := s.appendBrowserReply(c.ID, "Ready for verification", "offer-event", meta, nil, DefaultAttachmentLimits())
	if e != nil {
		t.Fatal(e)
	}
	get := func(p Principal) Card {
		t.Helper()
		v, e := s.Get(p, c.ID, 0, 100)
		if e != nil {
			t.Fatal(e)
		}
		return v.Card
	}
	checkQueue := func(p Principal, query string, n int) {
		t.Helper()
		q, e := s.List(p, Filter{Status: "all", Search: query})
		if e != nil || len(q.Cards) != n {
			t.Fatalf("%s %s: %v %v", p.ID, query, q, e)
		}
	}
	offered := get(owner)
	if !offered.ClaimPending || offered.Assignment != nil || offered.NextActor != NextNone || offered.Status != "inbox" {
		t.Fatal(offered)
	}
	late, _ := agent(t, s, "late", "project:claim")
	for _, p := range []Principal{owner, a, b} {
		checkQueue(p, "Claimable()", 1)
	}
	for _, p := range []Principal{read, outsider, late} {
		checkQueue(p, "Claimable()", 0)
	}
	for _, p := range []Principal{a, b} {
		checkQueue(p, "ActionFor(me)", 0)
	}
	for _, p := range []Principal{read, late, outsider} {
		if _, e = s.ClaimCard(p, ClaimCardInput{c.ID, offered.Revision, "denied-" + p.ID}); e == nil {
			t.Fatal("ineligible claimant succeeded", p)
		}
	}
	type result struct {
		p       Principal
		in      ClaimCardInput
		receipt ClaimReceipt
		err     error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for _, p := range []Principal{a, b} {
		go func(p Principal) {
			<-start
			in := ClaimCardInput{c.ID, offered.Revision, "claim-" + p.ID}
			r, e := s.ClaimCard(p, in)
			results <- result{p, in, r, e}
		}(p)
	}
	close(start)
	first, second := <-results, <-results
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil || second.err == nil || !first.receipt.CurrentOwnership {
		t.Fatal(first, second)
	}
	owned := get(owner)
	if owned.ClaimPending || owned.Assignment == nil || owned.Assignment.AgentID != first.p.ID || owned.NextActor != NextAssignedAgent || owned.Revision != first.receipt.ClaimedRevision || len(owned.Tags) != 1 {
		t.Fatal(owned)
	}
	checkQueue(first.p, "ActionFor(me)", 1)
	checkQueue(second.p, "ActionFor(me)", 0)
	checkQueue(owner, "Claimable()", 0)
	r, e := s.ClaimCard(first.p, first.in)
	if e != nil || !r.CurrentOwnership || r.ClaimedRevision != first.receipt.ClaimedRevision {
		t.Fatal(r, e)
	}
	retry, e := s.appendBrowserReply(c.ID, "Ready for verification", "offer-event", meta, nil, DefaultAttachmentLimits())
	if e != nil || retry.ID != post.ID || get(owner).ClaimPending {
		t.Fatal(retry, e)
	}
	// Named owner override changes ownership; claim replay must not restore it.
	meta = PostMetadata{Kind: CommentInformation, ReplyDisposition: ReplyQueueAgent, ReplyAgent: second.p.ID, ExpectedRevision: &owned.Revision}
	if _, e = s.appendBrowserReply(c.ID, "Reassign explicitly", "override-event", meta, nil, DefaultAttachmentLimits()); e != nil {
		t.Fatal(e)
	}
	r, e = s.ClaimCard(first.p, first.in)
	if e != nil || r.CurrentOwnership || r.ClaimedRevision != first.receipt.ClaimedRevision || get(owner).Assignment.AgentID != second.p.ID {
		t.Fatal(r, e)
	}
}

func TestFirstAvailableCancelAndRevocation(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "first", "project:cancel")
	b, _ := agent(t, s, "second", "project:cancel")
	c, e := s.PutWithInitialPostKind(a, Put{Title: "Cancel proof", Namespace: "project:cancel", ExternalID: "cancel-proof", Tags: []string{"project:cancel"}, NextActor: NextOwner}, "Review", CommentAction)
	if e != nil {
		t.Fatal(e)
	}
	meta := PostMetadata{Kind: CommentInformation, ReplyDisposition: ReplyQueueAgent, ReplyAgent: firstAvailableAgent, ExpectedRevision: &c.Revision}
	if _, e = s.appendBrowserReply(c.ID, "Ready", "offer", meta, nil, DefaultAttachmentLimits()); e != nil {
		t.Fatal(e)
	}
	if e = s.Revoke(b.ID); e != nil {
		t.Fatal(e)
	}
	offered, e := s.Get(owner, c.ID, 0, 100)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.ClaimCard(b, ClaimCardInput{c.ID, offered.Card.Revision, "revoked"}); e == nil {
		t.Fatal("revoked agent claimed")
	}
	if e = s.cancelClaimOffer(c.ID, offered.Card.Revision); e != nil {
		t.Fatal(e)
	}
	got, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || got.Card.ClaimPending || got.Card.NextActor != NextOwner || got.Card.Assignment == nil || got.Card.Assignment.AgentID != a.ID {
		t.Fatal(got, e)
	}
	meta.ExpectedRevision = &got.Card.Revision
	if _, e = s.appendBrowserReply(c.ID, "Only one eligible", "invalid", meta, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	after, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || len(after.Posts) != len(got.Posts) || after.Card.Revision != got.Card.Revision {
		t.Fatal(after, e)
	}
}
