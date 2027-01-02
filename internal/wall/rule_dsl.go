package wall

import (
	"fmt"
	"strconv"
	"strings"
)

const maxRuleLength = 24000

type conditionPredicate func(Card) bool

// Use the same Boolean grammar as SQL-backed card search, folded into an
// in-memory predicate over immutable before/after card snapshots.
func compileConditionQuery(input string) (conditionPredicate, error) {
	tokens, e := tokenizeQuery(input, 8192, 256)
	if e != nil || len(tokens) == 0 {
		return nil, ErrInvalid
	}
	p := queryParser[conditionPredicate]{tokens: tokens, atom: conditionAtom, combine: func(op string, a, b conditionPredicate) conditionPredicate {
		if op == "AND" {
			return func(c Card) bool { return a(c) && b(c) }
		}
		return func(c Card) bool { return a(c) || b(c) }
	}, negate: func(a conditionPredicate) conditionPredicate { return func(c Card) bool { return !a(c) } }}
	pred, e := p.or(0)
	if e != nil || p.i != len(tokens) {
		return nil, ErrInvalid
	}
	return pred, nil
}
func conditionAtom(p *queryParser[conditionPredicate], t queryToken) (conditionPredicate, error) {
	field, value := "label", t.text
	if !t.quoted && p.take("(") {
		field = strings.ToLower(t.text)
		if p.i >= len(p.tokens) {
			return nil, ErrInvalid
		}
		value = p.tokens[p.i].text
		p.i++
		if !p.take(")") {
			return nil, ErrInvalid
		}
	}
	switch field {
	case "status":
		value = canonicalStatus(value)
		if !statusValid(value) {
			return nil, ErrInvalid
		}
		return func(c Card) bool { return c.Status == value }, nil
	case "label":
		if !tagRE.MatchString(value) || strings.HasPrefix(value, "defer:") {
			return nil, ErrInvalid
		}
		return func(c Card) bool { return contains(c.Labels, value) }, nil
	default:
		return nil, ErrInvalid
	}
}

// One condition line belongs to exactly one endpoint. Source and target
// expressions must remain separable so only source transitions trigger rules.
func parseRuleDSL(text string, policy ...*RelationInvalidation) (Condition, Condition, RelationAction, error) {
	text = stripDefaultRuleWhen(text)
	var invalidation RelationInvalidation
	var source, target Condition
	var action RelationAction
	fail := func(i int, message string) (Condition, Condition, RelationAction, error) {
		return Condition{}, Condition{}, RelationAction{}, fmt.Errorf("%w: line %d: %s", ErrInvalid, i, message)
	}
	if len(text) > maxRuleLength {
		return fail(1, "rule too long")
	}
	section := 0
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
		if strings.EqualFold(line, "invalidate") && section == 2 && len(policy) == 1 {
			section = 3
			continue
		}
		if !strings.HasPrefix(line, "- ") || section == 0 {
			return fail(i+1, "expected if, then, optional invalidate or a bullet beginning '- '")
		}
		bullet := strings.TrimSpace(line[2:])
		if section == 3 {
			if e := invalidation.parseBullet(bullet); e != nil {
				return fail(i+1, "invalid invalidation clause")
			}
			continue
		}
		if section == 1 {
			endpoint, query, ok := strings.Cut(bullet, ":")
			query = strings.TrimSpace(query)
			if !ok {
				return fail(i+1, "use Source: or Target: followed by a query")
			}
			if _, e := compileConditionQuery(query); e != nil {
				return fail(i+1, "invalid query: use exact workflow labels, Status(...), Label(...), AND, OR, NOT and parentheses")
			}
			switch strings.ToLower(strings.TrimSpace(endpoint)) {
			case "source":
				source.Queries = append(source.Queries, query)
			case "target":
				target.Queries = append(target.Queries, query)
			default:
				return fail(i+1, "condition endpoint must be Source or Target")
			}
			continue
		}
		if e := parseTargetAction(bullet, &action); e != nil {
			return fail(i+1, strings.TrimPrefix(e.Error(), ErrInvalid.Error()+": "))
		}
	}
	if section < 2 || source.empty() {
		return fail(len(lines), "if requires at least one Source condition and a then section")
	}
	if e := source.validate(); e != nil {
		return fail(len(lines), "invalid source conditions")
	}
	if e := target.validate(); e != nil {
		return fail(len(lines), "invalid target conditions")
	}
	if e := action.validate(); e != nil {
		return fail(len(lines), "invalid, empty or conflicting actions")
	}
	if section == 3 {
		if invalidation.empty() {
			return fail(len(lines), "invalidate needs a clause")
		}
		if e := invalidation.validate(source, target); e != nil {
			return fail(len(lines), e.Error())
		}
	}
	if len(policy) == 1 {
		*policy[0] = invalidation
	}
	return source, target, action, nil
}

// Keep the same narrow typed action vocabulary for linked-card and external rules.
func parseTargetAction(bullet string, action *RelationAction) error {
	tokens, e := tokenizeQuery(bullet, 8192, 256)
	if e != nil || len(tokens) != 4 || tokens[0].quoted || tokens[1].quoted || tokens[1].text != "(" || tokens[3].quoted || tokens[3].text != ")" {
		return fmt.Errorf("%w: %s", ErrInvalid, "expected Target.SetStatus(...), Target.SetNextActor(...), Target.StatusReason(...), Target.AddLabel(...), Target.RemoveLabel(...) or Target.EmitEvent(...)")
	}
	value := tokens[2].text
	switch strings.ToLower(tokens[0].text) {
	case "target.setstatus":
		if action.Status != "" || !statusValid(value) {
			return fmt.Errorf("%w: %s", ErrInvalid, "invalid or repeated status")
		}
		action.Status = canonicalStatus(value)
	case "target.statusreason":
		if action.StatusReason != "" || !tokens[2].quoted || len(value) > 2000 || strings.TrimSpace(value) == "" {
			return fmt.Errorf("%w: invalid status reason", ErrInvalid)
		}
		action.StatusReason = value
	case "target.setnextactor":
		if action.NextActor != "" || !nextActorValid(value) {
			return fmt.Errorf("%w: invalid next actor", ErrInvalid)
		}
		action.NextActor = value
	case "target.emitevent":
		if action.EmitEvent != "" || !tokens[2].quoted || value != eventCardActionable {
			return fmt.Errorf("%w: unsupported or repeated event", ErrInvalid)
		}
		action.EmitEvent = value
	case "target.addlabel", "target.removelabel":
		if !tagRE.MatchString(value) || strings.HasPrefix(value, "defer:") {
			return fmt.Errorf("%w: %s", ErrInvalid, "invalid workflow label")
		}
		if strings.EqualFold(tokens[0].text, "Target.AddLabel") {
			action.Add = append(action.Add, value)
		} else {
			action.Remove = append(action.Remove, value)
		}
	default:
		return fmt.Errorf("%w: %s", ErrInvalid, "unsupported action; only target status, next actor, workflow labels and registered contextual events are supported")
	}
	return nil
}

func (c Condition) expressions() []string {
	if len(c.Queries) > 0 {
		return c.Queries
	}
	var out []string
	if c.Status != "" {
		out = append(out, "Status("+strconv.Quote(c.Status)+")")
	}
	label := func(t string) string { return "Label(" + strconv.Quote(t) + ")" }
	for _, t := range c.All {
		out = append(out, label(t))
	}
	for _, t := range c.None {
		out = append(out, "NOT "+label(t))
	}
	if len(c.Any) > 0 {
		var alternatives []string
		for _, t := range c.Any {
			alternatives = append(alternatives, label(t))
		}
		out = append(out, "("+strings.Join(alternatives, " OR ")+")")
	}
	return out
}
func formatRuleDSL(source, target Condition, action RelationAction, policy ...*RelationInvalidation) string {
	out := []string{"if"}
	for _, q := range source.expressions() {
		out = append(out, " - Source: "+q)
	}
	for _, q := range target.expressions() {
		out = append(out, " - Target: "+q)
	}
	out = append(out, "then")
	out = append(out, formatTargetActions(action)...)
	if len(policy) == 1 && !policy[0].empty() {
		out = append(out, "invalidate")
		for _, b := range policy[0].bullets() {
			out = append(out, " - "+b)
		}
	}
	return strings.Join(out, "\n")
}

func formatTargetActions(action RelationAction) []string {
	var out []string
	if action.Status != "" {
		out = append(out, " - Target.SetStatus("+strconv.Quote(canonicalStatus(action.Status))+")")
	}
	if action.StatusReason != "" {
		out = append(out, " - Target.StatusReason("+strconv.Quote(action.StatusReason)+")")
	}
	if action.NextActor != "" {
		out = append(out, " - Target.SetNextActor("+strconv.Quote(action.NextActor)+")")
	}
	for _, t := range action.Add {
		out = append(out, " - Target.AddLabel("+strconv.Quote(t)+")")
	}
	for _, t := range action.Remove {
		out = append(out, " - Target.RemoveLabel("+strconv.Quote(t)+")")
	}
	if action.EmitEvent != "" {
		out = append(out, " - Target.EmitEvent("+strconv.Quote(action.EmitEvent)+")")
	}
	return out
}
