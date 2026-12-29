package wall

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestQueueNewMenuSnapshotDismissal(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	cookie, sess, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	p, _ := agent(t, s, "synthetic-agent", "project:test")
	c, e := s.Put(owner, Put{Title: "Synthetic new card", Tags: []string{"project:test"}})
	if e != nil {
		t.Fatal(e)
	}
	first, e := s.Append(p, c.ID, "First reply", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	page, e := s.List(owner, Filter{Status: "all"})
	if e != nil || len(page.Cards) != 1 || !page.Cards[0].Unread || page.ReadThrough[c.ID] != first.ID {
		t.Fatal(page, e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	req := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Origin", "http://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	w := req("GET", "/?view=all&q=Synthetic", nil)
	for _, want := range []string{"Dismiss New", "Add New to query", "Add NOT New to query", "Search all New", "name=\"through\" value=\"" + strconv.FormatInt(first.ID, 10) + "\""} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatal("missing", want, w.Code)
		}
	}
	// Merely listing a card never acknowledges it. A later reply arriving before
	// dismissal remains unread even though we explicitly acknowledge the snapshot.
	second, e := s.Append(p, c.ID, "Later reply", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	form := url.Values{"csrf": {sess.CSRF}, "read_state": {"dismiss"}, "through": {strconv.FormatInt(first.ID, 10)}, "return_to": {"/?view=all&q=Synthetic"}}
	w = req("POST", "/cards/"+c.ID+"/read", form)
	if w.Code != 303 || w.Header().Get("Location") != "/?q=Synthetic&view=all" {
		t.Fatal(w.Code, w.Header())
	}
	latest, e := s.Get(owner, c.ID, 0, 20)
	if e != nil || !latest.Card.Unread || latest.ReadThrough != second.ID {
		t.Fatal(latest, e)
	}
	form.Set("through", strconv.FormatInt(second.ID, 10))
	form.Set("return_to", "https://foreign.example")
	w = req("POST", "/cards/"+c.ID+"/read", form)
	if w.Code != 303 || w.Header().Get("Location") != "/" {
		t.Fatal(w.Code, w.Header())
	}
	latest, e = s.Get(owner, c.ID, 0, 20)
	if e != nil || latest.Card.Unread {
		t.Fatal(latest, e)
	}
}
