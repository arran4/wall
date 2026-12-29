package wall

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestQueueLabelEdit(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	tok, sess, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	card, e := s.Put(owner, Put{Title: "Synthetic task", Tags: []string{"agent:reviewer"}, Labels: []string{"review"}})
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	submit := func(rev int64, csrf, labels, view, query string) *httptest.ResponseRecorder {
		data := url.Values{"csrf": {csrf}, "expected_revision": {strconv.FormatInt(rev, 10)}, "labels": {labels}, "return_view": {view}, "return_q": {query}, "return_offset": {"50"}, "tags": {"agent:outside"}}
		r := httptest.NewRequest(http.MethodPost, "https://example.test/cards/"+card.ID+"/queue-labels", strings.NewReader(data.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://example.test")
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	if w := submit(card.Revision, "bad", "new", "all", "Synthetic"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := submit(card.Revision, sess.CSRF, "new", "//outside.test", "Synthetic"); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := submit(card.Revision, sess.CSRF, "new", "all", "Synthetic"); w.Code != 303 || w.Header().Get("Location") != "/?offset=50&q=Synthetic" {
		t.Fatal(w.Code, w.Header())
	}
	if w := submit(card.Revision, sess.CSRF, "stale", "all", "Synthetic"); w.Code != 409 {
		t.Fatal(w.Code)
	}
	thread, e := s.Get(owner, card.ID, 0, 10)
	if e != nil || len(thread.Card.Labels) != 1 || thread.Card.Labels[0] != "new" || len(thread.Card.Tags) != 1 || thread.Card.Tags[0] != "agent:reviewer" {
		t.Fatal(thread, e)
	}
	if w := submit(thread.Card.Revision, sess.CSRF, "", "inbox", ""); w.Code != 303 || strings.Contains(w.Header().Get("Location"), "view=") || !strings.Contains(w.Header().Get("Location"), "q=") {
		t.Fatal(w.Code)
	}
	thread, e = s.Get(owner, card.ID, 0, 10)
	if e != nil || len(thread.Card.Labels) != 0 || len(thread.Card.Tags) != 1 {
		t.Fatal(thread, e)
	}
}
