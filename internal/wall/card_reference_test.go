package wall

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	wallDB "github.com/arran4/wall/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCardReferenceScopeRevisionAndSearch(t *testing.T) {
	s, now := newStore(t)
	a, _ := agent(t, s, "alpha", "scope:a")
	b, _ := agent(t, s, "beta", "scope:b")
	c, e := s.Put(owner, Put{Title: "Fixture", Tags: []string{"scope:a"}})
	if e != nil {
		t.Fatal(e)
	}
	post, e := s.Append(owner, c.ID, "A retained discussion", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	before, e := s.Get(a, c.ID, 0, 20)
	if e != nil || before.Reference.Revision != 0 || !before.Card.Unread {
		t.Fatal(before, e)
	}
	zero := int64(0)
	description, body := "Supplier summary needle-one", "# shared old-marker"
	in := CardReferenceInput{ID: c.ID, ExpectedRevision: &zero, Description: &description, Body: &body, EventID: "reference-1"}
	if _, e = s.UpdateCardReference(b, in); !errors.Is(e, ErrNotFound) {
		t.Fatal("out of scope write", e)
	}
	if _, e = s.ReferenceHistory(b, CardReferenceHistoryFilter{ID: c.ID}); !errors.Is(e, ErrNotFound) {
		t.Fatal("out of scope history", e)
	}
	if _, e = s.db.Exec("UPDATE agents SET can_write=0 WHERE id=?", a.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.UpdateCardReference(a, in); !errors.Is(e, ErrScope) {
		t.Fatal("read-only write", e)
	}
	if _, e = s.db.Exec("UPDATE agents SET can_write=1 WHERE id=?", a.ID); e != nil {
		t.Fatal(e)
	}
	*now = now.Add(time.Minute)
	first, e := s.UpdateCardReference(a, in)
	if e != nil || first.Revision != 1 || first.CardRevision != before.Card.Revision+1 {
		t.Fatal(first, e)
	}
	if replay, e := s.UpdateCardReference(a, in); e != nil || replay != first {
		t.Fatal("retry", replay, e)
	}
	modified := "different"
	reuse := in
	reuse.Body = &modified
	if _, e = s.UpdateCardReference(a, reuse); !errors.Is(e, ErrConflict) {
		t.Fatal("changed retry", e)
	}
	stale := in
	stale.EventID = "new-stale"
	if _, e = s.UpdateCardReference(a, stale); !errors.Is(e, ErrConflict) {
		t.Fatal("stale edit", e)
	}
	newBody := "## current-marker"
	one := int64(1)
	second, e := s.UpdateCardReference(owner, CardReferenceInput{ID: c.ID, ExpectedRevision: &one, Body: &newBody})
	if e != nil || second.Revision != 2 {
		t.Fatal(second, e)
	}
	thread, e := s.Get(a, c.ID, 0, 20)
	if e != nil || thread.Reference.Body != newBody || thread.Card.Description != description || thread.Card.ReferenceRevision != 2 || thread.Card.Status != before.Card.Status || thread.Card.Unread != before.Card.Unread || thread.Card.NextActor != before.Card.NextActor || len(thread.Posts) != 1 || thread.Posts[0].ID != post.ID || thread.Posts[0].Done != before.Posts[0].Done {
		t.Fatal(thread, e)
	}
	for _, tc := range []struct {
		p     Principal
		query string
		count int
	}{{a, "needle-one", 1}, {a, "=Text(current-marker)", 1}, {a, "old-marker", 0}, {b, "needle-one", 0}, {b, "current-marker", 0}} {
		page, e := s.List(tc.p, Filter{Status: "all", Search: tc.query})
		if e != nil || len(page.Cards) != tc.count {
			t.Fatal(tc, page, e)
		}
	}
	h, e := s.ReferenceHistory(a, CardReferenceHistoryFilter{ID: c.ID, Limit: 1})
	if e != nil || len(h.Revisions) != 1 || h.Revisions[0].Revision != 2 || h.NextBeforeRevision != 2 {
		t.Fatal(h, e)
	}
	h, e = s.ReferenceHistory(a, CardReferenceHistoryFilter{ID: c.ID, BeforeRevision: 2})
	if e != nil || len(h.Revisions) != 1 || h.Revisions[0].Body != body || h.Revisions[0].Actor != a.ID {
		t.Fatal(h, e)
	}
	child, e := s.Fork(owner, Fork{ID: c.ID, Title: "Independent child", RequestID: "reference-child"})
	if e != nil {
		t.Fatal(e)
	}
	childThread, e := s.Get(a, child.ID, 0, 20)
	if e != nil || childThread.Reference.Revision != 0 || childThread.Card.Description != "" {
		t.Fatal(childThread, e)
	}
	two := int64(2)
	noOp, e := s.UpdateCardReference(a, CardReferenceInput{ID: c.ID, ExpectedRevision: &two, Body: &newBody, EventID: "no-op"})
	if e != nil || noOp.Revision != 2 || noOp.CardRevision != thread.Card.Revision {
		t.Fatal("no-op changed state", noOp, e)
	}
	empty := ""
	cleared, e := s.UpdateCardReference(a, CardReferenceInput{ID: c.ID, ExpectedRevision: &two, Body: &empty, EventID: "clear"})
	if e != nil || cleared.Revision != 3 {
		t.Fatal("clear failed", cleared, e)
	}
	current, e := s.Get(owner, c.ID, 0, 1)
	if e != nil || current.Reference.Body != "" || current.Card.Description != description || current.Reference.Revision != 3 {
		t.Fatal(current, e)
	}
	if e = s.Revoke(a.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.UpdateCardReference(a, in); !errors.Is(e, ErrNotFound) {
		t.Fatal("revoked replay", e)
	}
}

func TestCardReferenceBrowserAndMCP(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-browser-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-browser-password")
	if e != nil {
		t.Fatal(e)
	}
	_, agentToken := agent(t, s, "alpha", "scope:a")
	c, e := s.Put(owner, Put{Title: "Reference fixture", Tags: []string{"scope:a"}})
	if e != nil {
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
	request := func(method, path string, form url.Values, origin, csrfCookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, base+path, strings.NewReader(form.Encode()))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if csrfCookie != "" {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: csrfCookie})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	path := "/cards/" + c.ID + "/reference"
	commentsPath := "/cards/" + c.ID
	if w := request("GET", commentsPath, nil, base, token); w.Code != 200 || !strings.Contains(w.Body.String(), "Long Card Description") || !strings.Contains(w.Body.String(), "Add long description") || !strings.Contains(w.Body.String(), `data-wall-frame="thread"`) || strings.Count(w.Body.String(), `data-wall-frame="card-reference"`) != 1 {
		t.Fatal("empty Long Card Description missing from Comments", w.Code)
	}
	form := url.Values{"csrf": {session.CSRF}, "expected_revision": {"0"}, "description": {"Visible description"}, "body": {"# Working note\n<script>unsafe()</script>\n![remote](https://example.test/tracker.png)"}}
	if w := request("POST", path, form, "http://untrusted.test", token); w.Code != 403 {
		t.Fatal("cross origin", w.Code)
	}
	if w := request("POST", path, form, base, ""); w.Code != 401 {
		t.Fatal("unauthenticated", w.Code)
	}
	if w := request("POST", path, form, base, token); w.Code != 303 || !strings.Contains(w.Header().Get("Location"), "?tab=reference") {
		t.Fatal(w.Code, w.Header().Get("Location"), w.Body.String())
	}
	if w := request("POST", path, form, base, token); w.Code != 409 {
		t.Fatal("stale browser edit", w.Code)
	}
	w := request("GET", cardReferenceURL(c.ID), nil, base, token)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "<h1>Working note</h1>") || !strings.Contains(w.Body.String(), "Visible description") || strings.Contains(w.Body.String(), "<script>unsafe()") || strings.Contains(w.Body.String(), `src="https://example.test/tracker.png"`) {
		t.Fatal("unsafe or missing rendering", w.Code)
	}
	if w := request("GET", commentsPath, nil, base, token); w.Code != 200 || !strings.Contains(w.Body.String(), "<h1>Working note</h1>") || !strings.Contains(w.Body.String(), "Edit long description") || strings.Contains(w.Body.String(), `src="https://example.test/tracker.png"`) {
		t.Fatal("current description missing or unsafe on Comments", w.Code)
	}
	badView := url.Values{"csrf": {session.CSRF}, "expected_revision": {"1"}, "description_view": {"https://example.test/"}, "body": {"Invalid return view"}}
	if w := request("POST", path, badView, base, token); w.Code != 400 {
		t.Fatal("invalid description return view accepted", w.Code)
	}
	inline := url.Values{"csrf": {session.CSRF}, "expected_revision": {"1"}, "description_view": {"discussion"}, "description_after": {"3"}, "body": {"Updated from Comments"}}
	if w := request("POST", path, inline, base, token); w.Code != 303 || w.Header().Get("Location") != commentsPath+"?after=3" {
		t.Fatal("description edit did not return to Comments", w.Code, w.Header().Get("Location"))
	}
	if w := request("GET", cardReferenceURL(c.ID), nil, base, token); w.Code != 200 || !strings.Contains(w.Body.String(), "Updated from Comments") || !strings.Contains(w.Body.String(), "Visible description") {
		t.Fatal("shared description edit did not propagate", w.Code)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, e := mcp.NewClient(&mcp.Implementation{Name: "synthetic", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{agentToken}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	call := func(name string, args map[string]any) *mcp.CallToolResult {
		r, e := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || r.IsError {
			t.Fatal(name, r, e)
		}
		return r
	}
	call("wall_update_card_reference", map[string]any{"id": c.ID, "expected_revision": 2, "body": "MCP replacement", "event_id": "mcp-1"})
	r := call("wall_get_card", map[string]any{"id": c.ID})
	data, e := json.Marshal(r.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	var thread Thread
	if e = json.Unmarshal(data, &thread); e != nil || thread.Reference.Body != "MCP replacement" || thread.Card.Description != "Visible description" || thread.Reference.Revision != 3 {
		t.Fatal(thread, e)
	}
	call("wall_list_card_reference_revisions", map[string]any{"id": c.ID, "limit": 1})
}

func TestCardReferenceMigrationPreservesReceipts(t *testing.T) {
	files, e := wallDB.Migrations()
	if e != nil {
		t.Fatal(e)
	}
	entries, e := fs.ReadDir(files, ".")
	if e != nil {
		t.Fatal(e)
	}
	older := fstest.MapFS{}
	for _, entry := range entries {
		if entry.IsDir() || entry.Name() >= "00027_" {
			continue
		}
		data, e := fs.ReadFile(files, entry.Name())
		if e != nil {
			t.Fatal(e)
		}
		older[entry.Name()] = &fstest.MapFile{Data: data}
	}
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	if e = migrateStoreWith(db, older); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO cards(id,title,status,namespace,external_id,created,updated) VALUES('old','Existing card','inbox','','',1,1); INSERT INTO mutation_receipts(actor,card_id,operation,event_id,digest,response) VALUES('owner','old','update','preserve','digest',x'010203')`); e != nil {
		t.Fatal(e)
	}
	if e = migrateStoreWith(db, files); e != nil {
		t.Fatal(e)
	}
	var response []byte
	if e = db.QueryRow("SELECT response FROM mutation_receipts WHERE event_id='preserve'").Scan(&response); e != nil || !bytes.Equal(response, []byte{1, 2, 3}) {
		t.Fatal(response, e)
	}
	if _, e = db.Exec("INSERT INTO mutation_receipts(actor,card_id,operation,event_id,digest,response) VALUES('owner','old','card_reference','new','digest',x'02')"); e != nil {
		t.Fatal(e)
	}
	if e = migrateStoreWith(db, files); e != nil {
		t.Fatal("reopen", e)
	}
	if e = migrateStoreWith(db, older); e == nil {
		t.Fatal("older application accepted migrated reference history")
	}
	var count int
	if e = db.QueryRow("SELECT count(*) FROM mutation_receipts").Scan(&count); e != nil || count != 2 {
		t.Fatal(count, e)
	}
}

func TestCardReferenceTenantProtocolIsolation(t *testing.T) {
	s1, _ := newStore(t)
	s2, _ := newStore(t)
	for i, s := range []*Store{s1, s2} {
		if e := s.BootstrapAccount([]string{"alice", "bob"}[i], "synthetic-password-123"); e != nil {
			t.Fatal(e)
		}
	}
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	key := strings.Repeat("c", 32)
	a1, e := NewApp(s1, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	a2, e := NewApp(s2, Config{BaseURL: base, TenantID: key})
	if e != nil {
		t.Fatal(e)
	}
	b, e := newTenantBoundary(a1, map[string]*App{key: a2})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/t/") {
			b.serveProtocol(w, r)
			return
		}
		a1.Handler().ServeHTTP(w, r)
	})
	server.Start()
	defer server.Close()
	c1 := relationPut(t, s1, "First", "inbox", "project:shared-word")
	c2 := relationPut(t, s2, "Second", "inbox", "project:shared-word")
	p1, tok1 := agent(t, s1, "same name", "project:shared-word")
	_, tok2 := agent(t, s2, "same name", "project:shared-word")
	zero := int64(0)
	one, two := "first tenant unique reference", "second tenant unique reference"
	if _, e = s1.UpdateCardReference(owner, CardReferenceInput{ID: c1.ID, ExpectedRevision: &zero, Body: &one}); e != nil {
		t.Fatal(e)
	}
	if _, e = s2.UpdateCardReference(owner, CardReferenceInput{ID: c2.ID, ExpectedRevision: &zero, Body: &two}); e != nil {
		t.Fatal(e)
	}
	if _, e = s1.db.Exec("UPDATE agents SET can_write=0 WHERE id=?", p1.ID); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, tc := range []struct {
		path, token, own, other, secret string
		readonly                        bool
	}{{"/mcp", tok1, c1.ID, c2.ID, one, true}, {"/t/" + key + "/mcp", tok2, c2.ID, c1.ID, two, false}} {
		cl, e := mcp.NewClient(&mcp.Implementation{Name: "synthetic", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + tc.path, HTTPClient: &http.Client{Transport: bearerTransport{tc.token}}, DisableStandaloneSSE: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		defer cl.Close()
		tools, e := cl.ListTools(ctx, nil)
		if e != nil {
			t.Fatal(e)
		}
		hasWrite := false
		for _, tool := range tools.Tools {
			if tool.Name == "wall_update_card_reference" {
				hasWrite = true
			}
		}
		if hasWrite == tc.readonly {
			t.Fatal("wrong write discovery", tc.readonly, hasWrite)
		}
		get, e := cl.CallTool(ctx, &mcp.CallToolParams{Name: "wall_get_card", Arguments: map[string]any{"id": tc.own}})
		if e != nil || get.IsError {
			t.Fatal("own card", e)
		}
		encoded, _ := json.Marshal(get.StructuredContent)
		if !strings.Contains(string(encoded), tc.secret) {
			t.Fatal("missing own reference")
		}
		for _, method := range []string{"wall_get_card", "wall_list_card_reference_revisions", "wall_update_card_reference"} {
			args := map[string]any{"id": tc.other}
			if method == "wall_update_card_reference" {
				args["expected_revision"] = 1
				args["body"] = "cross tenant attempt"
				args["event_id"] = "cross-tenant"
			}
			got, e := cl.CallTool(ctx, &mcp.CallToolParams{Name: method, Arguments: args})
			if e == nil && !got.IsError {
				t.Fatal("cross tenant", method)
			}
		}
	}
}
