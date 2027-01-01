package wall

import (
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
	if _, e = s.appendBrowserReply(c.ID, "Only one eligible", "single", meta, nil, DefaultAttachmentLimits()); e != nil {
		t.Fatal(e)
	}
	after, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || len(after.Posts) != len(got.Posts)+1 || after.Card.Assignment == nil || after.Card.Assignment.AgentID != a.ID || after.Card.ClaimPending || after.Card.NextActor != NextAssignedAgent {
		t.Fatal(after, e)
	}
}

func TestFirstAvailableNoEligibleAndExplicitRecipient(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "first", "project:solo")
	b, _ := agent(t, s, "second", "project:other")
	c, e := s.PutWithInitialPostKind(a, Put{Title: "Solo", Namespace: "project:solo", ExternalID: "solo", Tags: []string{"project:solo"}, NextActor: NextOwner}, "Review", CommentAction)
	if e != nil {
		t.Fatal(e)
	}
	meta := PostMetadata{Kind: CommentInformation, ReplyDisposition: ReplyQueueAgent, ReplyAgent: b.ID, ExpectedRevision: &c.Revision}
	if _, e = s.appendBrowserReply(c.ID, "wrong", "wrong-recipient", meta, nil, DefaultAttachmentLimits()); e == nil {
		t.Fatal("explicit unavailable recipient rerouted")
	}
	if e = s.Revoke(a.ID); e != nil {
		t.Fatal(e)
	}
	before, e := s.Get(owner, c.ID, 0, 100)
	if e != nil {
		t.Fatal(e)
	}
	meta.ReplyAgent = firstAvailableAgent
	meta.ExpectedRevision = &before.Card.Revision
	if _, e = s.appendBrowserReply(c.ID, "no agent", "empty", meta, nil, DefaultAttachmentLimits()); e == nil {
		t.Fatal("empty routing accepted")
	}
	after, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || after.Card.Revision != before.Card.Revision || len(after.Posts) != len(before.Posts) {
		t.Fatal(after, e)
	}
}
