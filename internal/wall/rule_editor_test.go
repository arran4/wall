package wall

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestRuleEditorPresetsAndScopedCandidates(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "alpha", "project:alpha")
	source := relationPut(t, s, "Rule fixture source", "inbox", "project:alpha", "review")
	target := relationPut(t, s, "Rule fixture target", "blocked", "project:alpha")
	hidden := relationPut(t, s, "Rule fixture hidden", "blocked", "project:hidden")
	for _, q := range []string{"Rule fixture", "=Status(blocked)", target.ID, "https://wall.example.test/cards/" + target.ID} {
		got, e := s.ruleCardCandidates(p, source.ID, q, "https://wall.example.test")
		if e != nil || len(got) != 1 || got[0].ID != target.ID || got[0].Status != "blocked" {
			t.Fatalf("%s: %+v %v", q, got, e)
		}
	}
	got, e := s.ruleCardCandidates(p, source.ID, hidden.ID, "https://wall.example.test")
	if e != nil || len(got) != 0 {
		t.Fatal(got, e)
	}
	if _, e = s.ruleCardCandidates(p, hidden.ID, "", "https://wall.example.test"); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	for _, preset := range (pageData{}).RulePresets() {
		var lifetime RelationInvalidation
		c, g, a, e := parseRuleDSL(preset.Text, &lifetime)
		if e != nil || lifetime.AppliedLimit != 1 || formatRuleDSL(c, g, a, &lifetime) != preset.Text || rulePrototype(c, g, a) != preset.Title {
			t.Fatal(preset, e)
		}
		c.Queries = append(c.Queries, `NOT Label("hold")`)
		if rulePrototype(c, g, a) != "Custom rule" {
			t.Fatal("extra condition misclassified")
		}
	}
	c, g, a, e := parseRuleDSL("if\n - Source: (Status(done) OR Status(failed)) AND Label(\"review\")\n - Target: Status(blocked) AND NOT Label(\"hold\")\nthen\n - Target.SetStatus(inbox)")
	if e != nil || rulePrototype(c, g, a) != "Custom rule" || !c.matches(Card{Status: "failed", Labels: []string{"review"}}) || g.matches(Card{Status: "blocked", Labels: []string{"hold"}}) {
		t.Fatal(c, g, a, e)
	}
}

func TestRuleEditorPreviewAndSaveReceipt(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	cookie, session, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	p, _ := agent(t, s, "alpha", "project:alpha")
	source := relationPut(t, s, "Source", "done", "project:alpha")
	target := relationPut(t, s, "Target", "blocked", "project:alpha")
	old, e := s.CreateAgentRelation(p, AgentRelationInput{SourceID: source.ID, TargetID: target.ID, SourceRevision: source.Revision, TargetRevision: target.Revision, EventID: "rule-fixture", RuleText: agentRuleText})
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://wall.example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	route := "/cards/" + source.ID + "/relations"
	request := func(method, path string, form url.Values, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://wall.example.test")
		r.Header.Set("X-Wall-Rule", "1")
		if auth {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	bad := "if\n - Source: Status(done)\n - Target: OR(Status(blocked) Status(Scheduled))\nthen\n - Target.SetStatus(inbox)"
	form := url.Values{"csrf": {session.CSRF}, "rule_text": {bad}}
	w := request("POST", route+"/preview", form, true)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "line 3") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = request("GET", route+"/candidates", nil, false); w.Code != 303 {
		t.Fatal("unauthenticated picker", w.Code)
	}
	if w = request("GET", route+"/candidates?q=Target", nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), target.ID) || strings.Contains(w.Body.String(), source.ID) {
		t.Fatal(w.Code, w.Body.String())
	}
	good := (pageData{}).RulePresets()[1].Text
	form.Set("rule_text", good)
	w = request("POST", route+"/preview", form, true)
	var preview struct{ Prototype, Rule string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &preview) != nil || preview.Rule != good || preview.Prototype != "Unblock on closure → owner inbox" {
		t.Fatal(w.Code, w.Body.String())
	}
	path := route + "/" + strconv.FormatInt(old.ID, 10) + "/replace"
	w = request("POST", path, form, true)
	if w.Code != 204 || w.Header().Get("X-Wall-Rule-ID") == "" || w.Header().Get("X-Wall-Rule-ID") == strconv.FormatInt(old.ID, 10) {
		t.Fatal(w.Code, w.Header(), w.Body.String())
	}
	rules, e := s.ListRelations(owner, source.ID)
	if e != nil || len(rules.Relations) != 2 || rules.Relations[0].Enabled || !rules.Relations[1].Enabled || rules.Relations[1].CreatorID != "" || relationGet(t, s, target.ID).Status != "blocked" {
		t.Fatal(rules, e)
	}
}
