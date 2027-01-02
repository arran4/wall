package wall

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
)

// Recognize exact, simple prototypes only. Never infer a classification from
// an arbitrary expression or omit a restriction in a displayed summary.
func ruleStatusTokens(t []queryToken) string {
	if len(t) != 4 || t[0].quoted || !strings.EqualFold(t[0].text, "status") || t[1].quoted || t[1].text != "(" || t[3].quoted || t[3].text != ")" || !statusValid(t[2].text) {
		return ""
	}
	return canonicalStatus(t[2].text)
}

func simpleRuleStatus(c Condition) string {
	expressions := c.expressions()
	if len(expressions) != 1 {
		return ""
	}
	t, err := tokenizeQuery(expressions[0], 8192, 256)
	if err != nil {
		return ""
	}
	return ruleStatusTokens(t)
}

// This classification is intentionally exact: a plain closure-or-failure
// disjunction, and no extra condition, may be represented as a review template.
func simpleRuleReviewEither(c Condition) bool {
	expressions := c.expressions()
	if len(expressions) != 1 {
		return false
	}
	t, err := tokenizeQuery(expressions[0], 8192, 256)
	if err != nil {
		return false
	}
	if len(t) == 11 && !t[0].quoted && t[0].text == "(" && !t[10].quoted && t[10].text == ")" {
		t = t[1:10]
	}
	if len(t) != 9 || t[4].quoted || !strings.EqualFold(t[4].text, "OR") {
		return false
	}
	left, right := ruleStatusTokens(t[:4]), ruleStatusTokens(t[5:])
	return left == "done" && right == "failed" || left == "failed" && right == "done"
}
func rulePrototype(c, t Condition, a RelationAction) string {
	if a.EmitEvent != "" {
		return "Custom rule"
	}
	// Re-evaluation of an already actionable target changes only its next
	// responsible actor; it does not reopen closed work or remove a block.
	if simpleRuleStatus(t) == "inbox" && simpleRuleStatus(c) == "failed" && a.Status == "" && a.StatusReason == "" && len(a.Add) == 0 && len(a.Remove) == 0 {
		switch a.NextActor {
		case "owner":
			return "Re-evaluate active card on failure → owner inbox"
		case "assigned_agent":
			return "Re-evaluate active card on failure → assigned agent"
		}
	}
	if simpleRuleStatus(t) != "blocked" || a.Status != "inbox" || a.StatusReason != "" || len(a.Add) != 0 || len(a.Remove) != 0 {
		return "Custom rule"
	}
	switch simpleRuleStatus(c) {
	case "done":
		switch a.NextActor {
		case "assigned_agent":
			return "Unblock on closure → assigned agent"
		case "owner":
			return "Unblock on closure → owner inbox"
		case "":
			return "Unblock on closure"
		}
	case "failed":
		switch a.NextActor {
		case "owner":
			return "Promote on failure → owner inbox"
		case "assigned_agent":
			return "Promote on failure → assigned agent"
		}
	}
	if simpleRuleReviewEither(c) {
		switch a.NextActor {
		case "owner":
			return "Review on closure or failure → owner inbox"
		case "assigned_agent":
			return "Review on closure or failure → assigned agent"
		}
	}
	return "Custom rule"
}
func (v RelationView) Prototype() string {
	if v.GroupID != "" {
		return "Prerequisite group (all required)"
	}
	return rulePrototype(v.Condition, v.TargetCondition, v.Action)
}

type rulePreset struct {
	Title, Text            string
	Trigger, Guard, Action string
	AgentRequired          bool
}

func (p pageData) RulePresets() []rulePreset {
	var out []rulePreset
	blocked := Condition{Status: "blocked"}
	for _, v := range []struct {
		source, actor, trigger, action string
	}{
		{"done", "assigned_agent", "Closes successfully", "Move target to Inbox and send to its assigned agent."},
		{"done", "owner", "Closes successfully", "Move target to Inbox and send to the owner."},
		{"failed", "owner", "Fails (not successful closure)", "Move target to owner Inbox for re-evaluation."},
		{"done", "", "Closes successfully", "Move target to Inbox; keep current next actor."},
		{"failed", "assigned_agent", "Fails (not successful closure)", "Move target to assigned agent queue for re-evaluation."},
	} {
		c := Condition{Status: v.source}
		a := RelationAction{Status: "inbox", NextActor: v.actor}
		out = append(out, rulePreset{Title: rulePrototype(c, blocked, a), Text: formatRuleDSL(c, blocked, a, &RelationInvalidation{AppliedLimit: 1}), Trigger: v.trigger, Guard: "Target is blocked.", Action: v.action, AgentRequired: v.actor == "assigned_agent"})
	}
	for _, actor := range []string{"owner", "assigned_agent"} {
		c := Condition{Queries: []string{"(Status(done) OR Status(failed))"}}
		a := RelationAction{Status: "inbox", NextActor: actor}
		action := "Move target to owner Inbox to review the outcome."
		if actor == "assigned_agent" {
			action = "Move target to assigned agent queue to review the outcome."
		}
		out = append(out, rulePreset{Title: rulePrototype(c, blocked, a), Text: formatRuleDSL(c, blocked, a, &RelationInvalidation{AppliedLimit: 1}), Trigger: "Closes successfully or fails (review the actual outcome).", Guard: "Target is blocked.", Action: action, AgentRequired: actor == "assigned_agent"})
	}
	for _, actor := range []string{"owner", "assigned_agent"} {
		c, t := Condition{Status: "failed"}, Condition{Status: "inbox"}
		a := RelationAction{NextActor: actor}
		action := "Keep the target in Inbox and return it to the owner for review."
		if actor == "assigned_agent" {
			action = "Keep the target in Inbox and send it to its assigned agent for review."
		}
		out = append(out, rulePreset{Title: rulePrototype(c, t, a), Text: formatRuleDSL(c, t, a, &RelationInvalidation{AppliedLimit: 1}), Trigger: "Fails (not successful closure).", Guard: "Target is already in the Inbox lifecycle.", Action: action, AgentRequired: actor == "assigned_agent"})
	}
	return out
}

type ruleCardCandidate struct {
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	Status string   `json:"status"`
	Labels []string `json:"labels"`
}

func (s *Store) ruleCardCandidates(p Principal, current, search, base string) ([]ruleCardCandidate, error) {
	// Verify the contextual card before exposing any candidates.
	if _, e := s.get(p, current); e != nil {
		return nil, e
	}
	candidates := []ruleCardCandidate{}
	id := relationCardID(search, base)
	if decoded, e := hex.DecodeString(id); e == nil && len(decoded) == 16 {
		if id == current {
			return candidates, nil
		}
		c, e := s.get(p, id)
		if e != nil {
			return candidates, nil
		}
		if e = s.enrich(p, &c); e != nil {
			return nil, e
		}
		return append(candidates, ruleCardCandidate{c.ID, c.Title, displayCardStatus(c.Status), c.Labels}), nil
	}
	page, e := s.List(p, Filter{Status: "all", Search: search, Limit: 21})
	if e != nil {
		return nil, e
	}
	for _, c := range page.Cards {
		if c.ID == current {
			continue
		}
		candidates = append(candidates, ruleCardCandidate{c.ID, c.Title, displayCardStatus(c.Status), c.Labels})
		if len(candidates) == 20 {
			break
		}
	}
	return candidates, nil
}
func (a *App) ruleCandidates(w http.ResponseWriter, r *http.Request, s Session) {
	v, e := a.store.ruleCardCandidates(owner, r.PathValue("id"), strings.TrimSpace(r.URL.Query().Get("q")), a.cfg.BaseURL)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}
func (a *App) previewRule(w http.ResponseWriter, r *http.Request, s Session) {
	if _, e := a.store.get(owner, r.PathValue("id")); e != nil {
		a.browserFail(w, r, e)
		return
	}
	var invalidation RelationInvalidation
	c, t, act, e := parseRuleDSL(r.FormValue("rule_text"), &invalidation)
	if e != nil {
		a.browserError(w, r, http.StatusBadRequest, e.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Prototype    string `json:"prototype"`
		Rule         string `json:"rule"`
		Invalidation string `json:"invalidation"`
	}{rulePrototype(c, t, act), formatRuleDSL(c, t, act, &invalidation), invalidation.Summary()})
}
