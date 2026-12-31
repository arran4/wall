package wall

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAgentCLIRealMCPAndHTTPEndpoints(t *testing.T) {
	s, now := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	p, token := agent(t, s, "writer", "project:test")
	_, readerToken, e := s.AddAgent("reader", []string{"project:test"}, false)
	if e != nil {
		t.Fatal(e)
	}
	card, e := s.Put(owner, Put{Title: "Target", Status: "inbox", Tags: []string{"project:test"}})
	if e != nil {
		t.Fatal(e)
	}
	another, e := s.Put(owner, Put{Title: "Other accessible card", Status: "inbox", Tags: []string{"project:test"}})
	if e != nil {
		t.Fatal(e)
	}
	foreign, e := s.Put(owner, Put{Title: "Not accessible", Status: "inbox", Tags: []string{"project:else"}})
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	srv := httptest.NewServer(app.Handler())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	connect := func(token string) *mcp.ClientSession {
		t.Helper()
		cl, e := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { cl.Close() })
		return cl
	}
	writer, reader := connect(token), connect(readerToken)
	issue := func(cl *mcp.ClientSession, card string, minutes int, ok bool) AgentCLIGrant {
		t.Helper()
		r, e := cl.CallTool(ctx, &mcp.CallToolParams{Name: "wall_issue_agent_cli_token", Arguments: AgentCLIInput{CardID: card, LifetimeMinutes: minutes}})
		if !ok {
			if e == nil && r != nil && !r.IsError {
				t.Fatal("unexpected mint")
			}
			return AgentCLIGrant{}
		}
		if e != nil || r.IsError {
			t.Fatal("mint failed", e)
		}
		b, e := json.Marshal(r.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		var out AgentCLIGrant
		if e = json.Unmarshal(b, &out); e != nil {
			t.Fatal(e)
		}
		return out
	}
	issue(writer, foreign.ID, 60, false)
	issue(reader, card.ID, 60, false)
	issue(writer, card.ID, 1441, false)
	g := issue(writer, card.ID, 0, true)
	if g.Actor != p.ID || g.CardID != card.ID || g.Expires-g.Issued != time.Hour.Milliseconds() || g.Scope != "post:append" || !strings.HasPrefix(g.Token, agentCLIPrefix) {
		t.Fatal("bad minted claims")
	}
	request := func(method, path, tok, origin string, body []byte, content string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+tok)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if content != "" {
			r.Header.Set("Content-Type", content)
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	identity := "/api/v1/agent-cli/identity"
	if w := request("GET", identity, g.Token, "", nil, ""); w.Code != 200 || !strings.Contains(w.Body.String(), p.ID) || strings.Contains(w.Body.String(), g.Token) {
		t.Fatal("identity proof", w.Code)
	}
	for _, tok := range []string{g.Token + "A", token, strings.Replace(g.Token, agentCLIPrefix, "wall_cli_", 1)} {
		if w := request("GET", identity, tok, "", nil, ""); w.Code != 401 {
			t.Fatal("wrong token accepted", w.Code)
		}
	}
	if w := request("GET", identity, g.Token, "https://example.test", nil, ""); w.Code != 401 {
		t.Fatal("browser origin accepted")
	}
	if w := request("GET", "/api/v1/cli/identity", g.Token, "", nil, ""); w.Code != 401 {
		t.Fatal("owner authority")
	}
	if _, _, e := app.authenticateMCP(g.Token); e == nil {
		t.Fatal("agent CLI token accepted for MCP")
	}
	if _, _, e := authenticateAgentCLI(s.db, g.Token, "https://different.test", app.agentCLIAudience(), s.stamp()); e == nil {
		t.Fatal("wrong issuer")
	}
	if _, _, e := authenticateAgentCLI(s.db, g.Token, app.issuerURL(), "https://different.test/api", s.stamp()); e == nil {
		t.Fatal("wrong audience")
	}
	appendPost := func(card, tok, event, body string) *httptest.ResponseRecorder {
		t.Helper()
		var b bytes.Buffer
		form := multipart.NewWriter(&b)
		form.WriteField("event_id", event)
		form.WriteField("body", body)
		f, _ := form.CreateFormFile("files", "result.txt")
		f.Write([]byte("synthetic result"))
		form.Close()
		return request("POST", "/api/v1/agent-cli/cards/"+card+"/posts", tok, "", b.Bytes(), form.FormDataContentType())
	}
	if w := appendPost(another.ID, g.Token, "same", "report"); w.Code != 403 {
		t.Fatal("other card accepted", w.Code)
	}
	w := appendPost(card.ID, g.Token, "event-1", "report")
	if w.Code != 201 {
		t.Fatal("post failed", w.Code, w.Body.String())
	}
	var receipt cliAppendResult
	if e = json.Unmarshal(w.Body.Bytes(), &receipt); e != nil || receipt.ID == 0 || len(receipt.Attachments) != 1 {
		t.Fatal("bad receipt", e)
	}
	if w = appendPost(card.ID, g.Token, "event-1", "report"); w.Code != 200 {
		t.Fatal("replay failed", w.Code)
	}
	if w = appendPost(card.ID, g.Token, "event-1", "changed"); w.Code != 409 {
		t.Fatal("changed replay accepted", w.Code)
	}
	detail, e := s.Get(owner, card.ID, 0, 20)
	if e != nil || len(detail.Posts) != 1 || detail.Posts[0].Actor != p.ID || detail.Posts[0].AgentCLIGrantID != g.ID || detail.Posts[0].ViaCLI || detail.Posts[0].Done || detail.Card.Status != "inbox" {
		t.Fatal("provenance or status", e, detail)
	}
	g2 := issue(writer, card.ID, 2, true)
	if w = appendPost(card.ID, g2.Token, "event-1", "report"); w.Code != 200 {
		t.Fatal("renewed token duplicated receipt", w.Code)
	}
	if w = request("POST", "/api/v1/agent-cli/revoke", g.Token, "", nil, ""); w.Code != 200 {
		t.Fatal("self revoke", w.Code)
	}
	if w = request("GET", identity, g.Token, "", nil, ""); w.Code != 401 {
		t.Fatal("revoked token active")
	}
	*now = time.UnixMilli(g2.Expires)
	if w = request("GET", identity, g2.Token, "", nil, ""); w.Code != 401 {
		t.Fatal("exact expiry accepted")
	}
	g3 := issue(writer, card.ID, 1, true)
	if _, e = s.db.Exec("UPDATE agents SET can_write=0 WHERE id=?", p.ID); e != nil {
		t.Fatal(e)
	}
	if w = request("GET", identity, g3.Token, "", nil, ""); w.Code != 401 {
		t.Fatal("downgraded agent authority")
	}
}

func TestAgentCLITenantAndOwnerRevocation(t *testing.T) {
	s1, _ := newStore(t)
	s2, _ := newStore(t)
	for idx, s := range []*Store{s1, s2} {
		if e := s.BootstrapAccount([]string{"agent-tenant-one", "agent-tenant-two"}[idx], "synthetic-password-123"); e != nil {
			t.Fatal(e)
		}
	}
	base := "https://example.test"
	key := strings.Repeat("a", 32)
	a1, e := NewApp(s1, Config{BaseURL: base, CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	a2, e := NewApp(s2, Config{BaseURL: base, TenantID: key, CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	boundary, e := newTenantBoundary(a1, map[string]*App{key: a2})
	if e != nil {
		t.Fatal(e)
	}
	handler := (&Installation{first: a1, boundary: boundary}).Handler()
	p, _ := agent(t, s2, "second", "project:second")
	card, e := s2.Put(owner, Put{Title: "second card", Status: "inbox", Tags: []string{"project:second"}})
	if e != nil {
		t.Fatal(e)
	}
	g, e := s2.issueAgentCLI(p, a2.issuerURL(), a2.agentCLIAudience(), AgentCLIInput{CardID: card.ID})
	if e != nil {
		t.Fatal(e)
	}
	r := httptest.NewRequest("GET", base+"/api/v1/agent-cli/identity", nil)
	r.Header.Set("Authorization", "Bearer "+g.Token)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), key) {
		t.Fatal("wrong installation tenant", w.Code)
	}
	if _, _, e = authenticateAgentCLI(s1.db, g.Token, a1.issuerURL(), a1.agentCLIAudience(), s1.stamp()); e == nil {
		t.Fatal("foreign signing key accepted")
	}
	_, session, e := s1.LoginAccount("agent-tenant-one", "synthetic-password-123")
	if e != nil {
		t.Fatal(e)
	}
	if e = s2.ownerRevokeAgentCLI(session, g.ID); e == nil {
		t.Fatal("wrong owner revoked credential")
	}
	_, session, e = s2.LoginAccount("agent-tenant-two", "synthetic-password-123")
	if e != nil {
		t.Fatal(e)
	}
	metadata, e := s2.listOwnAccountAgentCLI(a2.issuerURL(), a2.agentCLIAudience())
	if e != nil || len(metadata) != 1 || metadata[0].Token != "" {
		t.Fatal("unsafe metadata", e)
	}
	if e = s2.ownerRevokeAgentCLI(session, g.ID); e != nil {
		t.Fatal(e)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("owner revoked grant accepted", w.Code)
	}
}
