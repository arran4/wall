package wall

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
)

// Recognize exact, simple prototypes only. Never infer a classification from
// an arbitrary expression or omit a restriction in a displayed summary.
func simpleRuleStatus(c Condition) string {
	expressions := c.expressions()
	if len(expressions) != 1 {
		return ""
	}
	t, err := tokenizeQuery(expressions[0], 8192, 256)
	if err != nil || len(t) != 4 || t[0].quoted || !strings.EqualFold(t[0].text, "status") || t[1].quoted || t[1].text != "(" || t[3].quoted || t[3].text != ")" || !statusValid(t[2].text) {
		return ""
	}
	return canonicalStatus(t[2].text)
}
func rulePrototype(c, t Condition, a RelationAction) string {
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
		if a.NextActor == "owner" {
			return "Promote on failure → owner inbox"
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

type rulePreset struct{ Title, Text string }

func (p pageData) RulePresets() []rulePreset {
	var out []rulePreset
	for _, v := range []struct{ source, actor string }{{"done", "assigned_agent"}, {"done", "owner"}, {"failed", "owner"}} {
		c := Condition{Status: v.source}
		t := Condition{Status: "blocked"}
		a := RelationAction{Status: "inbox", NextActor: v.actor}
		out = append(out, rulePreset{rulePrototype(c, t, a), formatRuleDSL(c, t, a)})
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
	c, t, act, e := parseRuleDSL(r.FormValue("rule_text"))
	if e != nil {
		a.browserError(w, r, http.StatusBadRequest, e.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Prototype string `json:"prototype"`
		Rule      string `json:"rule"`
	}{rulePrototype(c, t, act), formatRuleDSL(c, t, act)})
}
