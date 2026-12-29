package wall

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestIndividualPillActions(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	tok, sess, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	c, e := s.Put(owner, Put{Title: "Fixture", Tags: []string{"agent:one", "agent:two"}, Labels: []string{"project:a", "ready"}})
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	submit := func(rev int64, csrf, kind, old, value, action string) *httptest.ResponseRecorder {
		form := url.Values{"csrf": {csrf}, "expected_revision": {strconv.FormatInt(rev, 10)}, "kind": {kind}, "old": {old}, "value": {value}, "action": {action}, "return_to": {"/?q=Fixture&offset=50"}}
		r := httptest.NewRequest(http.MethodPost, "https://example.test/cards/"+c.ID+"/pill", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://example.test")
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	read := func() Card {
		x, e := s.Get(owner, c.ID, 0, 1)
		if e != nil {
			t.Fatal(e)
		}
		return x.Card
	}
	if w := submit(c.Revision, "bad", "workflow", "ready", "review", "change"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := submit(c.Revision, sess.CSRF, "workflow", "ready", "review", "change"); w.Code != 303 || w.Header().Get("Location") != "/?offset=50&q=Fixture" {
		t.Fatal(w.Code, w.Header())
	}
	current := read()
	if !contains(current.Labels, "review") || contains(current.Labels, "ready") || !contains(current.Labels, "project:a") || !contains(current.Tags, "agent:one") {
		t.Fatal(current)
	}
	if w := submit(c.Revision, sess.CSRF, "workflow", "project:a", "", "remove"); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := submit(current.Revision, sess.CSRF, "workflow", "project:a", "defer:tomorrow", "change"); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := submit(current.Revision, sess.CSRF, "access", "agent:one", "", "remove"); w.Code != 303 {
		t.Fatal(w.Code)
	}
	current = read()
	if contains(current.Tags, "agent:one") || !contains(current.Tags, "agent:two") || !contains(current.Labels, "project:a") {
		t.Fatal(current)
	}
	if w := submit(current.Revision, sess.CSRF, "workflow", "project:a", "", "remove"); w.Code != 303 {
		t.Fatal(w.Code)
	}
	current = read()
	if contains(current.Labels, "project:a") || !contains(current.Labels, "review") || !contains(current.Tags, "agent:two") {
		t.Fatal(current)
	}
}
