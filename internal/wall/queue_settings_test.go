package wall

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestQueueSettingsAndTagCatalog(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	cookie, sess, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	handler := app.Handler()
	request := func(method, path string, form url.Values, logged bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Origin", "http://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if logged {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/agents", "/guidance", "/settings", "/settings/queue", "/tags"} {
		w := request("GET", path, nil, true)
		for _, want := range []string{`data-nav data-queue-return-link href="/">Queue</a>`, `href="/settings"`, `☰ Menu`} {
			if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
				t.Fatalf("%s: %d missing %q", path, w.Code, want)
			}
		}
	}
	if w := request("GET", "/settings", nil, false); w.Code != 303 {
		t.Fatalf("unauthed settings %d", w.Code)
	}
	defaults, e := s.queueShortcuts(owner)
	if e != nil || len(defaults) != len(queueViews) {
		t.Fatal(defaults, e)
	}
	form := url.Values{
		"csrf": {sess.CSRF}, "operation": {"save"}, "count": {"2"},
		"0-name": {"Review"}, "0-position": {"2"}, "0-view": {"all"}, "0-tags": {"project:alpha AND NOT archived"}, "0-labels": {"review"}, "0-search": {"synthetic"},
		"1-name": {"Inbox replacement"}, "1-position": {"1"}, "1-view": {"inbox"}, "1-carry": {"1"},
	}
	w := request("POST", "/settings", form, true)
	if w.Code != 303 || w.Header().Get("Location") != "/settings" {
		t.Fatal(w.Code, w.Body.String())
	}
	shortcuts, e := s.queueShortcuts(owner)
	if e != nil || len(shortcuts) != 2 || shortcuts[0].Name != "Inbox replacement" {
		t.Fatal(shortcuts, e)
	}
	buttons := queueButtons(shortcuts, "all", "synthetic", "project:alpha AND NOT archived", "review")
	if !buttons[1].Current || buttons[0].Current {
		t.Fatal(buttons)
	}
	u, e := url.Parse(buttons[1].URL)
	if e != nil || u.Query().Get("tags") != "" || !strings.Contains(u.Query().Get("q"), "Tag(\"project:alpha\")") {
		t.Fatal(u, e)
	}
	w = request("GET", buttons[1].URL, nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Inbox replacement") || !strings.Contains(w.Body.String(), `data-filter-name="Review" title="Open this saved filter">Review <span`) {
		t.Fatal(w.Code, w.Body.String())
	}
	form.Set("0-tags", "project:alpha AND")
	if w = request("POST", "/settings", form, true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	form.Set("csrf", "bad")
	if w = request("POST", "/settings", form, true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if _, e = s.queueShortcuts(Principal{ID: "agent"}); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if _, _, e = s.AddAgent("empty tag", []string{"agent:empty"}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Put(owner, Put{Title: "Synthetic", Tags: []string{"project:alpha"}, Labels: []string{"review"}}); e != nil {
		t.Fatal(e)
	}
	tags, e := s.tagCatalog(owner, false)
	if e != nil || len(tags) != 2 || tags[0].Name != "agent:empty" || tags[0].Cards != 0 || tags[0].ActiveAgents != 1 {
		t.Fatal(tags, e)
	}
	labels, e := s.tagCatalog(owner, true)
	if e != nil || len(labels) != 1 || labels[0].Name != "review" || labels[0].Cards != 1 {
		t.Fatal(labels, e)
	}
	w = request("GET", "/tags", nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "agent:empty") || !strings.Contains(w.Body.String(), "Workflow labels") {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request("GET", labels[0].URL, nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), ">Synthetic</a>") {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request("POST", "/settings", url.Values{"csrf": {sess.CSRF}, "operation": {"reset"}}, true)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	defaults, e = s.queueShortcuts(owner)
	if e != nil || len(defaults) != len(queueViews) {
		t.Fatal(defaults, e)
	}
}

// Legacy view URLs and the formula quick-fill must select the same cards. The
// formula remains visible and editable rather than hiding a second filter.
func TestQueueViewFormulaParity(t *testing.T) {
	s, _ := newStore(t)
	now := s.stamp()
	for _, v := range []Put{{Title: "Inbox", Status: "inbox"}, {Title: "Deferred", Status: "inbox", DeferUntil: now + 86400000}, {Title: "Blocked", Status: "blocked", StatusReason: "Fixture waiting reason"}, {Title: "Done", Status: "done"}} {
		if _, e := s.Put(owner, v); e != nil {
			t.Fatal(e)
		}
	}
	for _, view := range []string{"inbox", "blocked", "done", "deferred", "unread", "all", "triage"} {
		old := Filter{Status: view}
		switch view {
		case "deferred":
			old.Status = "all"
			old.Deferred = true
		case "unread":
			old.Status = "all"
			old.Unread = true
		case "triage":
			old.Status = "all"
			old.TriagePending = true
		}
		expected, e := s.List(owner, old)
		if e != nil {
			t.Fatal(e)
		}
		q, e := queueViewSearch(view, "")
		if e != nil {
			t.Fatal(e)
		}
		actual, e := s.List(owner, Filter{Status: "all", Search: q})
		if e != nil {
			t.Fatal(e)
		}
		if len(actual.Cards) != len(expected.Cards) {
			t.Fatalf("%s formula %s differs", view, q)
		}
		for i := range actual.Cards {
			if actual.Cards[i].ID != expected.Cards[i].ID {
				t.Fatal(view, actual, expected)
			}
		}
	}
}
