package wall

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestNavigationContextReverseAllTiesAndReset(t *testing.T) {
	s, _ := newStore(t)
	for i := 0; i < 5; i++ {
		if _, err := s.Put(owner, Put{Title: "Same title", Labels: []string{"fixture:nav"}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Put(owner, Put{Title: "Outside", Labels: []string{"fixture:outside"}}); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"title", "created", "updated", "status", "deferred"} {
		t.Run(field, func(t *testing.T) {
			q := "=Label(fixture:nav) Status(inbox) OrderBy(" + field + ",asc)"
			page, err := s.List(owner, Filter{Status: "all", Search: q})
			if err != nil || len(page.Cards) != 5 {
				t.Fatal(page, err)
			}
			o := queueOrigin{Search: q, Name: "Search", Path: "/", Opened: 123}.forCard(page.Cards[2])
			reversed, matched, position, err := s.reviseQueueOrigin(owner, o, o.ID, q, "", "", "reverse")
			if err != nil || !matched || position != "preserved" || reversed.Key != o.Key || reversed.Opened != o.Opened {
				t.Fatal(reversed, matched, position, err)
			}
			if !strings.HasSuffix(reversed.Search, "OrderBy("+field+",desc)") {
				t.Fatal(reversed.Search)
			}
			got, err := s.List(owner, Filter{Status: "all", Search: reversed.Search})
			if err != nil || len(got.Cards) != 5 {
				t.Fatal(got, err)
			}
			for i, c := range got.Cards {
				if c.ID != page.Cards[4-i].ID {
					t.Fatal(field, "not exact reversal", got.Cards, page.Cards)
				}
			}
			one, err := s.List(owner, Filter{Status: "all", Search: reversed.Search, Offset: 3, Limit: 1})
			if err != nil || len(one.Cards) != 1 || one.Cards[0].ID != page.Cards[1].ID {
				t.Fatal(one, err)
			}
			next, err := s.adjacentQueueCard(owner, reversed, false)
			if err != nil || next.ID != page.Cards[1].ID {
				t.Fatal(next, err)
			}
			prev, err := s.adjacentQueueCard(owner, o, true)
			if err != nil || prev.ID != next.ID {
				t.Fatal(prev, err)
			}
		})
	}
	q := "=Label(fixture:nav) Status(inbox)"
	page, err := s.List(owner, Filter{Status: "all", Search: q})
	if err != nil || len(page.Cards) != 5 {
		t.Fatal(page, err)
	}
	o := queueOrigin{Search: q, Name: "Search", Path: "/", Opened: 456}.forCard(page.Cards[2])
	done := "done"
	if _, err = s.Update(owner, Update{ID: o.ID, Status: &done}); err != nil {
		t.Fatal(err)
	}
	reversed, matched, position, err := s.reviseQueueOrigin(owner, o, o.ID, q, "", "", "reverse")
	if err != nil || matched || position != "preserved" || reversed.Start || !strings.HasSuffix(reversed.Search, "OrderBy(updated,asc)") {
		t.Fatal(reversed, matched, position, err)
	}
	next, err := s.adjacentQueueCard(owner, reversed, false)
	if err != nil || next.ID != page.Cards[1].ID {
		t.Fatal(next, err)
	}
	reset, matched, position, err := s.reviseQueueOrigin(owner, reversed, o.ID, reversed.Search, "", "", "reset")
	if err != nil || matched || position != "start" || !reset.Start {
		t.Fatal(reset, matched, position, err)
	}
	first, err := s.adjacentQueueCard(owner, reset, false)
	if err != nil || first.ID != page.Cards[4].ID {
		t.Fatal(first, err)
	}
	prev, err := s.adjacentQueueCard(owner, reset, true)
	if err != nil || prev.ID != "" {
		t.Fatal(prev, err)
	}
	if reset.forCard(first).Start {
		t.Fatal("start not cleared after navigating")
	}
	if _, _, _, err = s.reviseQueueOrigin(owner, o, o.ID, q, "title", "asc", "reverse"); !errors.Is(err, ErrInvalid) {
		t.Fatal("reverse silently discarded edits", err)
	}
	if _, _, _, err = s.reviseQueueOrigin(Principal{}, o, o.ID, q, "", "", "apply"); !errors.Is(err, ErrScope) {
		t.Fatal(err)
	}
}

func TestNavigationContextScopeAndHTTP(t *testing.T) {
	s, _ := newStore(t)
	var cards []Card
	for _, name := range []string{"A", "B", "C"} {
		c, err := s.Put(owner, Put{Title: name, Labels: []string{"fixture:nav"}})
		if err != nil {
			t.Fatal(err)
		}
		cards = append(cards, c)
	}
	outside, err := s.Put(owner, Put{Title: "Z"})
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.saveGroup(owner, CardGroup{Name: "Fixture group", Query: "=Label(fixture:nav) OrderBy(title,asc)"})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{collectionURL("fixture:nav"), g.URL()} {
		o := queueOrigin{Search: "=OrderBy(title,asc)", Name: "Fixture", Path: path}.forCard(cards[1])
		fresh, _, _, err := s.reviseQueueOrigin(owner, o, o.ID, o.Search, "", "", "reverse")
		if err != nil {
			t.Fatal(err)
		}
		next, err := s.adjacentQueueCard(owner, fresh, false)
		if err != nil || next.ID != cards[0].ID {
			t.Fatal(next, err)
		}
		prev, err := s.adjacentQueueCard(owner, fresh, true)
		if err != nil || prev.ID != cards[2].ID || prev.ID == outside.ID {
			t.Fatal(prev, err)
		}
	}
	if err = s.Bootstrap("synthetic-password"); err != nil {
		t.Fatal(err)
	}
	tok, sess, err := s.Login("synthetic-password")
	if err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	c := cards[1]
	before, err := s.get(owner, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	o := queueOrigin{Search: "=Label(fixture:nav) OrderBy(title,asc)", Name: "Custom", Path: "/", Opened: 123}.forCard(c)
	form := url.Values{"csrf": {sess.CSRF}, "origin": {o.token()}, "query": {o.Search}, "sort_field": {""}, "sort_direction": {""}, "mode": {"reverse"}}
	req := func(method, path string, form url.Values, origin string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://example.test"+path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://example.test")
		if auth {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
		}
		if origin != "" {
			r.Header.Set("X-Wall-Fragment", "1")
			r.Header.Set("X-Wall-Origin", origin)
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	w := req("POST", c.URL+"/navigation-context", form, "", true)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var receipt navigationContextReceipt
	if err = json.Unmarshal(w.Body.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	revised, err := parseQueueOrigin(receipt.Origin)
	if err != nil || revised.ID != c.ID || revised.Name != "Search" || receipt.Query != revised.Search {
		t.Fatal(revised, receipt, err)
	}
	back, err := url.Parse(revised.BackURL())
	if err != nil || back.Query().Get("q") != receipt.Query {
		t.Fatal(back, err)
	}
	w = req("GET", c.URL, nil, receipt.Origin, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "data-origin=\""+receipt.Origin+"\"") || !strings.Contains(w.Body.String(), "href=\""+cards[0].URL+"\"") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = req("POST", c.URL+"/navigation-context", form, "", false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w = req("POST", outside.URL+"/navigation-context", form, "", true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	form.Set("query", "=unknown(invalid)")
	form.Set("mode", "apply")
	if w = req("POST", c.URL+"/navigation-context", form, "", true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	form.Set("csrf", "bad")
	if w = req("POST", c.URL+"/navigation-context", form, "", true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	after, err := s.get(owner, c.ID)
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatal("navigation context mutated card", after, before, err)
	}
}
