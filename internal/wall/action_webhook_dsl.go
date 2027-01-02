package wall

import (
	"fmt"
	"strconv"
	"strings"
)

// The everyday linked-card editor continues to use the legacy implicit trigger.
// Advanced textual clients may explicitly name the exact same default.
func stripDefaultRuleWhen(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) >= 3 && strings.EqualFold(strings.TrimSpace(lines[0]), "when") && strings.EqualFold(strings.TrimSpace(lines[1]), "- Source.BecomesMatching()") {
		return strings.Join(lines[2:], "\n")
	}
	return text
}

func explicitLinkedRuleWhen(text string) string {
	return "when\n - Source.BecomesMatching()\n" + stripDefaultRuleWhen(text)
}

type webhookDefinition struct {
	Guard        Condition
	Action       RelationAction
	Invalidation RelationInvalidation
}

// Webhook() is an unbound trigger. Creation alone binds a fresh hook ID. A
// validation never allocates credentials and cannot retarget an existing rule.
func parseWebhookRule(text string) (webhookDefinition, error) {
	var d webhookDefinition
	fail := func(msg string) (webhookDefinition, error) {
		return webhookDefinition{}, fmt.Errorf("%w: %s", ErrInvalid, msg)
	}
	if len(text) > maxRuleLength {
		return fail("rule too long")
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) < 4 || len(lines) > 256 || !strings.EqualFold(strings.TrimSpace(lines[0]), "when") || !strings.EqualFold(strings.TrimSpace(lines[1]), "- Webhook()") {
		return fail("use when / - Webhook() for a new callback")
	}
	section := 0
	for _, raw := range lines[2:] {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		switch strings.ToLower(line) {
		case "if":
			if section != 0 {
				return fail("unexpected if")
			}
			section = 1
			continue
		case "then":
			if section > 1 {
				return fail("unexpected then")
			}
			section = 2
			continue
		case "invalidate":
			if section != 2 {
				return fail("unexpected invalidate")
			}
			section = 3
			continue
		}
		b, ok := strings.CutPrefix(line, "- ")
		if !ok || section == 0 {
			return fail("expected if, then, invalidate, or a bullet")
		}
		b = strings.TrimSpace(b)
		switch section {
		case 1:
			key, q, ok := strings.Cut(b, ":")
			if !ok || !strings.EqualFold(strings.TrimSpace(key), "target") {
				return fail("only Target guards are available")
			}
			d.Guard.Queries = append(d.Guard.Queries, strings.TrimSpace(q))
		case 2:
			if e := parseTargetAction(b, &d.Action); e != nil {
				return d, e
			}
		case 3:
			if e := d.Invalidation.parseBullet(b); e != nil {
				return fail("invalid lifetime clause")
			}
		}
	}
	if section < 2 || section == 3 && d.Invalidation.empty() {
		return fail("then and explicit lifetime clauses must not be empty")
	}
	if d.Invalidation.SourceLosesGuard || len(d.Invalidation.SourceWhen) != 0 {
		return fail("webhooks have no source card")
	}
	if e := d.Guard.validate(); e != nil {
		return d, e
	}
	if e := d.Action.validate(); e != nil {
		return d, e
	}
	if e := d.Invalidation.validate(Condition{}, d.Guard); e != nil {
		return d, e
	}
	return d, nil
}
func formatWebhookRule(id string, d webhookDefinition) string {
	trigger := "Webhook()"
	if id != "" {
		trigger = "Webhook(" + strconv.Quote(id) + ")"
	}
	return "when\n - " + trigger + "\n" + formatRuleDSL(Condition{}, d.Guard, d.Action, &d.Invalidation)
}
