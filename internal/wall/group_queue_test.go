package wall

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestGroupQuickFiltersScopeAndOrigin(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-group-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-group-password")
	if e != nil {
		t.Fatal(e)
	}
	agentA, _ := agent(t, s, "alpha", "agent:a")
	agentB, _ := agent(t, s, "beta", "agent:b")
	create := func(title, status, tag string, labels ...string) Card {
		t.Helper()
		c, e := s.Put(owner, Put{Title: title, Status: status, StatusReason: fixtureWaitingReason(status), Tags: []string{tag}, Labels: labels})
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	first := create("Group A", "inbox", "agent:a", "project:x", "workstream:supplier", "workflow:ready")
	create("Group A outsider", "inbox", "agent:a", "workflow:ready")
	second := create("Group B", "inbox", "agent:a", "workstream:supplier", "workflow:ready")
	create("Group C closed", "done", "agent:a", "project:x", "workflow:ready")
	create("Group D private", "inbox", "agent:b", "workstream:supplier", "workflow:ready")
	create("Group E not ready", "inbox", "agent:a", "project:x")
	makeGroup := func(name, query, tag string) CardGroup {
		t.Helper()
		g, e := s.saveGroup(owner, CardGroup{Name: name, Query: query, ShareTag: tag})
		if e != nil {
			t.Fatal(e)
		}
		return g
	}
	root := makeGroup("Shared project", `=Label("project:x") OrderBy(title,asc)`, "agent:a")
	child := makeGroup("Supplier", `=Label("workstream:supplier")`, "agent:a")
	overlap := makeGroup("Overlap", `=AND(Label("project:x") Label("workstream:supplier"))`, "agent:a")
	ready := makeGroup("Ready", `=Label("workflow:ready")`, "agent:a")
	empty := makeGroup("Empty", `=Label("project:nonexistent")`, "agent:a")
	for _, edge := range []GroupEdge{{root.ID, child.ID, "union"}, {child.ID, overlap.ID, "union"}, {root.ID, ready.ID, "intersection"}} {
		if e = s.setGroupEdge(owner, edge, false); e != nil {
			t.Fatal(e)
		}
	}
	group, page, search, e := s.groupCards(agentA, root.ID, "=Status(inbox)", 0)
	if e != nil || group.Count != 3 || len(page.Cards) != 2 || page.Cards[0].ID != first.ID || page.Cards[1].ID != second.ID || !strings.Contains(search, "OrderBy(title,asc)") {
		t.Fatal(group, page, search, e)
	}
	if _, _, _, e = s.groupCards(agentB, root.ID, "", 0); !errors.Is(e, ErrNotFound) {
		t.Fatal("hidden group visible", e)
	}
	if _, zero, _, e := s.groupCards(agentA, empty.ID, "", 0); e != nil || len(zero.Cards) != 0 {
		t.Fatal(zero, e)
	}
	o := queueOrigin{Path: root.URL(), Search: search, Name: "Shared project · Open"}.forCard(first)
	parsed, e := parseQueueOrigin(o.token())
	if e != nil || parsed != o {
		t.Fatal(parsed, e)
	}
	if next, e := s.adjacentQueueCard(agentA, o, false); e != nil || next.ID != second.ID {
		t.Fatal("group origin escaped", next, e)
	}
	if next, e := s.adjacentQueueCard(agentA, o.forCard(second), false); e != nil || next.ID != "" {
		t.Fatal("closed/private returned", next, e)
	}
	if loginDestination(root.URL()+"?q="+url.QueryEscape(search)+"&offset=1") != root.URL()+"?offset=1&q="+url.QueryEscape(search) {
		t.Fatal("group deep link lost")
	}
	// Current graph restrictions are reevaluated, not trusted from the origin.
	ready.ShareTag = ""
	if _, e = s.saveGroup(owner, ready); e != nil {
		t.Fatal(e)
	}
	if _, _, _, e = s.groupCards(agentA, root.ID, "", 0); !errors.Is(e, ErrNotFound) {
		t.Fatal("hidden intersection broadened", e)
	}
	if _, e = s.adjacentQueueCard(agentA, o, false); !errors.Is(e, ErrNotFound) {
		t.Fatal("hidden intersection origin broadened", e)
	}
	other, _ := newStore(t)
	if _, _, _, e = other.groupCards(owner, root.ID, "", 0); !errors.Is(e, ErrNotFound) {
		t.Fatal("tenant group leak", e)
	}
	if e = s.saveQueueShortcuts(owner, []QueueShortcut{{Name: "Global only", View: "all"}}); e != nil {
		t.Fatal(e)
	}
	defaults, e := s.groupShortcuts(owner)
	if e != nil || len(defaults) < 5 || defaults[0].Name != "All" {
		t.Fatal(defaults, e)
	}
	if _, e = s.groupShortcuts(agentA); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if e = s.saveGroupShortcuts(agentA, defaults); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	request := func(method, path string, form url.Values, logged bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Origin", "http://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if logged {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	form := url.Values{"csrf": {session.CSRF}, "operation": {"save"}, "count": {"2"}, "0-name": {"Group custom"}, "0-position": {"1"}, "0-search": {"=Status(inbox)"}, "1-name": {"Zero failed"}, "1-position": {"2"}, "1-search": {"=Status(failed)"}}
	w := request("POST", "/settings/groups", form, true)
	if w.Code != 303 || w.Header().Get("Location") != "/settings/groups" {
		t.Fatal(w.Code, w.Body.String())
	}
	global, e := s.queueShortcuts(owner)
	if e != nil || len(global) != 1 || global[0].Name != "Global only" {
		t.Fatal(global, e)
	}
	own, e := s.groupShortcuts(owner)
	if e != nil || len(own) != 2 || own[0].Name != "Group custom" {
		t.Fatal(own, e)
	}
	otherPrefs, e := other.groupShortcuts(owner)
	if e != nil || len(otherPrefs) != len(defaults) || otherPrefs[0].Name != "All" {
		t.Fatal(otherPrefs, e)
	}
	for _, path := range []string{root.URL() + "?q=" + url.QueryEscape("=Status(inbox)"), collectionURL("project:x") + "?q=" + url.QueryEscape("=Status(inbox)")} {
		w = request("GET", path, nil, true)
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, `data-filter-name="Group custom"`) || !strings.Contains(body, `data-filter-name="Zero failed"`) || !strings.Contains(body, `(0/0)`) || strings.Contains(body, `data-filter-name="Global only"`) || strings.Contains(body, "Group A outsider") || strings.Contains(body, "Group C closed") {
			t.Fatal(path, w.Code, body)
		}
	}
	w = request("GET", "/?q=", nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `data-filter-name="Global only"`) || strings.Contains(w.Body.String(), `data-filter-name="Group custom"`) {
		t.Fatal(w.Code)
	}
	w = request("GET", "/groups", nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Shared project") || !strings.Contains(w.Body.String(), "workflow:ready") || !strings.Contains(w.Body.String(), "Label groups") {
		t.Fatal(w.Code, w.Body.String())
	}
	// Inherited sort and extra query survive an actual card navigation and WSS
	// fragment renders the same scoped group queue, with no global-queue leak.
	w = request("GET", root.URL()+"?q="+url.QueryEscape(search), nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), first.ID) || strings.Contains(w.Body.String(), "Group A outsider") {
		t.Fatal(w.Code)
	}
	endpoint := originCardURL(first, o)
	w = request("GET", endpoint, nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Back to Shared project") {
		t.Fatal(w.Code, w.Body.String())
	}
	r := httptest.NewRequest("GET", "/ws", nil)
	ev := app.renderWallFragment(r, session, fragmentSubscription{Path: root.URL() + "?q=" + url.QueryEscape(search), Generation: 1})
	if ev.Type != "fragment" || !strings.Contains(ev.HTML, "Group A") || strings.Contains(ev.HTML, "Group A outsider") {
		t.Fatal(ev.Type, ev.HTML)
	}
	w = request("POST", "/settings/groups", url.Values{"csrf": {session.CSRF}, "operation": {"reset"}}, true)
	if w.Code != 303 {
		t.Fatal(w.Code)
	}
	global, e = s.queueShortcuts(owner)
	if e != nil || global[0].Name != "Global only" {
		t.Fatal(global, e)
	}
}
