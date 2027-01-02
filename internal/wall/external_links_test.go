package wall

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestExternalWebLinkOrigin(t *testing.T) {
	const origin = "https://Wall.Example:443"
	for _, tt := range []struct {
		url      string
		external bool
	}{
		{"/cards/123", false}, {"#comment", false}, {"relative", false},
		{"https://wall.example/cards/123", false}, {"//WALL.EXAMPLE:443/cards/123", false},
		{"https://wall.example:8443/", true}, {"http://wall.example/", true},
		{"https://wall.example.evil.test/", true}, {"https://wall.example@evil.test/", true},
		{"//external.test/example", true}, {"https://external.test:443/", true},
		{"mailto:test@example.test", false}, {"ftp://external.test", false},
		{"javascript:alert(1)", false}, {"data:text/html,body", false}, {"https://[bad", false},
	} {
		t.Run(tt.url, func(t *testing.T) {
			if got := isExternalWebLink(origin, tt.url); got != tt.external {
				t.Fatalf("external=%v, want %v", got, tt.external)
			}
			for _, existing := range []bool{false, true} {
				if got := externalLinkNewTab(origin, tt.url, externalLinksExisting, existing); got != existing {
					t.Fatal("existing behavior changed")
				}
				if got := externalLinkNewTab(origin, tt.url, externalLinksNewTab, existing); got != (tt.external || existing) {
					t.Fatal("unexpected new-tab policy")
				}
				if got := externalLinkNewTab(origin, tt.url, externalLinksSameTab, existing); got != (!tt.external && existing) {
					t.Fatal("unexpected same-tab policy")
				}
			}
		})
	}
}

func requireExternalLinkTarget(t *testing.T, body, href string, newTab bool) {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" && nodeAttr(n, "href") == href {
			count++
			if got := nodeAttr(n, "target") == "_blank"; got != newTab {
				t.Errorf("href %q target=%q, want new tab %t", href, nodeAttr(n, "target"), newTab)
			}
			if newTab && (!strings.Contains(nodeAttr(n, "rel"), "noopener") || !strings.Contains(nodeAttr(n, "rel"), "noreferrer")) {
				t.Errorf("href %q missing opener/referrer protection", href)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if count == 0 {
		t.Errorf("missing href %q", href)
	}
}

func TestExternalLinkMarkdown(t *testing.T) {
	const origin = "https://wall.example"
	post := Post{Body: "[external](https://external.test/a) <https://other.test/b> [protocol relative](//external.test/c) [internal](/settings) [absolute internal](https://wall.example/cards/abc) [fragment](#post-1) [mail](mailto:test@example.test) [file](attachment:proof.txt) [unsafe](javascript:alert%281%29) <a href=\"https://evil.test\">raw</a>", Attachments: []AttachmentRef{{ID: "abc", Name: "proof.txt", MIME: "text/plain"}}}
	for _, mode := range []string{externalLinksExisting, externalLinksNewTab, externalLinksSameTab} {
		body := string(renderPostMarkdown(post, origin, mode).HTML)
		for _, href := range []string{"https://external.test/a", "https://other.test/b", "//external.test/c"} {
			requireExternalLinkTarget(t, body, href, mode == externalLinksNewTab)
		}
		for _, href := range []string{"/settings", "https://wall.example/cards/abc", "#post-1", "mailto:test@example.test", "/attachments/abc?download=1"} {
			requireExternalLinkTarget(t, body, href, false)
		}
		if strings.Contains(body, "href=\"javascript:") || strings.Contains(body, "href=\"https://evil.test") {
			t.Fatal("unsafe Markdown link escaped existing sanitization")
		}
	}
}

func TestExternalLinkSettingAndRenderedSurfaces(t *testing.T) {
	s, _ := newStore(t)
	second, _ := newStore(t)
	const origin = "https://wall.example"
	const password = "synthetic-owner-password"
	if err := s.BootstrapAccount("owner-user", password); err != nil {
		t.Fatal(err)
	}
	if err := second.BootstrapAccount("other-user", password); err != nil {
		t.Fatal(err)
	}
	token, session, err := s.LoginAccount("owner-user", password)
	if err != nil {
		t.Fatal(err)
	}
	otherToken, _, err := second.LoginAccount("other-user", password)
	if err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(s, Config{BaseURL: origin, CookieSecure: true, Version: "v1.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	otherApp, err := NewApp(second, Config{BaseURL: origin, CookieSecure: true, TenantID: "0123456789abcdef0123456789abcdef", Version: "v1.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	boundary, err := newTenantBoundary(app, map[string]*App{"0123456789abcdef0123456789abcdef": otherApp})
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, token string, form url.Values, fragment bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, strings.NewReader(form.Encode()))
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if fragment {
			r.Header.Set("X-Wall-Fragment", "1")
		}
		w := httptest.NewRecorder()
		if chosen, e := boundary.selectSession(r); e == nil {
			boundary.handlers[chosen].ServeHTTP(w, r)
		} else {
			app.Handler().ServeHTTP(w, r)
		}
		return w
	}
	if mode, err := s.externalLinkMode(owner); err != nil || mode != externalLinksExisting {
		t.Fatal(mode, err)
	}
	principal, _ := agent(t, s, "synthetic-agent", "scope:test")
	if err := s.setExternalLinkMode(principal, externalLinksNewTab); !errors.Is(err, ErrScope) {
		t.Fatal("agent can set preference", err)
	}
	if _, err := s.externalLinkMode(principal); !errors.Is(err, ErrScope) {
		t.Fatal("agent can access preference", err)
	}
	path := settingsExternalLinksPath
	if w := request("GET", path, "", nil, false); w.Code != 303 {
		t.Fatal("unauth settings", w.Code)
	}
	for _, form := range []url.Values{
		{"external_links": {"new-tab"}, "csrf": {"invalid"}},
		{"external_links": {"unknown"}, "csrf": {session.CSRF}},
		{"external_links": {"new-tab", "same-tab"}, "csrf": {session.CSRF}},
	} {
		if w := request("POST", path, token, form, false); w.Code < 400 {
			t.Fatal("invalid preference accepted", w.Code)
		}
	}
	if w := request("GET", path, token, nil, false); w.Code != 200 || !strings.Contains(w.Body.String(), `value="existing" selected`) {
		t.Fatal(w.Code, w.Body.String())
	}

	c, err := s.Put(owner, Put{Title: "External link fixture", Link: "https://external.test/legacy", Tags: []string{"scope:test"}, Labels: []string{"project:external-links"}})
	if err != nil {
		t.Fatal(err)
	}
	featured := true
	_, err = s.PutLink(owner, SetCardLink{CardID: c.ID, Relationship: "reference", URL: "https://external.test/typed", Featured: &featured})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Append(owner, c.ID, "[external](https://external.test/comment) [internal](/settings)", false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AppendEventWithMetadata(principal, c.ID, "Summary fixture", false, nil, "link-summary", PostMetadata{Kind: CommentSummary, SourceRefs: []string{"https://external.test/summary"}}); err != nil {
		t.Fatal(err)
	}
	res := resourceAdd(t, s, c, "issue", "42")
	res = resourceGet(t, s, owner, res.ID).Resource
	resourceObserve(t, s, owner, ObserveResourceInput{ResourceID: res.ID, ExpectedRevision: res.Revision, EventID: "link-observation", State: "open", EvidenceURL: res.URL})
	if _, err = s.updateCollectionNote(owner, CollectionNoteInput{Label: "project:external-links", Body: "[collection](https://external.test/collection)"}, "", "https://external.test/collection-source", "source"); err != nil {
		t.Fatal(err)
	}
	note := "[note](https://external.test/note)"
	zero := int64(0)
	if _, err = s.UpdateCardReference(owner, CardReferenceInput{ID: c.ID, ExpectedRevision: &zero, EventID: "test-note", Body: &note}); err != nil {
		t.Fatal(err)
	}
	cardPath := "/cards/" + c.ID
	for _, mode := range []string{externalLinksExisting, externalLinksNewTab, externalLinksSameTab} {
		if w := request("POST", path, token, url.Values{"external_links": {mode}, "csrf": {session.CSRF}}, false); w.Code != 303 {
			t.Fatal(w.Code, w.Body.String())
		}
		if w := request("GET", path, token, nil, false); w.Code != 200 || !strings.Contains(w.Body.String(), `value="`+mode+`" selected`) {
			t.Fatal(w.Code, w.Body.String())
		}
		// Full page and WSS/SPA fragment use the same persisted selection.
		for _, fragment := range []bool{false, true} {
			w := request("GET", cardPath, token, nil, fragment)
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			requireExternalLinkTarget(t, w.Body.String(), "https://external.test/comment", mode == externalLinksNewTab)
			requireExternalLinkTarget(t, w.Body.String(), "/settings", false)
			requireExternalLinkTarget(t, w.Body.String(), "https://external.test/legacy", mode != externalLinksSameTab)
			requireExternalLinkTarget(t, w.Body.String(), "https://external.test/typed", mode != externalLinksSameTab)
			requireExternalLinkTarget(t, w.Body.String(), "https://external.test/summary", mode != externalLinksSameTab)
			if !fragment {
				requireExternalLinkTarget(t, w.Body.String(), "https://github.com/arran4/wall", mode == externalLinksNewTab)
				requireExternalLinkTarget(t, w.Body.String(), "https://github.com/arran4/wall/releases/tag/v1.2.3", mode == externalLinksNewTab)
			}
		}
		w := request("GET", cardPath+"?tab=links", token, nil, false)
		requireExternalLinkTarget(t, w.Body.String(), "https://external.test/typed", mode != externalLinksSameTab)
		w = request("GET", cardPath+"?tab=reference", token, nil, false)
		requireExternalLinkTarget(t, w.Body.String(), "https://external.test/note", mode == externalLinksNewTab)
		w = request("GET", cardPath+"?tab=external", token, nil, false)
		requireExternalLinkTarget(t, w.Body.String(), res.URL, mode != externalLinksSameTab)
		w = request("GET", cardPath+"?tab=relationships", token, nil, false)
		requireExternalLinkTarget(t, w.Body.String(), res.URL, mode != externalLinksSameTab)
		w = request("GET", collectionURL("project:external-links"), token, nil, false)
		requireExternalLinkTarget(t, w.Body.String(), "https://external.test/collection", mode == externalLinksNewTab)
		requireExternalLinkTarget(t, w.Body.String(), "https://external.test/collection-source", mode == externalLinksNewTab)
		requireExternalLinkTarget(t, w.Body.String(), "https://external.test/legacy", mode != externalLinksSameTab)
		w = request("GET", "/help", token, nil, false)
		requireExternalLinkTarget(t, w.Body.String(), "https://arran4.github.io/wall/getting-started.html", mode == externalLinksNewTab)
		w = request("GET", "/help", "", nil, false)
		requireExternalLinkTarget(t, w.Body.String(), "https://arran4.github.io/wall/getting-started.html", false)
		w = request("GET", path, otherToken, nil, false)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `value="existing" selected`) {
			t.Fatal("second account leaked preference", w.Code, w.Body.String())
		}
	}
	// Separate sign-in session in the same account sees the saved choice.
	token2, _, err := s.LoginAccount("owner-user", password)
	if err != nil {
		t.Fatal(err)
	}
	if w := request("GET", path, token2, nil, false); w.Code != 200 || !strings.Contains(w.Body.String(), `value="same-tab" selected`) {
		t.Fatal("mode lost across sessions", w.Code)
	}
}
