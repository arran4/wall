package wall

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestClosedAliasAndCloseNextUsesFreshOrigin(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	tok, sess, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	add := func(title string) Card {
		t.Helper()
		c, e := s.Put(owner, Put{Title: title})
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	a, b, c := add("A"), add("B"), add("C")
	o := queueOrigin{Search: "=Status(inbox) OrderBy(title,asc)", Name: "Ordered inbox", Path: "/"}.forCard(a)
	req := func(card Card, origin queueOrigin, revision int64) *httptest.ResponseRecorder {
		form := url.Values{"csrf": {sess.CSRF}, "origin": {origin.token()}, "expected_revision": {strconv.FormatInt(revision, 10)}, "status": {"closed"}, "close_next": {"1"}}
		r := httptest.NewRequest(http.MethodPost, "https://example.test"+card.URL+"/update", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://example.test")
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	closed := "closed"
	if b, e = s.Update(owner, Update{ID: b.ID, Status: &closed}); e != nil || b.Status != "done" {
		t.Fatal(b, e)
	}
	if w := req(a, o, a.Revision+10); w.Code != 409 {
		t.Fatal("stale close", w.Code)
	}
	w := req(a, o, a.Revision)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	u, e := url.Parse(w.Header().Get("Location"))
	if e != nil || u.Path != c.URL {
		t.Fatal(u, e)
	}
	next, e := parseQueueOrigin(u.Query().Get("origin"))
	if e != nil || next.ID != c.ID || next.Search != o.Search {
		t.Fatal(next, e)
	}
	actual, e := s.Get(owner, c.ID, 0, 1)
	if e != nil || actual.Card.Status != "inbox" || actual.Card.Revision != c.Revision {
		t.Fatal("next mutated", actual, e)
	}
	if w = req(c, next, c.Revision); w.Code != 303 || w.Header().Get("Location") != o.BackURL() {
		t.Fatal("empty next fallback", w.Code, w.Header())
	}
	page, e := s.List(owner, Filter{Status: "closed", Search: "Status(closed)"})
	if e != nil || len(page.Cards) != 3 {
		t.Fatal(page, e)
	}
	for _, v := range page.Cards {
		if v.Status != "done" {
			t.Fatal("stored alias", v.Status)
		}
	}
	blocked := add("Unresolved action")
	if _, e = s.AppendEventWithMetadata(owner, blocked.ID, "Still required", false, nil, "open-action", PostMetadata{Kind: CommentAction}); e != nil {
		t.Fatal(e)
	}
	fresh, e := s.Get(owner, blocked.ID, 0, 1)
	if e != nil {
		t.Fatal(e)
	}
	if w = req(fresh.Card, o.forCard(fresh.Card), fresh.Card.Revision); w.Code != 409 {
		t.Fatal("open action closed", w.Code)
	}
}
