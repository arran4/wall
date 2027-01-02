package wall

import (
	"bytes"
	"golang.org/x/net/html"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	webhookSections := strings.Split(docs.RuleReference, "```wall-webhook-rule\n")
	if len(webhookSections) < 2 {
		t.Fatal("missing callback example")
	}
	for _, section := range webhookSections[1:] {
		rule, _, ok := strings.Cut(section, "\n```")
		if !ok {
			t.Fatal("unclosed webhook example")
		}
		if _, err := parseWebhookRule(rule); err != nil {
			t.Fatal(err)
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
		{"/help/rules", "Status(blocked) OR Status(scheduled)", "/help/resources"},
		{"/help/workflows", "Workflows and best practices", "/help/rules"},
		{"/help/agents", "Working with AI assistants", "/help/mcp#oauth-connection-chatgpt-and-compatible-scoped-clients"},
		{"/help/demonstration", "Explore and demonstrate Wall safely", "/help/images/demo-rules.png"},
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

func TestBundledHelpNavigationImagesAndAnchors(t *testing.T) {
	s, _ := newStore(t)
	a, err := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true, BootstrapToken: "synthetic-help-bootstrap-token"})
	if err != nil {
		t.Fatal(err)
	}
	handler := a.Handler()
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	type helpPage struct {
		ids   map[string]bool
		links []string
	}
	pages := map[string]helpPage{}
	for _, doc := range helpDocuments {
		w := get(doc.Path)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d", doc.Path, w.Code)
		}
		root, err := html.Parse(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		page := helpPage{ids: map[string]bool{}}
		var visit func(*html.Node)
		visit = func(n *html.Node) {
			if id := nodeAttr(n, "id"); id != "" {
				page.ids[id] = true
			}
			if n.Type == html.ElementNode && n.Data == "a" {
				page.links = append(page.links, nodeAttr(n, "href"))
			}
			if n.Type == html.ElementNode && n.Data == "img" {
				src := nodeAttr(n, "src")
				if !strings.HasPrefix(src, "/help/images/") || nodeAttr(n, "alt") == "" {
					t.Fatalf("%s: non-bundled or undescribed documentation image %s", doc.Path, src)
				}
				img := get(src)
				if img.Code != http.StatusOK || img.Header().Get("Content-Type") != "image/png" || !bytes.HasPrefix(img.Body.Bytes(), []byte("\x89PNG\r\n\x1a\n")) {
					t.Fatalf("invalid bundled documentation image %s", src)
				}
			}
			for child := n.FirstChild; child != nil; child = child.NextSibling {
				visit(child)
			}
		}
		visit(root)
		pages[doc.Path] = page
	}
	for path, page := range pages {
		for _, link := range page.links {
			u, err := url.Parse(link)
			if err != nil {
				t.Fatalf("%s: malformed link %s", path, link)
			}
			if u.IsAbs() || u.Host != "" || u.Path == "/" {
				continue
			}
			target := u.Path
			if target == "" {
				target = path
			}
			other, ok := pages[target]
			if !ok || u.Fragment != "" && !other.ids[u.Fragment] {
				t.Fatalf("%s: unresolved installed help link %s", path, link)
			}
		}
	}
	for _, missing := range []string{"/help/unknown", "/help/images/wall.sqlite", "/help/images/secret.png"} {
		if w := get(missing); w.Code != http.StatusNotFound {
			t.Fatalf("unrecognized documentation path %s: %d", missing, w.Code)
		}
	}
	if w := get("/assets/user-help.css"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), ".help-body") {
		t.Fatal("help stylesheet unavailable")
	}
	if !strings.Contains(get("/help/rules").Body.String(), "data-post-copy") {
		t.Fatal("rule examples lost copy controls")
	}
}
