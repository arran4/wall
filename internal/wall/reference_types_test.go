package wall

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestReferenceTypesAndCurrentWriteGrant(t *testing.T) {
	s, _ := newStore(t)
	writer, _ := agent(t, s, "Writer", "project:ref")
	_, readerToken, err := s.AddAgent("Reader", []string{"project:ref"}, false)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := s.Authenticate(readerToken)
	if err != nil {
		t.Fatal(err)
	}
	legacyURL := "https://docs.example.test/spreadsheets/1"
	card, err := s.Put(owner, Put{Title: "Typed references", Link: legacyURL, Tags: []string{"project:ref"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []SetCardLink{
		{CardID: card.ID, Relationship: "spreadsheet", URL: legacyURL, Label: "Explicit spreadsheet"},
		{CardID: card.ID, Relationship: "repository", URL: "https://example.test/owner/repo", Label: "Repository"},
		{CardID: card.ID, Relationship: "issue", URL: "https://example.test/owner/repo/issues/42"},
		{CardID: card.ID, Relationship: "invoice-custom", URL: "https://example.test/invoice"},
	} {
		link, err := s.PutLink(writer, in)
		if err != nil {
			t.Fatal(err)
		}
		repeat, err := s.PutLink(writer, in)
		if err != nil || repeat != link {
			t.Fatal(repeat, err)
		}
		if _, err = s.PutLink(reader, in); !errors.Is(err, ErrScope) {
			t.Fatal("reader retry", err)
		}
		in.ID = link.ID
		in.ExpectedRevision = link.Revision
		if _, err = s.PutLink(reader, in); !errors.Is(err, ErrScope) {
			t.Fatal("reader edit", err)
		}
		if err = s.DeleteLink(reader, RemoveCardLink{CardID: card.ID, ID: link.ID, ExpectedRevision: link.Revision}); !errors.Is(err, ErrScope) {
			t.Fatal("reader delete", err)
		}
		page, err := s.List(reader, Filter{Status: "all", Search: "Link.Type(" + in.Relationship + ")"})
		if err != nil || len(page.Cards) != 1 || page.Cards[0].ID != card.ID {
			t.Fatal(in.Relationship, page, err)
		}
	}
	thread, err := s.Get(reader, card.ID, 0, 20)
	if err != nil || thread.Card.Link != legacyURL || len(thread.Links) != 4 {
		t.Fatal(thread, err)
	}
	if err = s.UpdateAgent(writer.ID, "Writer", []string{"project:ref"}, false, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PutLink(writer, SetCardLink{CardID: card.ID, Relationship: "document", URL: "https://example.test/new"}); !errors.Is(err, ErrScope) {
		t.Fatal("stale writer create", err)
	}
	first := thread.Links[0]
	if err = s.DeleteLink(writer, RemoveCardLink{CardID: card.ID, ID: first.ID, ExpectedRevision: first.Revision}); !errors.Is(err, ErrScope) {
		t.Fatal("stale writer delete", err)
	}
}

func TestReferenceUISeparatesLegacyLinksAndTypes(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Bootstrap("synthetic-test-password"); err != nil {
		t.Fatal(err)
	}
	token, session, err := s.Login("synthetic-test-password")
	if err != nil {
		t.Fatal(err)
	}
	const legacy = "https://docs.example.test/spreadsheets/legacy"
	card, err := s.Put(owner, Put{Title: "Reference UI", Link: legacy})
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.Fork(owner, Fork{ID: card.ID, Title: "Internal fork", RequestID: "reference-ui-fork"})
	if err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(s, Config{BaseURL: "http://example.test"})
	if err != nil {
		t.Fatal(err)
	}
	h := app.Handler()
	req := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		r.Header.Set("Origin", "http://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	base := "/cards/" + card.ID
	w := req("GET", base+"?tab=links", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "External references (1)") || !strings.Contains(w.Body.String(), legacy) || strings.Contains(w.Body.String(), "No external references.") || strings.Contains(w.Body.String(), ">"+child.Title+"</a>") || !strings.Contains(w.Body.String(), "Monitored resources (0)") || !strings.Contains(w.Body.String(), `value="repository"`) || !strings.Contains(w.Body.String(), `value="__custom"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	w = req("GET", base+"?tab=relationships", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), ">"+child.Title+"</a>") || strings.Contains(w.Body.String(), `data-wall-frame="references"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	form := url.Values{"csrf": {session.CSRF}, "relationship": {"__custom"}, "custom_relationship": {"invoice-custom"}, "url": {"https://example.test/invoice"}, "featured_present": {"1"}, "featured": {"1"}}
	w = req("POST", base+"/links", form)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	form.Set("relationship", "spreadsheet")
	form.Set("url", legacy)
	w = req("POST", base+"/links", form)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = req("GET", base+"?tab=links", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "invoice-custom: example.test") || !strings.Contains(w.Body.String(), "Spreadsheet: docs.example.test") || !strings.Contains(w.Body.String(), "External references (3)") || !strings.Contains(w.Body.String(), "Spreadsheet") || !strings.Contains(w.Body.String(), `value="invoice-custom"`) || !strings.Contains(w.Body.String(), "invoice-custom") {
		t.Fatal(w.Code, w.Body.String())
	}
	w = req("GET", base+"?tab=evidence", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Find attachments") || strings.Contains(w.Body.String(), `data-wall-frame="evidence-references"`) || strings.Contains(w.Body.String(), "Add evidence link") {
		t.Fatal(w.Code, w.Body.String())
	}
}
