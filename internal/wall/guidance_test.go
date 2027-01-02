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
	"golang.org/x/net/html"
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
	legacy, e := s.SetGuidance(owner, "", "Private <script>synthetic</script>", false)
	if e != nil {
		t.Fatal(e)
	}
	v := url.Values{"csrf": {session.CSRF}, "expected_revision": {legacy.ID}, "body": {legacy.Body}}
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
	if w := form(v, base, true); w.Code != 409 {
		t.Fatal("legacy private draft must not publish without explicit review", w.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/guidance", nil)
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	body := w.Body.String()
	for _, needle := range []string{"<details open><summary>Effective text", "Owner only; not included", "&lt;script&gt;synthetic&lt;/script&gt;", "I have reviewed the content"} {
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
	if g := get(); g.Owner != nil || g.EffectiveRevision != defaultGuidanceVersion || g.DefaultVersion != "wall-basics-v22" {
		t.Fatal(g)
	} else {
		for _, phrase := range []string{"general project and task tracking", "project:<human-readable-id>", "repo:owner/repository", "flexible conventions, not fixed types", "indefinite manual parking", "Never invent a wake date", "Abandoned means the owner intentionally stops", "never terminalize a transient error", "simple ungrouped tasks need no project label", "Keep agent-only work and internal notes out of the owner's actionable inbox", "normal prose", "owner_attention=true", "meaningful task-related owner input arrives outside Wall", "Every time you revisit", "sudo -v", "exact machine/host, repository", "self-contained, copy-pasteable verification", "observed independent evidence", "one concrete question", "Do not mark it completed from the failed attempt", "short bold callout", "**Decision needed:**", "No action required", "what comes next", "decision for a choice", "Bold prose and comment labels alone do not create, route or resolve actions", "must not be mistaken for owner tasks"} {
			if !strings.Contains(g.Defaults, phrase) {
				t.Fatalf("live guidance missing %q", phrase)
			}
		}
	}
	current, e := s.GetGuidance(owner)
	if e != nil || current.Owner == nil {
		t.Fatal(current, e)
	}
	v.Set("expected_revision", current.Owner.ID)
	v.Set("body", "Shared synthetic guidance")
	v.Set("publish_legacy", "1")
	if w := form(v, base, true); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if g := get(); g.Owner == nil || g.Owner.Body != "Shared synthetic guidance" || len(g.Capabilities) == 0 || g.AppVersion == "" || g.EffectiveRevision == defaultGuidanceVersion || !reflect.DeepEqual(g.AllowedTags, []string{"project:example"}) {
		t.Fatal(g)
	}
	g := get()
	args := map[string]any{"event_id": "mcp-guidance", "expected_revision": g.EffectiveRevision, "operation": "append", "body": "<script>agent-text</script>", "reason": "A useful convention"}
	result, e := client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_propose_guidance", Arguments: args})
	if e != nil || result.IsError {
		t.Fatal(result, e)
	}
	b, e := json.Marshal(result.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	var receipt GuidanceProposalReceipt
	if e = json.Unmarshal(b, &receipt); e != nil || receipt.Status != "pending" {
		t.Fatal(receipt, e)
	}
	if got := get(); got.EffectiveRevision != g.EffectiveRevision {
		t.Fatal("MCP suggestion edited guidance", got)
	}
	req = httptest.NewRequest(http.MethodGet, "/guidance", nil)
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	w = httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "&lt;script&gt;agent-text&lt;/script&gt;") || strings.Contains(w.Body.String(), "<script>agent-text</script>") {
		t.Fatal("unsafe preview", w.Code)
	}
	decision := url.Values{"csrf": {session.CSRF}, "proposal_id": {receipt.ID}, "decision": {"approved"}}
	if w := form(decision, base, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := form(decision, base, true); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if got := get(); got.Owner == nil || got.Owner.Body != g.Owner.Body+"\n\n<script>agent-text</script>" {
		t.Fatal(got)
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
	if e = db.QueryRow("PRAGMA user_version").Scan(&revision); e != nil || revision != gooseBaselineVersion {
		t.Fatal(revision, e)
	}
}

func TestGuidanceProposalLifecycle(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "proposer", "project:a")
	other, _ := agent(t, s, "other", "project:b")
	g, e := s.GetGuidance(p)
	if e != nil {
		t.Fatal(e)
	}
	in := GuidanceProposalInput{"evt-1", g.EffectiveRevision, "append", "Shared conventions", "Explain a convention"}
	receipt, e := s.ProposeGuidance(p, in)
	if e != nil || receipt.Status != "pending" || receipt.ID == "" {
		t.Fatal(receipt, e)
	}
	if retry, e := s.ProposeGuidance(p, in); e != nil || retry != receipt {
		t.Fatal(retry, e)
	}
	changed := in
	changed.Body = "different"
	if _, e := s.ProposeGuidance(p, changed); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if _, e = s.GuidanceProposals(other); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if e = s.DecideGuidanceProposal(other, receipt.ID, "approved"); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if g, e = s.GetGuidance(other); e != nil || g.Owner != nil {
		t.Fatal("pending proposal leaked", g, e)
	}
	stale := in
	stale.EventID = "evt-2"
	stale.Body = "Another suggestion"
	staleReceipt, e := s.ProposeGuidance(other, stale)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.DecideGuidanceProposal(owner, receipt.ID, "approved"); e != nil {
		t.Fatal(e)
	}
	if e = s.DecideGuidanceProposal(owner, receipt.ID, "approved"); e != nil {
		t.Fatal("approval retry", e)
	}
	if e = s.DecideGuidanceProposal(owner, receipt.ID, "dismissed"); !errors.Is(e, ErrConflict) {
		t.Fatal("conflicting decision", e)
	}
	if e = s.DecideGuidanceProposal(owner, staleReceipt.ID, "approved"); !errors.Is(e, ErrConflict) {
		t.Fatal("stale approval", e)
	}
	if e = s.DecideGuidanceProposal(owner, staleReceipt.ID, "dismissed"); e != nil {
		t.Fatal(e)
	}
	g, e = s.GetGuidance(other)
	if e != nil || g.Owner == nil || g.Owner.Body != in.Body || !g.Owner.Shared {
		t.Fatal(g, e)
	}
	amend := GuidanceProposalInput{"evt-3", g.EffectiveRevision, "amend", "Replacement", "Correct a convention"}
	amendReceipt, e := s.ProposeGuidance(p, amend)
	if e != nil {
		t.Fatal(e)
	}
	proposals, e := s.GuidanceProposals(owner)
	if e != nil || len(proposals) != 3 || proposals[0].ID != amendReceipt.ID ||
		!reflect.DeepEqual(proposals[0].Diff(), []GuidanceDiffLine{{"-", in.Body}, {"+", amend.Body}}) {
		t.Fatal(proposals, e)
	}
	if e = s.DecideGuidanceProposal(owner, amendReceipt.ID, "approved"); e != nil {
		t.Fatal(e)
	}
	retry, e := s.ProposeGuidance(p, amend)
	if e != nil || retry.ID != amendReceipt.ID || retry.Status != "approved" {
		t.Fatal(retry, e)
	}
	g, e = s.GetGuidance(other)
	if e != nil || g.Owner == nil || g.Owner.Body != amend.Body {
		t.Fatal(g, e)
	}
	revoked := GuidanceProposalInput{"evt-4", g.EffectiveRevision, "append", "Extra", "Explain extra"}
	revokedReceipt, e := s.ProposeGuidance(p, revoked)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Revoke(p.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.DecideGuidanceProposal(owner, revokedReceipt.ID, "approved"); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if _, e = s.ProposeGuidance(p, revoked); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
}

func TestGuidanceProposalPreservesLegacyPrivateText(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "proposer", "project:a")
	private, e := s.SetGuidance(owner, "", "Private installation note", false)
	if e != nil {
		t.Fatal(e)
	}
	receipt, e := s.ProposeGuidance(p, GuidanceProposalInput{"evt-1", defaultGuidanceVersion, "append", "Public suggestion", "Improve guidance"})
	if e != nil {
		t.Fatal(e)
	}
	proposals, e := s.GuidanceProposals(owner)
	if e != nil || len(proposals) != 1 || proposals[0].BaseBody != "" || !proposals[0].Stale {
		t.Fatal(proposals, e)
	}
	if e = s.DecideGuidanceProposal(owner, receipt.ID, "approved"); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	g, e := s.GetGuidance(owner)
	if e != nil || g.Owner == nil || *g.Owner != private {
		t.Fatal(g, e)
	}
	g, e = s.GetGuidance(p)
	if e != nil || g.Owner != nil {
		t.Fatal("legacy private guidance leaked", g, e)
	}
}

func TestEffectiveGuidanceLiteralCopyBlock(t *testing.T) {
	s, _ := newStore(t)
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true, BootstrapToken: "synthetic-guidance-copy-bootstrap"})
	if e != nil {
		t.Fatal(e)
	}
	raw := "Exact literal <script>never</script>\n\n`code`\n> quoted syntax\n"
	defaults := "Built-in instruction\n"
	for _, shared := range []bool{false, true} {
		g := Guidance{Defaults: defaults, Owner: &GuidanceRevision{Body: raw, Shared: shared}}
		var b strings.Builder
		if e = app.tmpl.ExecuteTemplate(&b, "guidance.gohtml", pageData{Guidance: g}); e != nil {
			t.Fatal(e)
		}
		rendered := b.String()
		if strings.Contains(rendered, "<script>never</script>") {
			t.Fatal("unescaped guidance")
		}
		doc := readPostHTML(t, rendered)
		var block *html.Node
		walkPostHTML(doc, func(n *html.Node) {
			for _, a := range n.Attr {
				if a.Key == "data-effective-guidance" {
					block = n
				}
			}
		})
		if block == nil {
			t.Fatal("missing effective block")
		}
		got := postTextNodes(t, block)
		want := defaults
		if shared {
			want += "\n\n" + raw
		}
		if len(got) != 1 || got[0] != want || !strings.Contains(rendered, "data-post-copy") {
			t.Fatal("literal copy source differs", got, want)
		}
	}
}
