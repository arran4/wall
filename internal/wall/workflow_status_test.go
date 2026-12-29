package wall

import (
	"errors"
	"testing"
)

func TestWorkflowStatusAuthority(t *testing.T) {
	agent := Principal{ID: "agent"}
	manualOwner := workflowStatusAuthority{Actor: owner, Source: "manual", OwnerAuthorized: true, ExplicitReopen: true}
	manualAgent := workflowStatusAuthority{Actor: agent, Source: "manual", ExplicitReopen: true}
	ownerRule := workflowStatusAuthority{Actor: agent, Source: "rule", OwnerAuthorized: true}
	agentRule := workflowStatusAuthority{Actor: agent, Source: "rule"}
	comment := workflowStatusAuthority{Actor: agent, Source: "comment"}
	for _, tc := range []struct {
		before, after, reason string
		auth                  workflowStatusAuthority
		want                  error
	}{
		{"inbox", "planned", "", manualOwner, nil},
		{"inbox", "backlog", "", manualAgent, nil},
		{"inbox", "deferred", "", manualAgent, ErrScope},
		{"blocked", "deferred", "", manualOwner, nil},
		{"blocked", "failed", "", manualOwner, ErrInvalid},
		{"blocked", "failed", "No viable implementation", manualOwner, nil},
		{"blocked", "abandoned", "No further value", manualAgent, ErrScope},
		{"blocked", "abandoned", "No further value", ownerRule, nil},
		{"blocked", "failed", "No further value", agentRule, ErrScope},
		{"abandoned", "inbox", "", ownerRule, ErrConflict},
		{"failed", "blocked", "", manualAgent, ErrConflict},
		{"failed", "inbox", "", manualOwner, nil},
		{"done", "inbox", "", comment, nil},
		{"done", "inbox", "", ownerRule, ErrConflict},
	} {
		if e := validateWorkflowStatus(tc.before, tc.after, tc.reason, tc.auth); !errors.Is(e, tc.want) {
			t.Fatalf("%+v: %v", tc, e)
		}
	}
}
