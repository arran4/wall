package wall

import (
	"errors"
	"strings"
	"testing"
)

func invalidationView(t *testing.T, s *Store, id string, rule int64) RelationView {
	t.Helper()
	v, e := s.ListRelations(owner, id)
	if e != nil {
		t.Fatal(e)
	}
	for _, r := range v.Relations {
		if r.ID == rule {
			return r
		}
	}
	t.Fatal("missing relation", rule)
	return RelationView{}
}
func TestRelationInvalidationDSL(t *testing.T) {
	text := agentRuleText + "\ninvalidate\n - Target.NoLongerMatches()\n - Source: (Status(failed) OR Label(hold)) AND NOT Label(ready)"
	var p RelationInvalidation
	c, g, a, e := parseRuleDSL(text, &p)
	if e != nil {
		t.Fatal(e)
	}
	canonical := formatRuleDSL(c, g, a, &p)
	c2, g2, a2, e2 := parseRuleDSL(canonical, &p)
	if e2 != nil || formatRuleDSL(c2, g2, a2, &p) != canonical || !p.TargetLosesGuard {
		t.Fatal(p)
	}
	if _, _, _, e = parseRuleDSL(text); !errors.Is(e, ErrInvalid) {
		t.Fatal("unexpected acceptance outside relation contract", e)
	}
	for _, v := range []string{agentRuleText + "\ninvalidate", agentRuleText + "\ninvalidate\n - AfterApplied()\n - AfterApplied()", strings.Replace(agentRuleText, " - Target: Status(blocked)\n", "", 1) + "\ninvalidate\n - Target.NoLongerMatches()", agentRuleText + "\ninvalidate\n - Target.SetStatus(inbox)"} {
		if _, _, _, e = parseRuleDSL(v, &p); !errors.Is(e, ErrInvalid) {
			t.Fatal("accepted", v, e)
		}
	}
}
func TestRelationInvalidationOwnActionAndNoReplay(t *testing.T) {
	s, _ := newStore(t)
	a := relationPut(t, s, "prerequisite", "inbox")
	b := relationPut(t, s, "dependent", "blocked")
	child := relationPut(t, s, "next", "blocked")
	r := relationAdd(t, s, Relation{SourceID: a.ID, TargetID: b.ID, Condition: Condition{Status: "done"}, TargetCondition: Condition{Status: "blocked"}, Action: RelationAction{Status: "inbox"}, Invalidation: &RelationInvalidation{TargetLosesGuard: true}})
	relationAdd(t, s, Relation{SourceID: b.ID, TargetID: child.ID, Condition: Condition{Status: "inbox"}, TargetCondition: Condition{Status: "blocked"}, Action: RelationAction{Status: "inbox"}})
	done, inbox, blocked := "done", "inbox", "blocked"
	rev := a.Revision
	u := Update{ID: a.ID, Status: &done, ExpectedRevision: &rev, EventID: "close-one"}
	relationUpdate(t, s, owner, u)
	target := relationGet(t, s, b.ID)
	if target.Status != "inbox" || relationGet(t, s, child.ID).Status != "inbox" {
		t.Fatal(target)
	}
	v := invalidationView(t, s, a.ID, r.ID)
	if v.Enabled || v.InvalidatedAt == 0 || v.InvalidatedReason != "target_condition_lost" || v.InvalidatedCardID != b.ID || v.InvalidatedRevision != target.Revision || v.LastOutcome != "applied" || !strings.Contains(v.RuleText, "Target.NoLongerMatches()") {
		t.Fatal(v)
	}
	replay := relationUpdate(t, s, owner, u)
	if replay.Status != "done" || invalidationView(t, s, b.ID, r.ID).InvalidatedAt != v.InvalidatedAt {
		t.Fatal("retry changed lifecycle")
	}
	relationUpdate(t, s, owner, Update{ID: b.ID, Status: &blocked})
	relationUpdate(t, s, owner, Update{ID: a.ID, Status: &inbox})
	relationUpdate(t, s, owner, Update{ID: a.ID, Status: &done})
	if relationGet(t, s, b.ID).Status != "blocked" || invalidationView(t, s, a.ID, r.ID).Enabled {
		t.Fatal("invalidated rule reenabled")
	}
}
func TestRelationInvalidationGuardTransitions(t *testing.T) {
	s, _ := newStore(t)
	a := relationPut(t, s, "source", "inbox")
	b := relationPut(t, s, "target", "inbox")
	r := relationAdd(t, s, Relation{SourceID: a.ID, TargetID: b.ID, Condition: Condition{Status: "done"}, TargetCondition: Condition{Status: "blocked"}, Action: RelationAction{Status: "inbox"}, Invalidation: &RelationInvalidation{TargetLosesGuard: true}})
	if !invalidationView(t, s, a.ID, r.ID).Enabled {
		t.Fatal("false at creation invalidated")
	}
	title := "unrelated"
	relationUpdate(t, s, owner, Update{ID: b.ID, Title: &title})
	if !invalidationView(t, s, a.ID, r.ID).Enabled {
		t.Fatal("false to false invalidated")
	}
	blocked, inbox, done := "blocked", "inbox", "done"
	relationUpdate(t, s, owner, Update{ID: b.ID, Status: &blocked})
	if !invalidationView(t, s, a.ID, r.ID).Enabled {
		t.Fatal("guard gained invalidated")
	}
	relationUpdate(t, s, owner, Update{ID: b.ID, Status: &inbox})
	if v := invalidationView(t, s, a.ID, r.ID); v.Enabled || v.LastOutcome != "" || v.InvalidatedReason != "target_condition_lost" {
		t.Fatal(v)
	}
	next := relationPut(t, s, "next", "blocked")
	r2 := relationAdd(t, s, Relation{SourceID: a.ID, TargetID: next.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "inbox"}, Invalidation: &RelationInvalidation{SourceWhen: []string{"Status(done) AND Label(hold)"}}})
	hold := []string{"hold"}
	relationUpdate(t, s, owner, Update{ID: a.ID, Status: &done, Labels: &hold})
	if v := invalidationView(t, s, a.ID, r2.ID); v.Enabled || v.LastOutcome != "" || v.InvalidatedReason != "source_invalidation_condition_met" || relationGet(t, s, next.ID).Status != "blocked" {
		t.Fatal(v)
	}
	r3 := relationAdd(t, s, Relation{SourceID: a.ID, TargetID: next.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "inbox"}, Invalidation: &RelationInvalidation{SourceLosesGuard: true}})
	relationUpdate(t, s, owner, Update{ID: a.ID, Status: &inbox})
	if v := invalidationView(t, s, a.ID, r3.ID); v.Enabled || v.InvalidatedReason != "source_condition_lost" {
		t.Fatal(v)
	}
}
func TestRelationInvalidationOneShotOnlyAppliedAndRevoked(t *testing.T) {
	s, _ := newStore(t)
	a := relationPut(t, s, "source", "inbox", "project:alpha")
	b := relationPut(t, s, "target", "inbox", "project:alpha")
	r := relationAdd(t, s, Relation{SourceID: a.ID, TargetID: b.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "inbox"}, Invalidation: &RelationInvalidation{AfterApplied: true}})
	done, inbox, blocked := "done", "inbox", "blocked"
	relationUpdate(t, s, owner, Update{ID: a.ID, Status: &done})
	if v := invalidationView(t, s, a.ID, r.ID); !v.Enabled || v.LastOutcome != "unchanged" {
		t.Fatal(v)
	}
	relationUpdate(t, s, owner, Update{ID: b.ID, Status: &blocked})
	relationUpdate(t, s, owner, Update{ID: a.ID, Status: &inbox})
	relationUpdate(t, s, owner, Update{ID: a.ID, Status: &done})
	if v := invalidationView(t, s, a.ID, r.ID); v.Enabled || v.InvalidatedReason != "after_applied" || v.LastOutcome != "applied" {
		t.Fatal(v)
	}
	p, _ := agent(t, s, "alpha", "project:alpha")
	a = relationGet(t, s, a.ID)
	b = relationGet(t, s, b.ID)
	b = relationUpdate(t, s, owner, Update{ID: b.ID, Status: &blocked})
	in := AgentRelationInput{SourceID: a.ID, TargetID: b.ID, SourceRevision: a.Revision, TargetRevision: b.Revision, EventID: "revoke-test", RuleText: agentRuleText + "\ninvalidate\n - Target.NoLongerMatches()"}
	ar, e := s.CreateAgentRelation(p, in)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Revoke(p.ID); e != nil {
		t.Fatal(e)
	}
	relationUpdate(t, s, owner, Update{ID: b.ID, Status: &inbox})
	if v := invalidationView(t, s, a.ID, ar.ID); !v.Enabled || v.InvalidatedAt != 0 {
		t.Fatal("revoked creator invalidated", v)
	}
}

func TestRelationInvalidationTransactionRollback(t *testing.T) {
	s, _ := newStore(t)
	a := relationPut(t, s, "source", "inbox")
	b := relationPut(t, s, "target", "blocked")
	r := relationAdd(t, s, Relation{SourceID: a.ID, TargetID: b.ID, Condition: Condition{Status: "done"}, TargetCondition: Condition{Status: "blocked"}, Action: RelationAction{Status: "inbox"}, Invalidation: &RelationInvalidation{TargetLosesGuard: true}})
	if _, e := s.db.Exec(`CREATE TRIGGER reject_invalidation BEFORE UPDATE OF invalidated_at ON card_relations WHEN NEW.invalidated_at IS NOT NULL BEGIN SELECT RAISE(ABORT,'test transaction rollback'); END;`); e != nil {
		t.Fatal(e)
	}
	done := "done"
	if _, e := s.Update(owner, Update{ID: a.ID, Status: &done}); e == nil {
		t.Fatal("invalidation error swallowed")
	}
	if relationGet(t, s, a.ID).Status != "inbox" || relationGet(t, s, b.ID).Status != "blocked" {
		t.Fatal("partial card mutations escaped transaction")
	}
	if v := invalidationView(t, s, a.ID, r.ID); !v.Enabled || v.LastOutcome != "" || v.InvalidatedAt != 0 {
		t.Fatal(v)
	}
}
