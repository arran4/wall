package wall

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestOAuthProtocol(t *testing.T) {
	s, now := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	tok, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	card, e := s.Put(owner, Put{Title: "Accessible", Tags: []string{"pilot:yes"}})
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.Put(owner, Put{Title: "Not accessible", Tags: []string{"pilot:no"}})
	if e != nil {
		t.Fatal(e)
	}
	a, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	h := a.Handler()
	request := func(method, path, body, content string, ownerSession bool, bearer string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://example.test"+path, strings.NewReader(body))
		if content != "" {
			r.Header.Set("Content-Type", content)
		}
		if ownerSession {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
			r.Header.Set("Origin", "https://example.test")
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := request("GET", "/mcp", "", "", false, "")
	if w.Code != 401 || !strings.Contains(w.Header().Get("WWW-Authenticate"), "resource_metadata=") {
		t.Fatal(w.Code, w.Header())
	}
	for _, path := range []string{"/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource/mcp"} {
		w = request("GET", path, "", "", false, "")
		if w.Code != 200 || !json.Valid(w.Body.Bytes()) {
			t.Fatal(path, w.Code)
		}
	}
	reg := func(redirect string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]any{"client_name": "Synthetic connector", "redirect_uris": []string{redirect}, "token_endpoint_auth_method": "none"})
		return request("POST", "/oauth/register", string(b), "application/json", false, "")
	}
	if w = reg("https://evil.example/redirect"); w.Code != 400 {
		t.Fatal(w.Code)
	}
	redirect := "https://chatgpt.com/connector_platform_oauth_redirect"
	w = reg(redirect)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body)
	}
	var client map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &client)
	cid := client["client_id"].(string)
	verifier := strings.Repeat("v", 43)
	challenge := pkce(verifier)
	q := url.Values{"client_id": {cid}, "redirect_uri": {redirect}, "response_type": {"code"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}, "resource": {a.resourceURL()}, "scope": {oauthScope}, "state": {"synthetic-state"}}
	form := func(path string, values url.Values, session bool) *httptest.ResponseRecorder {
		return request("POST", path, values.Encode(), "application/x-www-form-urlencoded", session, "")
	}
	consent := func(write bool) string {
		w := request("GET", "/oauth/authorize?"+q.Encode(), "", "", false, "")
		if w.Code != 303 {
			t.Fatal(w.Code, w.Body)
		}
		u, e := url.Parse(w.Header().Get("Location"))
		if e != nil || u.Path != "/oauth/consent" {
			t.Fatal(u, e)
		}
		id := u.Query().Get("request")
		w = request("GET", u.String(), "", "", false, "")
		if w.Code != 303 || !strings.Contains(w.Header().Get("Location"), "/login?oauth=") {
			t.Fatal(w.Code, w.Header())
		}
		w = request("GET", u.String(), "", "", true, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), "Authorize ChatGPT") ||
			!strings.Contains(w.Body.String(), `value="default_new" checked`) ||
			!strings.Contains(w.Body.String(), "agent:chatgpt (recommended)") {
			t.Fatal(w.Code, w.Body)
		}
		values := url.Values{"csrf": {session.CSRF}, "request": {id}, "decision": {"authorize"}, "access": {"existing"}, "tag": {"pilot:yes"}}
		if write {
			values.Set("write", "1")
		}
		if w = form("/oauth/consent", values, false); w.Code != 401 {
			t.Fatal(w.Code)
		}
		w = form("/oauth/consent", values, true)
		if w.Code != 303 {
			t.Fatal(w.Code, w.Body)
		}
		out, e := url.Parse(w.Header().Get("Location"))
		if e != nil || out.Query().Get("state") != "synthetic-state" || out.Query().Get("iss") != a.cfg.BaseURL || out.Query().Get("code") == "" {
			t.Fatal(out, e)
		}
		if w = form("/oauth/consent", values, true); w.Code != 400 {
			t.Fatal("request replay", w.Code)
		}
		return out.Query().Get("code")
	}
	exchange := func(code, verifier, resource string) *httptest.ResponseRecorder {
		return form("/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {cid}, "redirect_uri": {redirect}, "resource": {resource}, "code_verifier": {verifier}}, false)
	}
	code := consent(false)
	if w = exchange(code, strings.Repeat("x", 43), a.resourceURL()); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w = exchange(code, verifier, "https://wrong.test/mcp"); w.Code != 400 {
		t.Fatal(w.Code)
	}
	w = exchange(code, verifier, a.resourceURL())
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	var tokens oauthTokens
	if e = json.Unmarshal(w.Body.Bytes(), &tokens); e != nil || tokens.Scope != oauthRead {
		t.Fatal(e, tokens.Scope)
	}
	p, write, e := a.authenticateMCP(tokens.Access)
	if e != nil || write || p.Owner {
		t.Fatal(e, write, p)
	}
	page, e := s.List(p, Filter{Status: "all"})
	if e != nil || len(page.Cards) != 1 || page.Cards[0].ID != card.ID {
		t.Fatal(e, page)
	}
	// Actual SDK tools list and mutation denial, with token presented via HTTP.
	server := httptest.NewServer(h)
	defer server.Close()
	transport := &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp", HTTPClient: &http.Client{Transport: oauthBearerTransport{tokens.Access}}}
	clientMCP := mcp.NewClient(&mcp.Implementation{Name: "synthetic", Version: "1"}, nil)
	connection, e := clientMCP.Connect(context.Background(), transport, nil)
	if e != nil {
		t.Fatal(e)
	}
	tools, e := connection.ListTools(context.Background(), nil)
	if e != nil {
		t.Fatal(e)
	}
	names := map[string]bool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = true
	}
	if !names["wall_list_cards"] || !names["wall_get_guidance"] || names["wall_create_relation_rule"] || names["wall_disable_own_relation"] || names["wall_update_card"] || names["wall_set_card_link"] || names["wall_remove_card_link"] || names["wall_propose_guidance"] {
		t.Fatal(names)
	}
	connection.Close()
	refresh := func(token string) *httptest.ResponseRecorder {
		return form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "client_id": {cid}, "refresh_token": {token}}, false)
	}
	w = form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "client_id": {cid}, "refresh_token": {tokens.Refresh}, "scope": {oauthScope}}, false)
	if w.Code != 400 {
		t.Fatal("scope expansion", w.Code)
	}
	w = form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "client_id": {cid}, "refresh_token": {tokens.Refresh}, "scope": {oauthRead}}, false)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	var rotated oauthTokens
	_ = json.Unmarshal(w.Body.Bytes(), &rotated)
	if _, _, e = a.authenticateMCP(tokens.Access); e == nil {
		t.Fatal("old access survived rotation")
	}
	if w = refresh(tokens.Refresh); w.Code != 400 {
		t.Fatal("refresh replay", w.Code)
	}
	if _, _, e = a.authenticateMCP(rotated.Access); e == nil {
		t.Fatal("replayed family survived")
	}
	code = consent(true)
	w = exchange(code, verifier, a.resourceURL())
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	var rw oauthTokens
	_ = json.Unmarshal(w.Body.Bytes(), &rw)
	p, write, e = a.authenticateMCP(rw.Access)
	if e != nil || !write || p.Owner {
		t.Fatal(e, write, p)
	}
	*now = now.Add(time.Hour + time.Second)
	if _, _, e = a.authenticateMCP(rw.Access); e == nil {
		t.Fatal("expired access accepted")
	}
	w = refresh(rw.Refresh)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	_ = json.Unmarshal(w.Body.Bytes(), &rotated)
	if e = s.Revoke(p.ID); e != nil {
		t.Fatal(e)
	}
	if _, _, e = a.authenticateMCP(rotated.Access); e == nil {
		t.Fatal("owner revocation failed")
	}
	if w = refresh(rotated.Refresh); w.Code != 400 {
		t.Fatal("revoked grant refreshed", w.Code)
	}
	_, direct := agent(t, s, "Direct", "pilot:yes")
	if _, write, e = a.authenticateMCP(direct); e != nil || !write {
		t.Fatal("direct bearer regression", e)
	}
}

type oauthBearerTransport struct{ token string }

func (t oauthBearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+t.token)
	return http.DefaultTransport.RoundTrip(r)
}
