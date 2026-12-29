package wall

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	wallDB "github.com/arran4/wall/internal/db"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestGroupMembershipScopeAndCycle(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "synthetic-a", "agent:a")
	b, _ := agent(t, s, "synthetic-b", "agent:b")
	for _, in := range []Put{
		{Title: "Project only", Tags: []string{"agent:a"}, Labels: []string{"project:sample"}},
		{Title: "Supplier only", Tags: []string{"agent:a"}, Labels: []string{"workstream:supplier"}},
		{Title: "Both", Tags: []string{"agent:a"}, Labels: []string{"project:sample", "workstream:supplier"}},
		{Title: "Hidden supplier", Tags: []string{"agent:b"}, Labels: []string{"workstream:supplier"}},
		{Title: "Ungrouped", Tags: []string{"agent:a"}},
	} {
		if _, e := s.Put(owner, in); e != nil {
			t.Fatal(e)
		}
	}
	create := func(name, query, tag string) CardGroup {
		t.Helper()
		g, e := s.saveGroup(owner, CardGroup{Name: name, Kind: "Project", Query: query, ShareTag: tag})
		if e != nil {
			t.Fatal(e)
		}
		return g
	}
	root := create("Project", `=Label("project:sample") OrderBy(title,asc)`, "agent:a")
	child := create("Supplier", `=Label("workstream:supplier")`, "agent:a")
	sharedChild := create("Shared overlap", `=AND(Label("workstream:supplier") Label("project:sample"))`, "agent:a")
	private := create("Private group", `=Label("workstream:supplier")`, "")
	empty := create("Empty", `=Label("project:empty")`, "")
	if g, e := s.getGroup(owner, empty.ID); e != nil || g.Count != 0 {
		t.Fatal(g, e)
	}
	for _, edge := range []GroupEdge{{root.ID, child.ID, "union"}, {root.ID, sharedChild.ID, "union"}, {child.ID, sharedChild.ID, "union"}, {root.ID, private.ID, "union"}} {
		if e := s.setGroupEdge(owner, edge, false); e != nil {
			t.Fatal(e)
		}
	}
	if e := s.setGroupEdge(owner, GroupEdge{sharedChild.ID, root.ID, "union"}, false); !errors.Is(e, ErrInvalid) {
		t.Fatal("cycle accepted", e)
	}
	if e := s.setGroupEdge(owner, GroupEdge{root.ID, root.ID, "union"}, false); !errors.Is(e, ErrInvalid) {
		t.Fatal("self edge", e)
	}
	for _, tc := range []struct {
		p        Principal
		want     int
		children int
	}{{owner, 4, 3}, {a, 3, 2}} {
		view, e := s.getGroup(tc.p, root.ID)
		if e != nil || view.Count != tc.want || len(view.Children) != tc.children {
			t.Fatal(view, e)
		}
		page, e := s.List(tc.p, Filter{Status: "all", Search: view.EffectiveQuery})
		if e != nil || len(page.Cards) != tc.want {
			t.Fatal(page, e)
		}
		if !strings.Contains(view.EffectiveQuery, "OrderBy(title,asc)") {
			t.Fatal(view)
		}
	}
	if _, e := s.getGroup(b, root.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	if _, e := s.getGroup(a, private.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	if e := s.setGroupEdge(owner, GroupEdge{root.ID, private.ID, "intersection"}, false); e != nil {
		t.Fatal(e)
	}
	if _, e := s.getGroup(a, root.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal("hidden intersection must not broaden shared membership", e)
	}
	if e := s.setGroupEdge(owner, GroupEdge{root.ID, private.ID, "union"}, false); e != nil {
		t.Fatal(e)
	}
	if e := s.setGroupEdge(a, GroupEdge{root.ID, child.ID, "intersection"}, false); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if _, e := s.saveGroup(a, root); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if e := s.setGroupEdge(owner, GroupEdge{root.ID, sharedChild.ID, "intersection"}, false); e != nil {
		t.Fatal(e)
	}
	view, e := s.getGroup(owner, root.ID)
	if e != nil || view.Count != 1 {
		t.Fatal(view, e)
	}
	// Scope and group graph share no permission: removing a group's share
	// also removes its relation from an agent's view, not from the owner.
	child.ShareTag = ""
	child, e = s.saveGroup(owner, child)
	if e != nil {
		t.Fatal(e)
	}
	view, e = s.getGroup(a, root.ID)
	if e != nil || len(view.Children) != 1 || view.Children[0].ID != sharedChild.ID {
		t.Fatal(view, e)
	}
	stale := child
	stale.Revision--
	if _, e = s.saveGroup(owner, stale); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	// Separate per-tenant Store never sees the first tenant's graph.
	other, _ := newStore(t)
	if groups, e := other.listGroups(owner); e != nil || len(groups) != 0 {
		t.Fatal(groups, e)
	}
	if _, e := other.getGroup(owner, root.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
}

func TestGroupUpgradeNotesAndRemoval(t *testing.T) {
	files, e := wallDB.Migrations()
	if e != nil {
		t.Fatal(e)
	}
	entries, e := fs.ReadDir(files, ".")
	if e != nil {
		t.Fatal(e)
	}
	previous := fstest.MapFS{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") || name >= "00029_" {
			continue
		}
		data, e := fs.ReadFile(files, name)
		if e != nil {
			t.Fatal(e)
		}
		previous[name] = &fstest.MapFile{Data: data}
	}
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if e = migrateStoreWith(db, previous); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO collection_note_revisions(principal,label,revision,body,updated,author) VALUES('owner','project:sample',1,'Existing private note',1,'owner')"); e != nil {
		t.Fatal(e)
	}
	s, e := OpenStore(db)
	if e != nil {
		t.Fatal(e)
	}
	a, _ := agent(t, s, "scope", "agent:a")
	card, e := s.Put(owner, Put{Title: "Existing work", Tags: []string{"agent:a"}, Labels: []string{"project:sample"}})
	if e != nil {
		t.Fatal(e)
	}
	g, e := s.saveGroup(owner, CardGroup{Name: "Parent", Query: `=Label("project:sample")`, NoteLabel: "project:sample", ShareTag: "agent:a"})
	if e != nil {
		t.Fatal(e)
	}
	child, e := s.saveGroup(owner, CardGroup{Name: "Child", Query: `=Label("project:sample")`, ShareTag: "agent:a"})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.setGroupEdge(owner, GroupEdge{g.ID, child.ID, "union"}, false); e != nil {
		t.Fatal(e)
	}
	view, e := s.getGroup(a, g.ID)
	if e != nil || view.NoteLabel != "" {
		t.Fatal(view, e)
	}
	if _, e = s.updateCollectionNote(owner, CollectionNoteInput{Label: "project:sample", Body: "Shared note", ExpectedRevision: 1}, "agent:a", "", ""); e != nil {
		t.Fatal(e)
	}
	view, e = s.getGroup(a, g.ID)
	if e != nil || view.NoteLabel != "project:sample" {
		t.Fatal(view, e)
	}
	if e = s.deleteGroup(a, g.ID, g.Revision); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if e = s.deleteGroup(owner, g.ID, g.Revision+1); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if e = s.deleteGroup(owner, g.ID, g.Revision); e != nil {
		t.Fatal(e)
	}
	if _, e = s.getGroup(owner, g.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	view, e = s.getGroup(owner, child.ID)
	if e != nil || len(view.Parents) != 0 {
		t.Fatal(view, e)
	}
	if _, e = s.Get(owner, card.ID, 0, 10); e != nil {
		t.Fatal(e)
	}
	notes, e := s.collectionNotes(owner, "project:sample")
	if e != nil || len(notes) != 2 || notes[1].Body != "Existing private note" {
		t.Fatal(notes, e)
	}
	if e = s.Revoke(a.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.getGroup(a, child.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
}

func TestGroupBrowserAndMCP(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	_, agentToken := agent(t, s, "synthetic-agent", "agent:a")
	if _, e = s.Put(owner, Put{Title: "Example", Tags: []string{"agent:a"}, Labels: []string{"project:sample"}}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Put(owner, Put{Title: "Hidden card", Tags: []string{"agent:b"}, Labels: []string{"project:sample"}}); e != nil {
		t.Fatal(e)
	}
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	defer server.Close()
	request := func(method, path string, values url.Values, logged bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
		r.Header.Set("Origin", base)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if logged {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	form := url.Values{"csrf": {session.CSRF}, "revision": {"0"}, "name": {"Sample project"}, "kind": {"Project"}, "query": {`=Label("project:sample")`}, "share_tag": {"agent:a"}}
	if w := request("POST", "/groups", form, false); w.Code == 303 && strings.HasPrefix(w.Header().Get("Location"), "/groups/") {
		t.Fatal("unauthenticated write")
	}
	w := request("POST", "/groups", form, true)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	path := w.Header().Get("Location")
	if w = request("GET", path, nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), "2 matching cards") || !strings.Contains(w.Body.String(), "Open filtered queue") {
		t.Fatal(w.Code, w.Body.String())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, e := mcp.NewClient(&mcp.Implementation{Name: "synthetic", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{agentToken}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	result, e := client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_get_group", Arguments: map[string]any{"id": strings.TrimPrefix(path, "/groups/")}})
	if e != nil || result.IsError {
		t.Fatal(result, e)
	}
	raw, e := json.Marshal(result.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	var group GroupView
	if e = json.Unmarshal(raw, &group); e != nil || group.Count != 1 || group.ShareTag != "" || group.Link != base+path {
		t.Fatal(group, e)
	}
	result, e = client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_list_cards", Arguments: map[string]any{"status": "all", "search": group.EffectiveQuery}})
	if e != nil || result.IsError {
		t.Fatal(result, e)
	}
	raw, e = json.Marshal(result.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	var page Page
	if e = json.Unmarshal(raw, &page); e != nil || len(page.Cards) != 1 || page.Cards[0].Title != "Example" {
		t.Fatal(page, e)
	}
}
