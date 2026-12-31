package wall

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestCardEditDetailsAtomicAndScopedSections(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Bootstrap("synthetic-owner-password"); err != nil {
		t.Fatal(err)
	}
	token, session, err := s.Login("synthetic-owner-password")
	if err != nil {
		t.Fatal(err)
	}
	card, err := s.Put(owner, Put{Title: "Old title", Status: "inbox", Tags: []string{"project:private"}, Labels: []string{"review"}, Link: "https://example.invalid/legacy"})
	if err != nil {
		t.Fatal(err)
	}
	desc, note := "Old description", "Existing shared **note**"
	zero := int64(0)
	if _, err = s.UpdateCardReference(owner, CardReferenceInput{ID: card.ID, ExpectedRevision: &zero, Description: &desc, Body: &note}); err != nil {
		t.Fatal(err)
	}
	feature := true
	first, err := s.PutLink(owner, SetCardLink{CardID: card.ID, Relationship: "issue", URL: "https://example.invalid/issue", Label: "Issue", Featured: &feature})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.PutLink(owner, SetCardLink{CardID: card.ID, Relationship: "source", URL: "https://example.invalid/source", Label: "Source", Featured: &feature})
	if err != nil {
		t.Fatal(err)
	}
	read := func() Thread {
		t.Helper()
		v, e := s.Get(owner, card.ID, 0, 20)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	old := read()
	rev := old.Card.Revision
	title := "Must roll back"
	if _, err = s.updateCardDetails(owner, Update{ID: card.ID, Title: &title, ExpectedRevision: &rev}, 0, "New description"); !errors.Is(err, ErrConflict) {
		t.Fatal("stale reference accepted", err)
	}
	after := read()
	if after.Card.Title != old.Card.Title || after.Card.Revision != old.Card.Revision || after.Reference != old.Reference {
		t.Fatal("partial stale-reference write", after)
	}
	if _, err = s.updateCardDetails(owner, Update{ID: card.ID, Title: &title, ExpectedRevision: &rev}, old.Reference.Revision, "bad\x00description"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if v := read(); v.Card.Title != old.Card.Title || v.Card.Revision != rev || v.Reference != old.Reference {
		t.Fatal("partial invalid-description write", v)
	}
	app, err := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	req := func(method, endpoint string, values url.Values, authorized bool, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://example.test/cards/"+card.ID+endpoint, strings.NewReader(values.Encode()))
		if authorized {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	w := req("GET", "", nil, true, "")
	for _, want := range []string{`data-card-edit data-wall-frame="edit"`, `data-card-basic-edit`, `name="description" maxlength="500" value="Old description"`, `External references (3)`, `Workflow labels (1)`, `Access grants`, `Assigned agent`, `Status: inbox`, `Save legacy reference`, `Show in card header`} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatal("missing modal field", want, w.Code)
		}
	}
	if strings.Contains(w.Body.String(), `data-card-basic-edit name="link"`) {
		t.Fatal("basic edit contains unrelated legacy field")
	}
	form := url.Values{"csrf": {session.CSRF}, "expected_revision": {strconv.FormatInt(rev, 10)}, "title": {"New title"}, "description": {"New description"}, "reference_revision": {strconv.FormatInt(old.Reference.Revision, 10)}}
	post := func(path string, v url.Values) *httptest.ResponseRecorder {
		return req("POST", path, v, true, "https://example.test")
	}
	if w := req("POST", "/update", form, false, "https://example.test"); w.Code != 401 {
		t.Fatal("unauthenticated edit", w.Code)
	}
	if w := req("POST", "/update", form, true, "https://elsewhere.test"); w.Code != 403 {
		t.Fatal("origin rejection", w.Code)
	}
	form.Set("tags", "project:broadened")
	if w := post("/update", form); w.Code != 400 {
		t.Fatal("mixed access accepted", w.Code)
	}
	form.Del("tags")
	if w := post("/update", form); w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	v := read()
	if v.Card.Title != "New title" || v.Reference.Description != "New description" || v.Reference.Body != note || v.Reference.Revision != old.Reference.Revision+1 || v.Card.Link != old.Card.Link || len(v.Links) != 2 || v.Card.Status != old.Card.Status || strings.Join(v.Card.Tags, ",") != strings.Join(old.Card.Tags, ",") || strings.Join(v.Card.Labels, ",") != strings.Join(old.Card.Labels, ",") {
		t.Fatal("basic changed unrelated content", v)
	}
	if w := post("/update", form); w.Code != 409 {
		t.Fatal("stale card accepted", w.Code)
	}
	label := url.Values{"csrf": {session.CSRF}, "expected_revision": {strconv.FormatInt(v.Card.Revision, 10)}, "labels": {"ready"}}
	if w := post("/update", label); w.Code != 303 {
		t.Fatal(w.Code)
	}
	v = read()
	if strings.Join(v.Card.Labels, ",") != "ready" || strings.Join(v.Card.Tags, ",") != strings.Join(old.Card.Tags, ",") || v.Reference.Body != note {
		t.Fatal("label changed access/note", v)
	}
	linked := url.Values{"csrf": {session.CSRF}, "expected_revision": {strconv.FormatInt(first.Revision, 10)}, "relationship": {"issue"}, "url": {"https://example.invalid/issue-new"}, "label": {"Updated issue"}, "featured_present": {"1"}, "featured": {"1"}}
	if w := post("/links/"+first.ID, linked); w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	v = read()
	if len(v.Links) != 2 || !v.Links[0].Featured || !v.Links[1].Featured || v.Card.Link != old.Card.Link || v.Reference.Body != note || v.Card.Status != old.Card.Status {
		t.Fatal("typed link altered unrelated data", v)
	}
	// An omitted field should never clear the saved shared note or grants.
	form.Set("expected_revision", strconv.FormatInt(v.Card.Revision, 10))
	form.Set("reference_revision", strconv.FormatInt(v.Reference.Revision, 10))
	form.Del("description")
	if w := post("/update", form); w.Code != 400 {
		t.Fatal("missing description accepted", w.Code)
	}
}
