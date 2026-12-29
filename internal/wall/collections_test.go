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

func TestCollectionSharedNotesExplicitScopeAndRetry(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "alpha", "agent:a")
	b, _ := agent(t, s, "beta", "agent:b")
	const label = "project:test"
	for _, tag := range []string{"agent:a", "agent:b"} {
		if _, e := s.Put(owner, Put{Title: tag, Tags: []string{tag}, Labels: []string{label}}); e != nil {
			t.Fatal(e)
		}
	}
	if e := s.saveCollectionNote(owner, label, "private", 0); e != nil {
		t.Fatal(e)
	}
	if _, e := s.updateCollectionNote(owner, CollectionNoteInput{Label: label, Body: "shared", ExpectedRevision: 1}, "agent:a", "https://example.com/catalogue", "source-1"); e != nil {
		t.Fatal(e)
	}
	notes, e := s.collectionNotes(a, label)
	if e != nil || len(notes) != 1 || notes[0].Body != "shared" || notes[0].SourceRevision != "source-1" {
		t.Fatal(notes, e)
	}
	if _, e = s.collectionNotes(b, label); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	for _, p := range []Principal{owner, a, b} {
		result, e := s.ListCollections(p, CollectionFilter{Search: "shared"})
		if e != nil || len(result.Collections) != map[bool]int{true: 1, false: 0}[p.Owner || p.ID == a.ID] {
			t.Fatal(p, result, e)
		}
		private, e := s.ListCollections(p, CollectionFilter{Search: "private"})
		if e != nil || len(private.Collections) != 0 {
			t.Fatal(private, e)
		}
	}
	in := CollectionNoteInput{Label: label, Body: "agent revision", ExpectedRevision: 2, EventID: "note-rev-1"}
	if _, e = s.db.Exec("UPDATE agents SET can_write=0 WHERE id=?", a.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.updateCollectionNote(a, in, "", "", ""); !errors.Is(e, ErrScope) {
		t.Fatal("readonly agent mutated note", e)
	}
	if _, e = s.collectionNotes(a, label); e != nil {
		t.Fatal("readonly agent cannot read note", e)
	}
	if _, e = s.db.Exec("UPDATE agents SET can_write=1 WHERE id=?", a.ID); e != nil {
		t.Fatal(e)
	}

	receipt, e := s.updateCollectionNote(a, in, "", "", "")
	if e != nil {
		t.Fatal(e)
	}
	replay, e := s.updateCollectionNote(a, in, "", "", "")
	if e != nil || replay != receipt {
		t.Fatal(replay, e)
	}
	in.Body = "conflicting retry"
	if _, e = s.updateCollectionNote(a, in, "", "", ""); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if _, e = s.updateCollectionNote(b, in, "", "", ""); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if _, e = s.updateCollectionNote(owner, CollectionNoteInput{Label: label, Body: "now private", ExpectedRevision: 3}, "", "", ""); e != nil {
		t.Fatal(e)
	}
	if _, e = s.collectionNotes(a, label); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if _, e = s.updateCollectionNote(a, in, "", "", ""); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
}

func TestEmptyCollectionNoteRemainsOwnerOnly(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "member", "agent:a")
	label := "project:retained"
	c, e := s.Put(owner, Put{Title: "Moving card", Labels: []string{label}, Tags: []string{"agent:a"}})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.saveCollectionNote(owner, label, "Durable working note", 0); e != nil {
		t.Fatal(e)
	}
	empty := []string{}
	if _, e = s.Update(owner, Update{ID: c.ID, Labels: &empty}); e != nil {
		t.Fatal(e)
	}
	owned, e := getCollection(s.db, owner, label)
	if e != nil || owned.CardCount != 0 {
		t.Fatal(owned, e)
	}
	page, e := s.ListCollections(owner, CollectionFilter{Search: "Durable working note"})
	if e != nil || len(page.Collections) != 1 || page.Collections[0].CardCount != 0 {
		t.Fatal(page, e)
	}
	if _, e = getCollection(s.db, a, label); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	page, e = s.ListCollections(a, CollectionFilter{Search: "Durable working note"})
	if e != nil || len(page.Collections) != 0 {
		t.Fatal(page, e)
	}
}
func TestCollectionOriginKeepsExactScopeAndSort(t *testing.T) {
	s, _ := newStore(t)
	label := "repo:example/project"
	var cards []Card
	for _, f := range []struct {
		title  string
		labels []string
	}{{"A", []string{label}}, {"B", []string{label}}, {"C", nil}, {"D", []string{label}}} {
		c, e := s.Put(owner, Put{Title: f.title, Labels: f.labels})
		if e != nil {
			t.Fatal(e)
		}
		cards = append(cards, c)
	}
	o := queueOrigin{Search: "=Status(inbox) OrderBy(Title,asc)", Name: label + " · Search", Path: collectionURL(label)}.forCard(cards[1])
	got, e := parseQueueOrigin(o.token())
	if e != nil || got != o {
		t.Fatal(got, e)
	}
	prev, e := s.adjacentQueueCard(owner, o, true)
	if e != nil || prev.ID != cards[0].ID {
		t.Fatal(prev, e)
	}
	next, e := s.adjacentQueueCard(owner, o, false)
	if e != nil || next.ID != cards[3].ID {
		t.Fatal(next, e)
	}
	if !strings.HasPrefix(o.BackURL(), collectionURL(label)+"?") {
		t.Fatal(o.BackURL())
	}
	o.Path = "//outside.test"
	if _, e = parseQueueOrigin(o.token()); e == nil {
		t.Fatal("external path accepted")
	}
}
