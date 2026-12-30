package wall

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	wallDB "github.com/arran4/wall/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPrimaryTagMCPAndOwnerForm(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-owner-password"); e != nil {
		t.Fatal(e)
	}
	ownerToken, session, e := s.Login("synthetic-owner-password")
	if e != nil {
		t.Fatal(e)
	}
	a, token, e := s.AddAgent("Gemini", []string{"agent:gemini", "agent:gemini2"}, true)
	if e != nil {
		t.Fatal(e)
	}
	peer, _, e := s.AddAgent("Peer", []string{"agent:gemini2"}, true)
	if e != nil {
		t.Fatal(e)
	}
	other, _, e := s.AddAgent("Outside", []string{"agent:outside"}, true)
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
	ctx := context.Background()
	c, e := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	call := func(name string, args map[string]any, dst any) {
		t.Helper()
		r, e := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || r.IsError {
			t.Fatal(name, r, e)
		}
		b, e := json.Marshal(r.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(b, dst); e != nil {
			t.Fatal(e)
		}
	}
	reject := func(name string, args map[string]any) {
		t.Helper()
		r, e := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e == nil && !r.IsError {
			t.Fatal("accepted", name, args)
		}
	}
	identity := func() identityResult { var got identityResult; call("wall_identity", nil, &got); return got }
	if got := identity(); got.ID != a.ID || got.PrimaryTag != "" || !slices.Equal(got.AllowedTags, a.Tags) {
		t.Fatal(got)
	}
	args := map[string]any{"title": "new task", "initial_post": "Verified initial context", "external_id": "fixture", "next_actor": "assigned_agent"}
	reject("wall_upsert_card", args)
	path := "/agents/" + a.ID + "/primary-tag"
	submit := func(values url.Values, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, base+path, strings.NewReader(values.Encode()))
		r.Header.Set("Origin", base)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if auth {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: ownerToken})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	values := url.Values{"revision": {"1"}, "primary_tag": {"agent:gemini"}}
	if w := submit(values, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := submit(values, true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	values.Set("csrf", session.CSRF)
	values.Set("primary_tag", "agent:outside")
	if w := submit(values, true); w.Code != 200 || !strings.Contains(w.Body.String(), "currently granted exact access tag") {
		t.Fatal(w.Code, w.Body)
	}
	values.Set("primary_tag", "agent:gemini")
	if w := submit(values, true); w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	if w := submit(values, true); w.Code != 200 || !strings.Contains(w.Body.String(), "Refresh the agent revision") {
		t.Fatal(w.Code, w.Body)
	}
	if got := identity(); got.PrimaryTag != "agent:gemini" || got.ID != a.ID || !slices.Equal(got.AllowedTags, a.Tags) {
		t.Fatal(got)
	}
	var guidance Guidance
	call("wall_get_guidance", nil, &guidance)
	if guidance.PrimaryTag != "agent:gemini" {
		t.Fatal(guidance.PrimaryTag)
	}
	var first, retry, alt Card
	call("wall_upsert_card", args, &first)
	call("wall_upsert_card", args, &retry)
	if first.ID != retry.ID || first.Namespace != "agent:gemini" || !slices.Equal(first.Tags, []string{"agent:gemini"}) || first.Assignment == nil || first.Assignment.AgentID != a.ID {
		t.Fatal(first, retry)
	}
	args["namespace"] = "agent:gemini2"
	args["tags"] = []string{"agent:gemini2"}
	call("wall_upsert_card", args, &alt)
	if alt.ID == first.ID || alt.Namespace != "agent:gemini2" || alt.Assignment.AgentID != a.ID {
		t.Fatal(alt)
	}
	args["namespace"] = "agent:outside"
	args["tags"] = []string{"agent:outside"}
	reject("wall_upsert_card", args)
	delete(args, "namespace")
	args["external_id"] = "explicit-mismatch"
	args["tags"] = []string{"agent:gemini2"}
	reject("wall_upsert_card", args)
	for _, id := range []string{first.ID, alt.ID} {
		if _, e = s.Get(Principal{ID: other.ID}, id, 0, 10); !errors.Is(e, ErrNotFound) {
			t.Fatal(e)
		}
	}
	if _, e = s.Get(Principal{ID: peer.ID}, first.ID, 0, 10); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	if _, e = s.Get(Principal{ID: peer.ID}, alt.ID, 0, 10); e != nil {
		t.Fatal(e)
	}
	// A display-only rename and unrelated grant edit leave primary unchanged.
	if e = s.RenameAgent(a.ID, "Owner assigned name", 2); e != nil {
		t.Fatal(e)
	}
	if e = s.UpdateAgent(a.ID, "Owner assigned name", []string{"agent:gemini", "agent:gemini2", "agent:third"}, true, 3); e != nil {
		t.Fatal(e)
	}
	if got := identity(); got.PrimaryTag != "agent:gemini" || got.ID != a.ID || got.Name != "Owner assigned name" {
		t.Fatal(got)
	}
	// Whole-account access tag rename cascades primary, keeps immutable namespace
	// and original assignment principal, and preserves exact receipt identity.
	preview, e := s.PreviewAccessTagRename(owner, "agent:gemini", "agent:renamed")
	if e != nil || len(preview.Blockers) > 0 {
		t.Fatal(preview, e)
	}
	if e = s.RenameAccessTag(owner, "agent:gemini", "agent:renamed", preview.Snapshot); e != nil {
		t.Fatal(e)
	}
	if got := identity(); got.PrimaryTag != "agent:renamed" || got.ID != a.ID {
		t.Fatal(got)
	}
	args = map[string]any{"title": "new task", "initial_post": "Verified initial context", "external_id": "fixture", "next_actor": "assigned_agent"}
	call("wall_upsert_card", args, &retry)
	if retry.ID != first.ID || retry.Namespace != "agent:gemini" {
		t.Fatal(retry)
	}
	thread, e := s.Get(owner, first.ID, 0, 10)
	if e != nil || len(thread.Posts) != 1 || thread.Posts[0].Actor != a.ID || thread.Posts[0].Author != "Gemini" || thread.Card.Assignment.AgentID != a.ID {
		t.Fatal(thread, e)
	}
	// Removing the chosen grant leaves two remaining grants, no guess.
	if e = s.UpdateAgent(a.ID, "Owner assigned name", []string{"agent:gemini2", "agent:third"}, true, 5); e != nil {
		t.Fatal(e)
	}
	if got := identity(); got.PrimaryTag != "" {
		t.Fatal(got)
	}
	args["external_id"] = "after-removal"
	reject("wall_upsert_card", args)
	args["namespace"] = "agent:gemini"
	args["tags"] = []string{"agent:gemini"}
	reject("wall_upsert_card", args)
	if e = s.UpdateAgent(a.ID, "Owner assigned name", []string{"agent:gemini2"}, true, 6); e != nil {
		t.Fatal(e)
	}
	if got := identity(); got.PrimaryTag != "agent:gemini2" {
		t.Fatal(got)
	}
	if e = s.Revoke(a.ID); e != nil {
		t.Fatal(e)
	}
	reject("wall_identity", nil)
	if e = s.SetAgentPrimaryTag(a.ID, "agent:gemini2", 8); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
}

func TestAgentPrimaryTagMigrationAndTenantIsolation(t *testing.T) {
	files, e := wallDB.Migrations()
	if e != nil {
		t.Fatal(e)
	}
	entries, e := fs.ReadDir(files, ".")
	if e != nil {
		t.Fatal(e)
	}
	old := fstest.MapFS{}
	for _, entry := range entries {
		n := entry.Name()
		if strings.HasSuffix(n, ".sql") && n < "00033_" {
			b, e := fs.ReadFile(files, n)
			if e != nil {
				t.Fatal(e)
			}
			old[n] = &fstest.MapFile{Data: b}
		}
	}
	db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "wall.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if e = migrateStoreWith(db, old); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO agents(id,name,token_hash) VALUES('historic','Historic','hash'); INSERT INTO agent_tags VALUES('historic','agent:a'),('historic','agent:b')"); e != nil {
		t.Fatal(e)
	}
	s, e := OpenStore(db)
	if e != nil {
		t.Fatal(e)
	}
	p := Principal{ID: "historic"}
	tags, e := s.grants(p)
	if e != nil {
		t.Fatal(e)
	}
	if primary, e := agentPrimaryTag(s.db, p, tags); e != nil || primary != "" {
		t.Fatal(primary, e)
	}
	if e = s.SetAgentPrimaryTag(p.ID, "agent:a", 1); e != nil {
		t.Fatal(e)
	}
	other, _ := newStore(t)
	if _, e = other.db.Exec("INSERT INTO agents(id,name,token_hash) VALUES('historic','Other tenant','hash'); INSERT INTO agent_tags VALUES('historic','agent:a'),('historic','agent:b')"); e != nil {
		t.Fatal(e)
	}
	if primary, e := agentPrimaryTag(other.db, p, tags); e != nil || primary != "" {
		t.Fatal(primary, e)
	}
	if _, e = s.db.Exec("INSERT INTO agent_primary_tags(agent_id,tag) VALUES('historic','agent:outside') ON CONFLICT(agent_id) DO UPDATE SET tag=excluded.tag"); e == nil {
		t.Fatal("FK permitted ungranted preference")
	}
	if primary, e := agentPrimaryTag(s.db, p, tags); e != nil || primary != "agent:a" {
		t.Fatal(primary, e)
	}
	if e = s.SetAgentPrimaryTag(p.ID, "", 2); e != nil {
		t.Fatal(e)
	}
	if primary, e := agentPrimaryTag(s.db, p, tags); e != nil || primary != "" {
		t.Fatal(primary, e)
	}
}

func TestOAuthPrimaryTagIdentityAndDefaultCreation(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-owner-password"); e != nil {
		t.Fatal(e)
	}
	for _, tag := range []string{"agent:gemini", "agent:gemini2"} {
		if _, e := s.Put(owner, Put{Title: "existing scope", Tags: []string{tag}}); e != nil {
			t.Fatal(e)
		}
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
	redirect := "https://oauth-redirect.googleusercontent.com/r/synthetic"
	resource := base + "/mcp"
	registration, e := s.oauthRegister("Google", []string{redirect}, "gemini", "none", "")
	if e != nil {
		t.Fatal(e)
	}
	verifier := strings.Repeat("v", 43)
	request, e := s.oauthRequest(oauthRequest{Client: registration, Name: "Google", Redirect: redirect, Challenge: pkce(verifier), Resource: resource, Scope: oauthScope})
	if e != nil {
		t.Fatal(e)
	}
	_, code, e := s.oauthConsent(request, []string{"agent:gemini", "agent:gemini2"}, "", false, true, false)
	if e != nil {
		t.Fatal(e)
	}
	tokens, e := s.exchangeOAuth(code, registration, redirect, verifier, resource)
	if e != nil {
		t.Fatal(e)
	}
	p, write, e := s.authenticateOAuth(tokens.Access, resource)
	if e != nil || !write {
		t.Fatal(e)
	}
	if e = s.SetAgentPrimaryTag(p.ID, "agent:gemini", 1); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	client, e := mcp.NewClient(&mcp.Implementation{Name: "gemini-fixture", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: resource, HTTPClient: &http.Client{Transport: bearerTransport{tokens.Access}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	call := func(name string, args map[string]any, dst any) {
		t.Helper()
		r, e := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || r.IsError {
			t.Fatal(name, r, e)
		}
		b, e := json.Marshal(r.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(b, dst); e != nil {
			t.Fatal(e)
		}
	}
	var identity identityResult
	call("wall_identity", nil, &identity)
	if identity.ID != p.ID || identity.PrimaryTag != "agent:gemini" || !slices.Equal(identity.AllowedTags, []string{"agent:gemini", "agent:gemini2"}) {
		t.Fatal(identity)
	}
	var card Card
	call("wall_upsert_card", map[string]any{"title": "OAuth default", "initial_post": "OAuth card context", "external_id": "oauth-default", "next_actor": "assigned_agent"}, &card)
	if card.Namespace != "agent:gemini" || card.Assignment == nil || card.Assignment.AgentID != p.ID {
		t.Fatal(card)
	}
	if e = s.UpdateAgent(p.ID, "Gemini", []string{"agent:gemini2"}, false, 2); e != nil {
		t.Fatal(e)
	}
	call("wall_identity", nil, &identity)
	if identity.ID != p.ID || identity.PrimaryTag != "agent:gemini2" || !slices.Equal(identity.AllowedTags, []string{"agent:gemini2"}) {
		t.Fatal(identity)
	}
	if r, e := client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_get_card", Arguments: map[string]any{"id": card.ID}}); e == nil && !r.IsError {
		t.Fatal("removed grant retained card access")
	}
}
