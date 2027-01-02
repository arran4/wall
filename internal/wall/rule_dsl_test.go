package wall

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestRuleDSLCanonicalAndLegacyParity(t *testing.T) {
	source := Condition{Status: "done", All: []string{"AND", "required"}, None: []string{"failed"}, Any: []string{"approved", "verified"}}
	target := Condition{Status: "blocked"}
	action := RelationAction{Status: "inbox", Add: []string{"ready"}, Remove: []string{"hold"}}
	text := formatRuleDSL(source, target, action)
	c, g, a, e := parseRuleDSL(text)
	if e != nil {
		t.Fatal(text, e)
	}
	if formatRuleDSL(c, g, a) != text {
		t.Fatal("formatter not idempotent")
	}
	for _, status := range []string{"done", "inbox"} {
		labels := []string{"AND", "required", "failed", "approved", "verified"}
		for bits := 0; bits < 1<<len(labels); bits++ {
			card := Card{Status: status}
			for i, l := range labels {
				if bits&(1<<i) != 0 {
					card.Labels = append(card.Labels, l)
				}
			}
			if c.matches(card) != source.matches(card) {
				t.Fatalf("legacy mismatch: %+v", card)
			}
		}
	}
	if !g.matches(Card{Status: "blocked"}) || g.matches(Card{Status: "done"}) {
		t.Fatal("target changed")
	}
	max := Condition{Any: []string{}}
	for i := 0; i < 40; i++ {
		max.Any = append(max.Any, fmt.Sprintf("long-label-%02d", i))
	}
	p, _, _, e := parseRuleDSL(formatRuleDSL(max, Condition{}, action))
	if e != nil || !p.matches(Card{Labels: []string{"long-label-39"}}) {
		t.Fatal("maximum legacy any group not representable", e)
	}
}

func TestRuleDSLRejectsUnsupportedSyntax(t *testing.T) {
	for _, v := range []string{
		"if\n - Target: Status(blocked)\nthen\n - Target.SetStatus(inbox)",
		"if\n - Source: Link.Host(github.com)\nthen\n - Target.SetStatus(inbox)",
		"if\n - Source: Status(unknown)\nthen\n - Target.SetStatus(inbox)",
		"if\n - Source: Status(done) AND\nthen\n - Target.SetStatus(inbox)",
		"if\n - Source: Status(done)\nthen\n - Target.AddTag(private)",
		"if\n - Source: Status(done)\nthen\n - Source.SetStatus(inbox)",
		"if\n - Source: Status(done)\nthen\n - Target.AddLabel(a)\n - Target.RemoveLabel(a)",
		"if\n - Source: Status(done)\nthen\n - Target.SetStatus(inbox)\n - Target.SetStatus(done)",
		"if\n - Source: Status(done)\nthen\n - Execute(command)",
		"if\n - Source: Status(done)\nthen\n - Target.AddLabel(defer:2027-01-01)",
	} {
		if _, _, _, e := parseRuleDSL(v); !errors.Is(e, ErrInvalid) || !strings.Contains(e.Error(), "line ") {
			t.Fatalf("accepted or unclear error: %q %v", v, e)
		}
	}
}
func TestRuleDSLTransitionAndReplacement(t *testing.T) {
	s, _ := newStore(t)
	source := relationPut(t, s, "prerequisite", "blocked")
	target := relationPut(t, s, "dependent", "blocked")
	text := "if\n - Source: Status(done) AND NOT outcome:failed\n - Target: Status(blocked)\nthen\n - Target.SetStatus(inbox)"
	c, g, a, e := parseRuleDSL(text)
	if e != nil {
		t.Fatal(e)
	}
	old := relationAdd(t, s, Relation{SourceID: source.ID, TargetID: target.ID, Condition: c, TargetCondition: g, Action: a})
	done, blocked := "done", "blocked"
	labels := []string{"outcome:failed"}
	relationUpdate(t, s, owner, Update{ID: source.ID, Status: &done, Labels: &labels})
	if got := relationGet(t, s, target.ID); got.Status != "blocked" {
		t.Fatal(got)
	}
	if _, e = s.ReplaceRelation(owner, old.ID, source.ID, "invalid"); e == nil {
		t.Fatal("invalid replacement")
	}
	views, e := s.ListRelations(owner, source.ID)
	if e != nil || len(views.Relations) != 1 || !views.Relations[0].Enabled {
		t.Fatal(views, e)
	}
	relationUpdate(t, s, owner, Update{ID: source.ID, Status: &blocked, StatusReason: "Fixture waiting reason"})
	labels = []string{}
	relationUpdate(t, s, owner, Update{ID: source.ID, Status: &done, Labels: &labels})
	if got := relationGet(t, s, target.ID); got.Status != "inbox" {
		t.Fatal(got)
	}
	replacement, e := s.ReplaceRelation(owner, old.ID, source.ID, strings.Replace(text, "Target.SetStatus(inbox)", "Target.AddLabel(ready)", 1))
	if e != nil || replacement.ID == old.ID {
		t.Fatal(replacement, e)
	}
	views, e = s.ListRelations(owner, source.ID)
	if e != nil || len(views.Relations) != 2 || views.Relations[0].Enabled || !views.Relations[1].Enabled {
		t.Fatal(views, e)
	}
	// Replacement while source was already eligible does not replay.
	if got := relationGet(t, s, target.ID); contains(got.Labels, "ready") {
		t.Fatal("replacement replayed")
	}
}
