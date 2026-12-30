package wall

import (
	"errors"
	"testing"
)

func TestNextActorRoutingAndIntendedActions(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "worker", "project:a")
	peer, _ := agent(t, s, "peer", "project:a")
	legacy := relationPut(t, s, "legacy", "inbox", "project:a")
	c, e := s.PutWithInitialPostKind(p, Put{Title: "Agent task", Namespace: "project:a", ExternalID: "one", Tags: []string{"project:a"}, NextActor: NextAssignedAgent}, "Work in progress", CommentInformation)
	if e != nil || c.Assignment == nil || c.Assignment.AgentID != p.ID || c.Assignment.Pending || c.NextActor != NextAssignedAgent {
		t.Fatal(c, e)
	}
	check := func(actor Principal, q string, want ...string) {
		t.Helper()
		page, e := s.List(actor, Filter{Status: "all", Search: q})
		if e != nil || len(page.Cards) != len(want) {
			t.Fatal(q, page, e)
		}
		for _, id := range want {
			found := false
			for _, c := range page.Cards {
				if c.ID == id {
					found = true
				}
			}
			if !found {
				t.Fatal(q, id, page)
			}
		}
	}
	check(owner, "ActionFor(owner)", legacy.ID)
	check(owner, "=AND(ActionFor(assigned_agent) AssignedTo(\""+p.ID+"\"))", c.ID)
	check(p, "ActionFor(assigned_agent)", c.ID)
	check(peer, "ActionFor(assigned_agent)")
	if peerCard, e := s.Get(peer, c.ID, 0, 100); e != nil || peerCard.Card.Assignment != nil {
		t.Fatal(peerCard, e)
	}
	if _, e = s.Update(peer, Update{ID: c.ID, NextActor: ptrComment(NextOwner), ExpectedRevision: &c.Revision, EventID: "peer"}); !errors.Is(e, ErrScope) {
		t.Fatal("peer route", e)
	}
	meta := PostMetadata{Kind: CommentAction, NextActor: NextOwner, ExpectedRevision: &c.Revision}
	action, e := s.AppendEventWithMetadata(p, c.ID, "Review exact diff", false, nil, "handoff", meta)
	if e != nil || action.Done || action.IntendedActor != NextOwner || action.NextActor != NextOwner || action.CardRevision <= c.Revision {
		t.Fatal(action, e)
	}
	check(owner, "ActionFor(owner)", legacy.ID, c.ID)
	retry, e := s.AppendEventWithMetadata(p, c.ID, "Review exact diff", false, nil, "handoff", meta)
	if e != nil || retry.ID != action.ID || retry.CardRevision != action.CardRevision {
		t.Fatal(retry, e)
	}
	if e = s.MarkRead(owner, c.ID, action.ID); e != nil {
		t.Fatal(e)
	}
	check(owner, "ActionFor(owner)", legacy.ID, c.ID)
	if _, e = s.AppendEventWithMetadata(owner, c.ID, "Reviewed, please verify merge", false, nil, "", PostMetadata{Kind: CommentLegacy}); e != nil {
		t.Fatal(e)
	}
	thread, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || thread.Card.NextActor != NextAssignedAgent || thread.Posts[1].Done {
		t.Fatal(thread, e)
	}
	// Closing and informational updates do not reopen; new public action does.
	if e = s.SetPostDoneWithEvidence(owner, c.ID, action.ID, true, "Verified actual merge"); e != nil {
		t.Fatal(e)
	}
	// Explicitly resolve the legacy reply as well; no fake success is derived from reply handoff.
	if e = s.SetPostDone(owner, c.ID, thread.Posts[2].ID, true); e != nil {
		t.Fatal(e)
	}
	c = relationGet(t, s, c.ID)
	if c.Status != "inbox" || c.NextActor != NextAssignedAgent || c.OpenActions != 0 {
		t.Fatal("comment resolution changed lifecycle or destination", c)
	}
	c = relationUpdate(t, s, owner, Update{ID: c.ID, Status: ptrComment("done")})
	if c.Status != "done" || c.NextActor != NextNone {
		t.Fatal(c)
	}
	info, e := s.AppendEventWithMetadata(p, c.ID, "Closing report", false, nil, "info", PostMetadata{Kind: CommentInformation})
	if e != nil || info.Done || info.NextActor != NextNone {
		t.Fatal(info, e)
	}
	c = relationGet(t, s, c.ID)
	if c.Status != "done" {
		t.Fatal(c)
	}
	newAction, e := s.AppendEventWithMetadata(p, c.ID, "Install verified package", false, nil, "followup", PostMetadata{Kind: CommentAction})
	if e != nil || newAction.NextActor != NextOwner || newAction.Done {
		t.Fatal(newAction, e)
	}
	c = relationGet(t, s, c.ID)
	if c.Status != "inbox" || c.NextActor != NextOwner {
		t.Fatal(c)
	}
}

func TestTerminalDispositionDoesNotReactivate(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "worker", "project:a")
	c, e := s.PutWithInitialPostKind(p, Put{Title: "Work", Namespace: "project:a", ExternalID: "terminal", Tags: []string{"project:a"}, NextActor: NextAssignedAgent}, "Do work", CommentAction)
	if e != nil {
		t.Fatal(e)
	}
	failed := "failed"
	if _, e = s.Update(p, Update{ID: c.ID, Status: &failed, ExpectedRevision: &c.Revision, EventID: "no", StatusReason: "Could not finish"}); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if _, e = s.Update(owner, Update{ID: c.ID, Status: &failed, ExpectedRevision: &c.Revision}); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	c, e = s.Update(owner, Update{ID: c.ID, Status: &failed, StatusReason: "No longer want to continue", ExpectedRevision: &c.Revision})
	if e != nil || c.Status != failed || c.NextActor != NextNone || c.StatusReason != "No longer want to continue" || c.OpenActions != 1 {
		t.Fatal(c, e)
	}
	if _, e = s.AppendEventWithMetadata(p, c.ID, "Possible future approach", false, nil, "future", PostMetadata{Kind: CommentAction}); e != nil {
		t.Fatal(e)
	}
	c = relationGet(t, s, c.ID)
	if c.Status != failed || c.NextActor != NextNone || c.OpenActions != 2 {
		t.Fatal(c)
	}
	inbox := "inbox"
	if _, e = s.Update(p, Update{ID: c.ID, Status: &inbox, ExpectedRevision: &c.Revision}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	c, e = s.Update(owner, Update{ID: c.ID, Status: &inbox, ExpectedRevision: &c.Revision})
	if e != nil || c.NextActor != NextOwner || c.OpenActions != 2 {
		t.Fatal(c, e)
	}
	hist, e := s.StatusHistory(owner, c.ID, 100)
	if e != nil || len(hist) != 3 || hist[1].To != "failed" || hist[1].Reason != "No longer want to continue" {
		t.Fatal(hist, e)
	}
}

func TestOwnerCommentCompletionDoesNotImplicitlyHandoff(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "worker", "project:a")
	c, e := s.PutWithInitialPostKind(p, Put{Title: "Work", Namespace: "project:a", ExternalID: "agent-next", Tags: []string{"project:a"}, NextActor: NextAssignedAgent}, "Publish after review", CommentAction)
	if e != nil {
		t.Fatal(e)
	}
	action, e := s.AppendEventWithMetadata(p, c.ID, "Review diff", false, nil, "owner-review", PostMetadata{Kind: CommentAction, NextActor: NextOwner, ExpectedRevision: &c.Revision})
	if e != nil || action.IntendedActor != NextOwner {
		t.Fatal(action, e)
	}
	if e = s.SetPostDoneWithEvidence(owner, c.ID, action.ID, true, "Reviewed exact diff"); e != nil {
		t.Fatal(e)
	}
	c = relationGet(t, s, c.ID)
	if c.Status != "inbox" || c.NextActor != NextOwner || c.OpenActions != 1 {
		t.Fatal("implicit handoff", c)
	}
	c = relationUpdate(t, s, owner, Update{ID: c.ID, NextActor: ptrComment(NextAssignedAgent), ExpectedRevision: &c.Revision})
	if c.NextActor != NextAssignedAgent || c.OpenActions != 1 {
		t.Fatal(c)
	}
}

func TestBatchActorHandoffUsesOuterReceipt(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "worker", "project:a")
	create := CardBatch{Items: []CardBatchItem{{EventID: "create", Namespace: "project:a", ExternalID: "batch-route", Create: &BatchCreate{Title: "Task", Tags: []string{"project:a"}, InitialPost: "Pending", NextActor: NextAssignedAgent}}}}
	r, e := s.ApplyCardBatch(p, create)
	if e != nil || r.Items[0].Status != "applied" {
		t.Fatal(r, e)
	}
	item := CardBatch{Items: []CardBatchItem{{EventID: "route", CardID: r.Items[0].CardID, Update: &BatchUpdate{ExpectedRevision: r.Items[0].Revision, NextActor: ptrComment(NextOwner)}}}}
	r, e = s.ApplyCardBatch(p, item)
	if e != nil || r.Items[0].Status != "applied" {
		t.Fatal(r, e)
	}
	if c := relationGet(t, s, r.Items[0].CardID); c.NextActor != NextOwner {
		t.Fatal(c)
	}
	r, e = s.ApplyCardBatch(p, item)
	if e != nil || r.Items[0].Status != "replayed" {
		t.Fatal(r, e)
	}
	var n int
	if e = s.db.QueryRow("SELECT count(*) FROM mutation_receipts").Scan(&n); e != nil || n != 0 {
		t.Fatal(n, e)
	}
}

func TestPrincipalRelativeInboxDoesNotFollowSharedTag(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "Alpha", "project:shared")
	b, _ := agent(t, s, "Beta", "project:shared")
	human := relationPut(t, s, "Owner task", "inbox", "project:shared")
	put := func(p Principal, id string) Card {
		t.Helper()
		c, e := s.PutWithInitialPostKind(p, Put{Title: id, Namespace: "project:shared", ExternalID: id, Tags: []string{"project:shared"}, NextActor: NextAssignedAgent}, "Work", CommentInformation)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	one, two := put(a, "Alpha task"), put(b, "Beta task")
	for _, test := range []struct {
		p      Principal
		search string
		ids    []string
	}{
		{owner, "ActionFor(me)", []string{human.ID}},
		{a, "ActionFor(me)", []string{one.ID}},
		{b, "ActionFor(me)", []string{two.ID}},
		{owner, "ActionFor(assigned_agent)", []string{one.ID, two.ID}},
		{a, "Status(inbox)", []string{human.ID, one.ID, two.ID}},
	} {
		page, e := s.List(test.p, Filter{Status: "all", Search: test.search})
		if e != nil || len(page.Cards) != len(test.ids) {
			t.Fatal(test, page, e)
		}
		for _, id := range test.ids {
			found := false
			for _, c := range page.Cards {
				if c.ID == id {
					found = true
				}
			}
			if !found {
				t.Fatal(test, page)
			}
		}
	}
}
