package wall

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func fixtureWaitingReason(status string) string {
	if status == "blocked" || status == "hold" || status == "deferred" {
		return "Fixture waiting reason"
	}
	return ""
}

func TestWaitingReasonTransitions(t *testing.T) {
	s, now := newStore(t)
	for _, status := range []string{"blocked", "hold"} {
		if _, err := s.Put(owner, Put{Title: "Missing", Status: status, StatusReason: "  "}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "status_reason") {
			t.Fatalf("%s: %v", status, err)
		}
		c := relationPut(t, s, "Manual", "inbox")
		if _, err := s.Update(owner, Update{ID: c.ID, Status: &status, ExpectedRevision: &c.Revision}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s update: %v", status, err)
		}
		if got := relationGet(t, s, c.ID); got.Status != "inbox" || got.Revision != c.Revision {
			t.Fatal("denial mutated card", got)
		}
		c = relationUpdate(t, s, owner, Update{ID: c.ID, Status: &status, StatusReason: "Owner review or explicit wait", ExpectedRevision: &c.Revision})
		title := "Updated title"
		c = relationUpdate(t, s, owner, Update{ID: c.ID, Title: &title})
		if c.StatusReason != "Owner review or explicit wait" {
			t.Fatal("unrelated edit lost reason", c)
		}
	}
	// Legacy data remains readable and editable; no migration/backfill.
	legacy := relationPut(t, s, "Historical", "inbox")
	if _, err := s.db.Exec("UPDATE cards SET status='blocked' WHERE id=?", legacy.ID); err != nil {
		t.Fatal(err)
	}
	title := "Legacy edit"
	if _, err := s.Update(owner, Update{ID: legacy.ID, Title: &title}); err != nil {
		t.Fatal(err)
	}
	legacy = relationGet(t, s, legacy.ID)
	if _, err := s.ScheduleCard(owner, ScheduleInput{CardID: legacy.ID, ExpectedRevision: legacy.Revision, EventID: "legacy-wait", DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "blocked", NextActor: NextOwner}}); err != nil {
		t.Fatal("legacy restore authoring", err)
	}
	*now = now.Add(2 * time.Hour)
	if _, err := s.ProcessDueTimers(10); err != nil {
		t.Fatal(err)
	}
	if got := relationGet(t, s, legacy.ID); got.Status != "blocked" {
		t.Fatal("legacy blocked timer did not restore", got)
	}
}

func TestWaitingReasonEffectivePrerequisite(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "Scoped peer", "project:visible")
	source := relationPut(t, s, "Hidden source", "inbox", "project:hidden")
	target := relationPut(t, s, "Visible target", "inbox", "project:visible")
	relationAdd(t, s, Relation{SourceID: source.ID, TargetID: target.ID, Condition: Condition{Status: "done"}, TargetCondition: Condition{Status: "blocked"}, Action: RelationAction{Status: "inbox"}})
	blocked := "blocked"
	if _, err := s.Update(p, Update{ID: target.ID, Status: &blocked}); !errors.Is(err, ErrInvalid) {
		t.Fatal("hidden prerequisite justified block", err)
	}
	target = relationUpdate(t, s, owner, Update{ID: target.ID, Status: &blocked})
	th, err := s.Get(owner, target.ID, 0, 10)
	if err != nil || len(th.WaitingEvidence) != 1 || th.WaitingEvidence[0].ID != source.ID {
		t.Fatal(th.WaitingEvidence, err)
	}
	th, err = s.Get(p, target.ID, 0, 10)
	if err != nil || len(th.WaitingEvidence) != 0 {
		t.Fatal("scope leak", th.WaitingEvidence, err)
	}
	done := "done"
	relationUpdate(t, s, owner, Update{ID: source.ID, Status: &done})
	if got := relationGet(t, s, target.ID); got.Status != "inbox" {
		t.Fatal("prerequisite did not release", got)
	}
	if _, err = s.Update(owner, Update{ID: target.ID, Status: &blocked}); !errors.Is(err, ErrInvalid) {
		t.Fatal("fulfilled prerequisite justified new block", err)
	}
}

func TestWaitingReasonResourceMapping(t *testing.T) {
	s, _ := newStore(t)
	target := relationPut(t, s, "Resource target", "inbox")
	resource := resourceAdd(t, s, target, "issue", "42")
	blocked := "blocked"
	if _, err := s.Update(owner, Update{ID: target.ID, Status: &blocked}); !errors.Is(err, ErrInvalid) {
		t.Fatal("unmapped resource justified block", err)
	}
	if err := s.SetResourceMapping(owner, resource.ID, resource.Revision, ResourceMapping{State: "completed", Condition: Condition{Status: "blocked"}, Action: RelationAction{Status: "inbox"}}); err != nil {
		t.Fatal(err)
	}
	target = relationUpdate(t, s, owner, Update{ID: target.ID, Status: &blocked})
	th, err := s.Get(owner, target.ID, 0, 10)
	if err != nil || len(th.WaitingEvidence) != 1 || !th.WaitingEvidence[0].Resource {
		t.Fatal(th.WaitingEvidence, err)
	}
}

func TestWaitingReasonRuleDenialAtomic(t *testing.T) {
	s, _ := newStore(t)
	source := relationPut(t, s, "Trigger", "inbox")
	target := relationPut(t, s, "Target", "inbox")
	relationAdd(t, s, Relation{SourceID: source.ID, TargetID: target.ID, Condition: Condition{Status: "done"}, TargetCondition: Condition{Status: "inbox"}, Action: RelationAction{Status: "blocked"}})
	done := "done"
	relationUpdate(t, s, owner, Update{ID: source.ID, Status: &done})
	got := relationGet(t, s, target.ID)
	if got.Status != "inbox" || got.Revision != target.Revision {
		t.Fatal("denied rule partially changed its target", got)
	}
}

func TestWaitingReasonRuleCreatorScope(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "Rule creator", "project:visible")
	trigger := relationPut(t, s, "Visible trigger", "inbox", "project:visible")
	target := relationPut(t, s, "Visible target", "inbox", "project:visible")
	hidden := relationPut(t, s, "Hidden release prerequisite", "inbox", "project:hidden")
	relationAdd(t, s, Relation{SourceID: hidden.ID, TargetID: target.ID, Condition: Condition{Status: "done"}, TargetCondition: Condition{Status: "blocked"}, Action: RelationAction{Status: "inbox"}})
	_, err := s.CreateAgentRelation(p, AgentRelationInput{SourceID: trigger.ID, TargetID: target.ID, SourceRevision: trigger.Revision, TargetRevision: target.Revision, EventID: "scoped-trigger", RuleText: "if\n - Source: Status(done)\n - Target: Status(inbox)\nthen\n - Target.SetStatus(blocked)"})
	if err != nil {
		t.Fatal(err)
	}
	done := "done"
	relationUpdate(t, s, owner, Update{ID: trigger.ID, Status: &done})
	if got := relationGet(t, s, target.ID); got.Status != "inbox" || got.Revision != target.Revision {
		t.Fatal("owner event laundered invisible release evidence into agent rule", got)
	}
}
