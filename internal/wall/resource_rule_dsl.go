package wall

import (
	"fmt"
	"strconv"
	"strings"
)

// A resource is already bound to an exact provider identity and card. The
// rule repeats its immutable ID to prevent a copied rule targeting another
// record. VerifiedState is an event gate, not a query over untrusted reports.
func parseResourceRule(text string, resource Resource) (ResourceMapping, error) {
	var m ResourceMapping
	bound := false
	section := 0
	fail := func(i int, message string) (ResourceMapping, error) {
		return ResourceMapping{}, fmt.Errorf("%w: line %d: %s", ErrInvalid, i, message)
	}
	if len(text) > maxRuleLength {
		return fail(1, "rule too long")
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > 256 {
		return fail(1, "too many lines")
	}
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.EqualFold(line, "if") && section == 0 {
			section = 1
			continue
		}
		if strings.EqualFold(line, "then") && section == 1 {
			section = 2
			continue
		}
		if !strings.HasPrefix(line, "- ") || section == 0 {
			return fail(i+1, "expected if, then or a bullet beginning '- '")
		}
		bullet := strings.TrimSpace(line[2:])
		if section == 2 {
			if e := parseTargetAction(bullet, &m.Action); e != nil {
				return fail(i+1, strings.TrimPrefix(e.Error(), ErrInvalid.Error()+": "))
			}
			continue
		}
		key, value, ok := strings.Cut(bullet, ":")
		value = strings.TrimSpace(value)
		if !ok {
			return fail(i+1, "expected Resource:, VerifiedState: or Target:")
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "resource":
			id, e := strconv.Unquote(value)
			if e != nil || bound || id != resource.ID {
				return fail(i+1, "resource must be this exact bound resource ID, once")
			}
			bound = true
		case "verifiedstate":
			state, e := strconv.Unquote(value)
			if e != nil || m.State != "" || !contains(resourceStates(resource.Provider, resource.Kind), state) {
				return fail(i+1, "invalid or repeated verified state for this resource")
			}
			m.State = state
		case "target":
			if _, e := compileConditionQuery(value); e != nil {
				return fail(i+1, "invalid target query")
			}
			m.Condition.Queries = append(m.Condition.Queries, value)
		default:
			return fail(i+1, "unsupported external event condition")
		}
	}
	if section != 2 || !bound || m.State == "" {
		return fail(len(lines), "resource ID and verified state required, followed by then actions")
	}
	if e := m.Condition.validate(); e != nil {
		return fail(len(lines), "invalid target conditions")
	}
	if e := m.Action.validate(); e != nil {
		return fail(len(lines), "invalid, empty or conflicting actions")
	}
	m.RuleText = formatResourceRule(resource.ID, m)
	return m, nil
}

func formatResourceRule(id string, m ResourceMapping) string {
	lines := []string{"if", " - Resource: " + strconv.Quote(id), " - VerifiedState: " + strconv.Quote(m.State)}
	for _, q := range m.Condition.expressions() {
		lines = append(lines, " - Target: "+q)
	}
	lines = append(lines, "then")
	lines = append(lines, formatTargetActions(m.Action)...)
	return strings.Join(lines, "\n")
}
