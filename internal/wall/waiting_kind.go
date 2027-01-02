package wall

import (
	"fmt"
	"strings"
)

// This is explicit manual classification, not a second status or rule. Unknown
// is the read projection of NULL, also accepted explicitly to clear a kind.
const WaitingUnknown = "unknown"
const (
	WaitingExternalReply    = "external_reply"
	WaitingAccessCapability = "access_or_capability"
	WaitingAgentUnavailable = "agent_unavailable"
	WaitingManualOther      = "manual_other"
)

func validWaitingKind(kind string) bool {
	switch kind {
	case WaitingExternalReply, WaitingAccessCapability, WaitingAgentUnavailable, WaitingManualOther, WaitingUnknown:
		return true
	}
	return false
}
func validateWaitingKind(status string, reason string, kind *string) error {
	if kind == nil {
		return nil
	}
	if canonicalStatus(status) != "blocked" || strings.TrimSpace(reason) == "" || !validWaitingKind(*kind) {
		return fmt.Errorf("%w: waiting_kind requires status=blocked, a nonempty status_reason and external_reply, access_or_capability, agent_unavailable, manual_other or unknown", ErrInvalid)
	}
	return nil
}
func effectiveWaitingKind(before Card, afterStatus string, explicit *string) string {
	if afterStatus != "blocked" {
		return ""
	}
	if explicit != nil {
		return *explicit
	}
	if before.Status == "blocked" && validWaitingKind(before.WaitingKind) {
		return before.WaitingKind
	}
	return WaitingUnknown
}
func storedWaitingKind(kind string) string {
	if kind == WaitingUnknown {
		return ""
	}
	return kind
}
func (c Card) WaitingKindLabel() string {
	switch c.WaitingKind {
	case WaitingExternalReply:
		return "External reply"
	case WaitingAccessCapability:
		return "Access or capability"
	case WaitingAgentUnavailable:
		return "Agent unavailable (reported)"
	case WaitingManualOther:
		return "Other manual wait"
	case WaitingUnknown:
		return "Unclassified"
	}
	return ""
}
