package wall

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestShortcutIndividualEditAndPreview(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-editor-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-editor-password")
	if e != nil {
		t.Fatal(e)
	}
	if e = s.saveQueueShortcuts(owner, []QueueShortcut{{Name: "First", View: "all", Search: "=Status(inbox)"}, {Name: "Second", View: "all", Search: "=Status(blocked)"}}); e != nil {
		t.Fatal(e)
	}
	raw, _ := s.queueShortcuts(owner)
	rows, e := shortcutIdentities(raw, shortcutKey(owner, false))
	if e != nil {
		t.Fatal(e)
	}
	first, second := rows[0], rows[1]
	if e = s.editShortcut(owner, false, shortcutEdit{Operation: "save-one", ID: first.ID, Revision: first.Revision, Name: "First edited", Query: `=AND(Status(inbox) Label("project:editor"))`, Position: 1, OriginalPosition: 1}); e != nil {
		t.Fatal(e)
	}
	if e = s.editShortcut(owner, false, shortcutEdit{Operation: "save-one", ID: second.ID, Revision: second.Revision, Name: "Second edited", Query: "=Status(done)", Position: 2, OriginalPosition: 2}); e != nil {
		t.Fatal(e)
	}
	// The old first row cannot overwrite the successful edit.
	if e = s.editShortcut(owner, false, shortcutEdit{Operation: "save-one", ID: first.ID, Revision: first.Revision, Name: "Stale", Query: "", Position: 1, OriginalPosition: 1}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	raw, e = s.queueShortcuts(owner)
	if e != nil || raw[0].Name != "First edited" || raw[1].Name != "Second edited" || raw[0].Revision != first.Revision+1 || raw[1].Revision != second.Revision+1 {
		t.Fatal(raw, e)
	}
	if e = s.editShortcut(owner, false, shortcutEdit{Operation: "remove-one", ID: raw[0].ID, Revision: raw[0].Revision}); e != nil {
		t.Fatal(e)
	}
	if e = s.editShortcut(owner, false, shortcutEdit{Operation: "remove-one", ID: raw[0].ID, Revision: raw[0].Revision}); e != nil {
		t.Fatal("replay removal", e)
	}
	raw, e = s.queueShortcuts(owner)
	if e != nil || len(raw) != 1 || raw[0].ID != second.ID {
		t.Fatal(raw, e)
	}
	id, e := randomID(16)
	if e != nil {
		t.Fatal(e)
	}
	add := shortcutEdit{Operation: "add-one", ID: id, Name: "Added", Query: "=Status(inbox)", Position: 2, OriginalPosition: 2}
	for i := 0; i < 2; i++ {
		if e = s.editShortcut(owner, false, add); e != nil {
			t.Fatal(e)
		}
	}
	raw, _ = s.queueShortcuts(owner)
	if len(raw) != 2 {
		t.Fatal(raw)
	}
	if e = s.editShortcut(Principal{ID: "agent"}, false, add); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	// Independent group preferences and preview membership, not global scope.
	if e = s.saveGroupShortcuts(owner, []QueueShortcut{{Name: "Group preset", View: "all"}}); e != nil {
		t.Fatal(e)
	}
	a, e := s.Put(owner, Put{Title: "Member", Labels: []string{"project:editor"}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Append(owner, a.ID, "Unviewed synthetic comment", false, nil); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Put(owner, Put{Title: "Outside", Labels: []string{"project:other"}}); e != nil {
		t.Fatal(e)
	}
	g, e := s.saveGroup(owner, CardGroup{Name: "Editor group", Query: `=Label("project:editor")`})
	if e != nil {
		t.Fatal(e)
	}
	var readCountBefore, readCountAfter int
	if e = s.db.QueryRow("SELECT count(*) FROM reads").Scan(&readCountBefore); e != nil {
		t.Fatal(e)
	}
	preview, e := s.shortcutPreview(owner, true, g.URL(), "=Status(inbox)")
	if e != nil || preview.Count != 1 || len(preview.Cards) != 1 || preview.Cards[0].Title != "Member" {
		t.Fatal(preview, e)
	}
	preview, e = s.shortcutPreview(owner, true, collectionURL("project:editor"), "=Status(inbox)")
	if e != nil || preview.Count != 1 {
		t.Fatal(preview, e)
	}
	if _, e = s.shortcutPreview(owner, true, "", ""); !errors.Is(e, ErrInvalid) {
		t.Fatal("unscoped group preview", e)
	}
	if _, e = s.shortcutPreview(Principal{ID: "agent"}, false, "", ""); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if e = s.db.QueryRow("SELECT count(*) FROM reads").Scan(&readCountAfter); e != nil || readCountBefore != readCountAfter {
		t.Fatal(readCountBefore, readCountAfter, e)
	}
	q, e := composeShortcutQuery("=Status(inbox)", "or", "label", "project:editor")
	if e != nil {
		t.Fatal(e)
	}
	q, e = composeShortcutQuery(q, "not", "status", "done")
	if e != nil {
		t.Fatal(e)
	}
	q, e = composeShortcutQuery(q, "order", "title", "asc")
	if e != nil || !strings.Contains(q, "OrderBy(title,asc)") {
		t.Fatal(q, e)
	}
	if _, _, e = compileCardSearch(owner, q, s.stamp()); e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	req := func(method, path string, v url.Values, logged bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(v.Encode()))
		r.Header.Set("Origin", "http://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if logged {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	w := req("GET", "/settings/groups?group="+url.QueryEscape(g.URL()), nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Group preset") || !strings.Contains(w.Body.String(), "Preview search") || strings.Contains(w.Body.String(), "Remove this button") {
		t.Fatal(w.Code, w.Body.String())
	}
	form := url.Values{"csrf": {session.CSRF}, "query": {"=Status(inbox)"}, "group": {g.URL()}}
	w = req("POST", "/settings/groups/preview", form, true)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if e = json.Unmarshal(w.Body.Bytes(), &preview); e != nil || preview.Count != 1 {
		t.Fatal(preview, e)
	}
	form.Set("csrf", "bad")
	w = req("POST", "/settings/groups/preview", form, true)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	w = req("POST", "/settings/groups/preview", form, false)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}
