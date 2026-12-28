package wall

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestGuidanceRevisionsSharingAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wall.db")
	open := func() *Store {
		db, e := sql.Open("sqlite", path)
		if e != nil {
			t.Fatal(e)
		}
		s, e := OpenStore(db)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	s := open()
	p, _ := agent(t, s, "synthetic", "project:example")
	baseline, e := s.GetGuidance(p)
	if e != nil || baseline.Owner != nil || baseline.EffectiveRevision != defaultGuidanceVersion || baseline.Defaults == "" || !reflect.DeepEqual(baseline.AllowedTags, []string{"project:example"}) {
		t.Fatal(baseline, e)
	}
	if _, e = s.SetGuidance(p, "", "not owner", true); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	draft, e := s.SetGuidance(owner, "", "private synthetic draft", false)
	if e != nil || draft.ID == "" || draft.Author != "owner" || draft.Created == 0 {
		t.Fatal(draft, e)
	}
	if g, e := s.GetGuidance(p); e != nil || !reflect.DeepEqual(g, baseline) {
		t.Fatal("unshared existence or revision leaked", g, e)
	}
	if _, e = s.SetGuidance(owner, "", "stale edit", true); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	shared, e := s.SetGuidance(owner, draft.ID, "Shared synthetic conventions", true)
	if e != nil || shared.ID == draft.ID {
		t.Fatal(shared, e)
	}
	if same, e := s.SetGuidance(owner, shared.ID, shared.Body, true); e != nil || same != shared {
		t.Fatal("no-op revision", same, e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s = open()
	defer s.Close()
	g, e := s.GetGuidance(p)
	if e != nil || g.Owner == nil || *g.Owner != shared || g.EffectiveRevision != defaultGuidanceVersion+":"+shared.ID || g.Defaults != baseline.Defaults {
		t.Fatal(g, e)
	}
	hidden, e := s.SetGuidance(owner, shared.ID, shared.Body, false)
	if e != nil || hidden.ID == shared.ID {
		t.Fatal(hidden, e)
	}
	g, e = s.GetGuidance(p)
	if e != nil || !reflect.DeepEqual(g, baseline) {
		t.Fatal("unshared revision leaked", g, e)
	}
	var n int
	if e = s.db.QueryRow("SELECT count(*) FROM guidance_revisions").Scan(&n); e != nil || n != 3 {
		t.Fatal(n, e)
	}
	if e = s.Revoke(p.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.GetGuidance(p); !errors.Is(e, ErrScope) {
		t.Fatal("revoked principal", e)
	}
}

func TestGuidanceOwnerFormsAndMCP(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	cookie, session, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	_, token := agent(t, s, "synthetic", "project:example")
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	defer server.Close()
	form := func(v url.Values, origin string, auth bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/guidance", strings.NewReader(v.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		if auth {
			req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, req)
		return w
	}
	v := url.Values{"csrf": {session.CSRF}, "body": {"Private <script>synthetic</script>"}}
	if w := form(v, base, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := form(v, "https://example.com", true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	v.Set("csrf", "bad")
	if w := form(v, base, true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	v.Set("csrf", session.CSRF)
	if w := form(v, base, true); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	req := httptest.NewRequest(http.MethodGet, "/guidance", nil)
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	body := w.Body.String()
	for _, needle := range []string{"<details><summary>Built-in basics", "Owner only; not included", "&lt;script&gt;synthetic&lt;/script&gt;", "Share these additions"} {
		if w.Code != 200 || !strings.Contains(body, needle) {
			t.Fatal(w.Code, needle)
		}
	}
	if strings.Contains(body, "<script>synthetic</script>") {
		t.Fatal("unescaped owner addition")
	}
	if w := form(v, base, true); w.Code != 409 {
		t.Fatal("stale form", w.Code)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mc := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	client, e := mc.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	get := func() Guidance {
		r, e := client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_get_guidance", Arguments: map[string]any{}})
		if e != nil || r.IsError {
			t.Fatal(r, e)
		}
		b, e := json.Marshal(r.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		var g Guidance
		if e = json.Unmarshal(b, &g); e != nil {
			t.Fatal(e)
		}
		return g
	}
	if g := get(); g.Owner != nil || g.EffectiveRevision != defaultGuidanceVersion {
		t.Fatal(g)
	}
	current, e := s.GetGuidance(owner)
	if e != nil || current.Owner == nil {
		t.Fatal(current, e)
	}
	v.Set("expected_revision", current.Owner.ID)
	v.Set("body", "Shared synthetic guidance")
	v.Set("shared", "1")
	if w := form(v, base, true); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if g := get(); g.Owner == nil || g.Owner.Body != "Shared synthetic guidance" || len(g.Capabilities) == 0 || g.AppVersion == "" || g.EffectiveRevision == defaultGuidanceVersion || !reflect.DeepEqual(g.AllowedTags, []string{"project:example"}) {
		t.Fatal(g)
	}
}

func TestGuidanceV5MigrationKeepsCardWorkflowAndChangeFeed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v5.db")
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	for _, ddl := range []string{schema, schemaV2, schemaV3, schemaV4, schemaV5} {
		if _, e = db.Exec(ddl); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = db.Exec("INSERT INTO change_cursor_key(id,secret) VALUES(1,randomblob(32)); INSERT INTO cards(id,title,status,link,namespace,external_id,created,updated) VALUES('existing','Existing card','blocked','','','',1,1); INSERT INTO tags VALUES('existing','project:alpha'); INSERT INTO card_labels VALUES('existing','checks:waiting'); INSERT INTO card_changes(card_id,kind) VALUES('existing','card_created')"); e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	db, e = sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	s, e := OpenStore(db)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	c, e := s.Get(owner, "existing", 0, 10)
	if e != nil || c.Card.Status != "blocked" || !reflect.DeepEqual(c.Card.Tags, []string{"project:alpha"}) || !reflect.DeepEqual(c.Card.Labels, []string{"checks:waiting"}) {
		t.Fatal(c, e)
	}
	before, e := s.ListChanges(owner, ChangeFilter{})
	if e != nil || len(before.Changes) != 1 {
		t.Fatal(before, e)
	}
	if _, e = s.SetGuidance(owner, "", "Synthetic guidance", true); e != nil {
		t.Fatal(e)
	}
	after, e := s.ListChanges(owner, ChangeFilter{Cursor: before.NextCursor})
	if e != nil || len(after.Changes) != 0 {
		t.Fatal("guidance leaked into card feed", after, e)
	}
	var revision int
	if e = db.QueryRow("PRAGMA user_version").Scan(&revision); e != nil || revision != 7 {
		t.Fatal(revision, e)
	}
}
