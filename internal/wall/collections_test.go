package wall

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestLabelCollectionScopeAndNotes(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "alpha", "agent:a")
	b, _ := agent(t, s, "beta", "agent:b")
	const label = "project:chemistry-edition"
	makeCard := func(title, tag string, labels ...string) Card {
		t.Helper()
		c, e := s.Put(owner, Put{Title: title, Tags: []string{tag}, Labels: labels})
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	first := makeCard("First", "agent:a", label, "repo:example/password_book")
	makeCard("Second", "agent:b", label)
	makeCard("Another project", "agent:b", "project:chemistry-edition-proofs")
	makeCard("Ungrouped", "agent:a")
	for _, tc := range []struct {
		p    Principal
		want int
	}{{owner, 2}, {a, 1}, {b, 2}} {
		out, e := s.ListCollections(tc.p, CollectionFilter{})
		if e != nil || len(out.Collections) != tc.want {
			t.Fatal(tc, out, e)
		}
		if out.Collections[0].CardCount != (map[bool]int{true: 2, false: 1})[tc.p.Owner] {
			t.Fatal(out)
		}
	}
	if _, e := getCollection(s.db, a, "project:chemistry-edition-proofs"); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	other, e := s.ListCollections(a, CollectionFilter{Prefix: "repo:"})
	if e != nil || len(other.Collections) != 1 || other.Collections[0].Label != "repo:example/password_book" {
		t.Fatal(other, e)
	}
	paged, e := s.ListCollections(owner, CollectionFilter{Limit: 1})
	if e != nil || paged.NextOffset == nil || *paged.NextOffset != 1 {
		t.Fatal(paged, e)
	}
	if e = s.saveCollectionNote(a, label, "unauthorized", 0); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if e = s.saveCollectionNote(owner, label, "First draft", 0); e != nil {
		t.Fatal(e)
	}
	if e = s.saveCollectionNote(owner, label, "Revised", 1); e != nil {
		t.Fatal(e)
	}
	if e = s.saveCollectionNote(owner, label, "Stale", 1); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if _, e = s.collectionNotes(a, label); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	notes, e := s.collectionNotes(owner, label)
	if e != nil || len(notes) != 2 || notes[0].Revision != 2 || notes[1].Body != "First draft" {
		t.Fatal(notes, e)
	}
	// A label does not grant a card or notes to a different principal.
	if _, e = s.Get(b, first.ID, 0, 10); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
}

func TestLabelCollectionBrowser(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	const label = "project:chemistry-edition"
	for _, in := range []Put{
		{Title: "Current chemistry", Status: "inbox", Labels: []string{label, "repo:example/password_book"}},
		{Title: "Done chemistry", Status: "done", Labels: []string{label}},
		{Title: "Other project", Status: "inbox", Labels: []string{"project:chemistry-edition-proofs"}},
		{Title: "Ungrouped queue item", Status: "inbox"},
	} {
		if _, e = s.Put(owner, in); e != nil {
			t.Fatal(e)
		}
	}
	a, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	h := a.Handler()
	request := func(method, path string, form url.Values, logged bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Origin", "http://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if logged {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := request("GET", "/projects", nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), label) {
		t.Fatal(w.Code, w.Body.String())
	}
	base := collectionURL(label)
	if w := request("GET", base+"?view=inbox", nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), "Current chemistry") || strings.Contains(w.Body.String(), "Done chemistry") || strings.Contains(w.Body.String(), "Other project") || strings.Contains(w.Body.String(), "Ungrouped queue item") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("GET", collectionURL("repo:example/password_book"), nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), "Current chemistry") {
		t.Fatal(w.Code, w.Body.String())
	}
	form := url.Values{"csrf": {session.CSRF}, "expected_revision": {"0"}, "body": {"# Working plan\n\n<script>doBad()</script>\n\n![remote](https://example.com/image.png)"}}
	if w := request("POST", base+"/notes", form, false); w.Code == 303 && w.Header().Get("Location") == base {
		t.Fatal("unauthenticated note accepted")
	}
	if w := request("POST", base+"/notes", form, true); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("GET", base, nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), "<h1>Working plan</h1>") || strings.Contains(w.Body.String(), "<script>doBad()") || strings.Contains(w.Body.String(), `src="https://example.com/image.png"`) {
		t.Fatal(w.Code, w.Body.String())
	}
}
