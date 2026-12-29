package wall

import (
	"errors"
	"strings"
	"testing"
)

func TestExternalResourceRuleRoundTrip(t *testing.T) {
	r := Resource{ID: "bound", Provider: "github", Kind: "pull"}
	old := ResourceMapping{State: "merged", Condition: Condition{Status: "blocked", All: []string{"ready"}, None: []string{"hold"}, Any: []string{"one", "two"}}, Action: RelationAction{Status: "done", Add: []string{"merged"}, Remove: []string{"pending"}}}
	text := formatResourceRule(r.ID, old)
	m, e := parseResourceRule(text, r)
	if e != nil || m.RuleText != text || m.State != old.State {
		t.Fatalf("%s: %+v %v", text, m, e)
	}
	for _, card := range []Card{
		{Status: "blocked", Labels: []string{"ready", "one"}},
		{Status: "blocked", Labels: []string{"ready", "hold", "one"}},
		{Status: "blocked", Labels: []string{"ready"}},
		{Status: "inbox", Labels: []string{"ready", "two"}},
	} {
		if m.Condition.matches(card) != old.Condition.matches(card) {
			t.Fatalf("condition changed: %+v", card)
		}
	}
	for _, bad := range []string{
		strings.Replace(text, `"bound"`, `"other"`, 1),
		strings.Replace(text, `"merged"`, `"completed"`, 1),
		strings.Replace(text, "VerifiedState:", "ReportedState:", 1),
		strings.Replace(text, "Target.SetStatus", "Target.SetTag", 1),
		strings.Replace(text, " - Resource:", " - Resource: \"bound\"\n - Resource:", 1),
		strings.Replace(text, " - Target: Status", " - Source: Status", 1),
	} {
		if _, e := parseResourceRule(bad, r); !errors.Is(e, ErrInvalid) || !strings.Contains(e.Error(), "line") {
			t.Fatalf("accepted or unclear error %q: %v", bad, e)
		}
	}
}
func TestExternalRuleCardRevisionAndOwnerConfirmation(t *testing.T) {
	s, _ := newStore(t)
	c := relationPut(t, s, "bound card", "blocked")
	r := resourceAdd(t, s, c, "pull", "321")
	text := formatResourceRule(r.ID, ResourceMapping{State: "merged", Action: RelationAction{Status: "done"}})
	m, e := parseResourceRule(text, r)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.setResourceMapping(owner, r.ID, r.Revision, c.Revision+1, m); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if e = s.setResourceMapping(owner, r.ID, r.Revision, c.Revision, m); e != nil {
		t.Fatal(e)
	}
	r = resourceGet(t, s, owner, r.ID).Resource
	obs := resourceObserve(t, s, owner, ObserveResourceInput{ResourceID: r.ID, ExpectedRevision: r.Revision, State: "merged", EvidenceURL: r.URL})
	if got := relationGet(t, s, c.ID); got.Status != "blocked" {
		t.Fatal(got)
	}
	confirmation, e := s.ConfirmResource(owner, r.ID, obs.ID, obs.Revision, c.Revision)
	if e != nil || confirmation.Outcome != "applied" {
		t.Fatal(confirmation, e)
	}
	if got := relationGet(t, s, c.ID); got.Status != "done" {
		t.Fatal(got)
	}
	if v := resourceGet(t, s, owner, r.ID); len(v.Mappings) != 1 || v.Mappings[0].RuleText != text {
		t.Fatal(v)
	}
}
