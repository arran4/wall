package wall

import (
	"strings"
	"testing"
	"time"
)

func TestScopedEndOfWorkDisposition(t *testing.T) {
	s, now := newStore(t)
	a, _ := agent(t, s, "agentA", "project:shared")
	b, _ := agent(t, s, "agentB", "project:shared")
	put := func(p Principal, name string) Card {
		t.Helper()
		c, err := s.PutWithInitialPostKind(p, Put{Title: name, Namespace: "project:shared", ExternalID: name, Tags: []string{"project:shared"}, NextActor: NextAssignedAgent}, "Initial context", CommentInformation)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	runnable := put(a, "implement")
	waiting := put(a, "wait for dependency")
	peer := put(b, "peer's dependency")
	verified := put(a, "verified outcome")
	human := put(a, "real user action")
	scheduled := put(a, "next recurring check")
	blocked, done := "blocked", "done"
	for _, pair := range []struct {
		p Principal
		c Card
	}{{a, waiting}, {b, peer}} {
		relationUpdate(t, s, pair.p, Update{ID: pair.c.ID, Status: &blocked, StatusReason: "Waiting for confirmed upstream merge", ExpectedRevision: &pair.c.Revision, EventID: "blocked"})
	}
	relationUpdate(t, s, a, Update{ID: verified.ID, Status: &done, ExpectedRevision: &verified.Revision, EventID: "done"})
	post, err := s.appendEventMetadataFiles(a, human.ID, "Please confirm which version to deploy.", false, nil, nil, "request-owner", nil, DefaultAttachmentLimits(), PostMetadata{Kind: CommentAction, NextActor: NextOwner, ExpectedRevision: &human.Revision})
	if err != nil || post.IntendedActor != NextOwner {
		t.Fatal(post, err)
	}
	timer, err := s.ScheduleCard(a, ScheduleInput{CardID: scheduled.ID, ExpectedRevision: scheduled.Revision, EventID: "next-check", DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: NextAssignedAgent}})
	if err != nil || timer.Card.Status != "scheduled" {
		t.Fatal(timer, err)
	}
	assertOnly := func(p Principal, f Filter, ids ...string) {
		t.Helper()
		page, err := s.List(p, f)
		if err != nil || len(page.Cards) != len(ids) {
			t.Fatal(f, page, err)
		}
		for _, id := range ids {
			found := false
			for _, c := range page.Cards {
				if c.ID == id {
					found = true
				}
			}
			if !found {
				t.Fatal(f, id, page)
			}
		}
	}
	inbox := Filter{Status: "all", Search: "ActionFor(me)"}
	review := Filter{Status: "blocked", Assigned: true}
	assertOnly(a, inbox, runnable.ID)
	assertOnly(a, review, waiting.ID)
	assertOnly(b, review, peer.ID)
	// Reviewing Blocked does not modify the underlying state.
	before := relationGet(t, s, waiting.ID)
	assertOnly(a, review, waiting.ID)
	after := relationGet(t, s, waiting.ID)
	if before.Revision != after.Revision || after.Status != "blocked" {
		t.Fatal(before, after)
	}
	// Only after the upstream evidence is verified may the card return.
	active := "inbox"
	relationUpdate(t, s, a, Update{ID: after.ID, Status: &active, ExpectedRevision: &after.Revision, EventID: "upstream-confirmed"})
	assertOnly(a, inbox, runnable.ID, waiting.ID)
	assertOnly(a, review)
	assertOnly(b, review, peer.ID)
	*now = now.Add(time.Hour)
	if ids, err := s.ProcessDueTimers(100); err != nil || len(ids) != 1 || ids[0] != scheduled.ID {
		t.Fatal(ids, err)
	}
	assertOnly(a, inbox, runnable.ID, waiting.ID, scheduled.ID)
	g, err := s.GetGuidance(a)
	if err != nil || g.DefaultVersion != defaultGuidanceVersion {
		t.Fatal(g, err)
	}
	for _, phrase := range []string{"At the end of each work pass", "Runnable:", "Verified complete:", "Blocked:", "Scheduled:", "User action:", `{"status":"blocked","assigned":true}`, "not a new mandatory queue", "not proof of completion", "stable event_id"} {
		if !strings.Contains(g.Defaults, phrase) {
			t.Errorf("guidance missing %q", phrase)
		}
	}
}
