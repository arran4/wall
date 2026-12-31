package wall

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQueueSourceAndCopyControlsAreDistinct(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Bootstrap("synthetic-copy-password"); err != nil {
		t.Fatal(err)
	}
	token, _, err := s.Login("synthetic-copy-password")
	if err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(s, Config{BaseURL: "http://example.test"})
	if err != nil {
		t.Fatal(err)
	}
	card, err := s.Put(owner, Put{Title: "Synthetic source card", Status: "inbox", Labels: []string{"review"}, Link: "https://example.test/source"})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "http://example.test/", nil)
	r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, r)
	html := w.Body.String()
	for _, want := range []string{
		`<a data-nav href="/cards/` + card.ID + `" data-wall-origin=`,
		`class="queue-source-reference" href="https://example.test/source" target="_blank" rel="noopener noreferrer" aria-label="Open source reference"`,
		`data-copy-card-link="/cards/` + card.ID + `" aria-label="Copy canonical card URL"`,
		`class="card-copy-icon" aria-hidden="true"`,
		`class="card-copy-success-icon" aria-hidden="true"`,
	} {
		if w.Code != 200 || !strings.Contains(html, want) {
			t.Fatalf("missing %q (status %d)", want, w.Code)
		}
	}
	if !strings.Contains(html, `class="workflow-label-group" role="group" aria-label="Workflow labels"`) || !strings.Contains(html, `data-wall-frame="pill-workflow-review"`) {
		t.Fatal("missing grouped queue label editor")
	}
	if strings.Contains(html, `href="https://example.test/source" target="_blank" rel="noopener noreferrer">↗`) {
		t.Fatal("ambiguous new-window arrow remains")
	}

	r = httptest.NewRequest(http.MethodGet, "http://example.test/cards/"+card.ID, nil)
	r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
	w = httptest.NewRecorder()
	app.Handler().ServeHTTP(w, r)
	html = w.Body.String()
	if w.Code != 200 || strings.Count(html, `data-copy-card-link="/cards/`+card.ID+`"`) != 2 ||
		!strings.Contains(html, `<h1 data-wall-frame="title">Synthetic source card</h1>`) ||
		!strings.Contains(html, `data-copy-default-label="Copy card link" aria-label="Copy card link"`) ||
		!strings.Contains(html, `class="workflow-label-group" role="group" aria-label="Workflow labels"`) ||
		!strings.Contains(html, `data-wall-frame="pill-workflow-review"`) {
		t.Fatalf("missing distinct title and menu controls (status %d)", w.Code)
	}
}
