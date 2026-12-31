package wall

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/arran4/wall/docs"
)

func TestUserRuleReferenceExamplesParse(t *testing.T) {
	const fence = "```wall-rule\n"
	sections := strings.Split(docs.RuleReference, fence)
	if len(sections) < 4 {
		t.Fatal("missing copyable rule examples")
	}
	for _, example := range sections[1:] {
		rule, _, ok := strings.Cut(example, "\n```")
		if !ok {
			t.Fatal("unclosed rule example")
		}
		var invalidation RelationInvalidation
		if _, _, _, err := parseRuleDSL(rule, &invalidation); err != nil {
			t.Fatalf("documented example invalid: %v\n%s", err, rule)
		}
	}
	for _, tc := range []struct {
		query string
		card  Card
		want  bool
	}{
		{"Status(blocked) OR Status(scheduled)", Card{Status: "scheduled"}, true},
		{"status(blocked) or NOT Label(archived)", Card{Status: "inbox"}, true},
		{"ready OR verified AND NOT archived", Card{Labels: []string{"ready", "archived"}}, true},
		{"(ready OR verified) AND NOT archived", Card{Labels: []string{"ready", "archived"}}, false},
		{"Label(\"AND\")", Card{Labels: []string{"AND"}}, true},
		{"Label(Review)", Card{Labels: []string{"review"}}, false},
	} {
		match, err := compileConditionQuery(tc.query)
		if err != nil || match(tc.card) != tc.want {
			t.Fatalf("%s: expected %t; error %v", tc.query, tc.want, err)
		}
	}
	for _, query := range []string{"Status(Blocked)", "=Status(blocked)", "OR(Status(blocked) Status(scheduled))", "Status(blocked) Label(ready)", "Tag(private)", "Link.Host(github.com)"} {
		if _, err := compileConditionQuery(query); err == nil {
			t.Fatalf("documented unsupported query accepted: %s", query)
		}
	}
}

func TestUserHelpPublicReadOnlyRoutes(t *testing.T) {
	s, _ := newStore(t)
	a, err := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true, BootstrapToken: "synthetic-help-bootstrap-token"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path, title, link string
	}{
		{"/help", "Getting started with Wall", "/help/rules"},
		{"/help/rules", "Status(blocked) OR Status(scheduled)", helpSite + "resources.html"},
	} {
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), tc.title) || !strings.Contains(w.Body.String(), tc.link) ||
			!strings.Contains(w.Header().Get("Content-Type"), "text/html") || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") ||
			strings.Contains(w.Body.String(), "synthetic-help-bootstrap-token") {
			t.Fatalf("unexpected help response %s: %d %s", tc.path, w.Code, w.Header())
		}
		w = httptest.NewRecorder()
		a.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, tc.path, nil))
		if w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("help accepted POST %s: %d", tc.path, w.Code)
		}
	}
	if err = s.Bootstrap("synthetic-help-password"); err != nil {
		t.Fatal(err)
	}
	token, _, err := s.Login("synthetic-help-password")
	if err != nil {
		t.Fatal(err)
	}
	card := relationPut(t, s, "Documentation link", "inbox")
	req := httptest.NewRequest(http.MethodGet, "/cards/"+card.ID+"?tab=rules", nil)
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `href="/help/rules"`) {
		t.Fatalf("Rules editor missing reference link: %d", w.Code)
	}

}
