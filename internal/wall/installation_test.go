package wall

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/net/websocket"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestInstallationInvitationAccountAndProtocolIsolation(t *testing.T) {
	s, _ := newStore(t)
	if e := s.BootstrapAccount("owner-user", "synthetic-owner-123"); e != nil {
		t.Fatal(e)
	}
	firstToken, firstSession, e := s.LoginAccount("owner-user", "synthetic-owner-123")
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	cfg := Config{BaseURL: base}
	i, e := NewInstallation(s, cfg, dir)
	if e != nil {
		t.Fatal(e)
	}
	defer i.Close()
	server.Config.Handler = i.Handler()
	server.Start()
	defer server.Close()
	request := func(method, path, session string, form url.Values, csrfCookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, base+path, strings.NewReader(form.Encode()))
		r.Header.Set("Origin", base)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if session != "" {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: session})
		}
		if csrfCookie != "" {
			r.AddCookie(&http.Cookie{Name: "wall_invite_csrf", Value: csrfCookie})
		}
		w := httptest.NewRecorder()
		i.Handler().ServeHTTP(w, r)
		return w
	}
	w := request("POST", "/invitations", firstToken, url.Values{"csrf": {"bad"}}, "")
	if w.Code != 403 {
		t.Fatal("invite CSRF bypass", w.Code)
	}
	w = request("POST", "/invitations", firstToken, url.Values{"csrf": {firstSession.CSRF}}, "")
	if w.Code != 200 {
		t.Fatal("create invite", w.Code, w.Body.String())
	}
	m := regexp.MustCompile("/invite#([a-f0-9]{64})").FindStringSubmatch(w.Body.String())
	if len(m) != 2 {
		t.Fatal("missing shareable link")
	}
	token := m[1]
	w = request("GET", "/invite", "", nil, "")
	var csrf string
	for _, c := range w.Result().Cookies() {
		if c.Name == "wall_invite_csrf" {
			csrf = c.Value
		}
	}
	if csrf == "" {
		t.Fatal("missing enrollment csrf")
	}
	form := url.Values{"invite_csrf": {csrf}, "token": {token}, "username": {"new-user"}, "password": {"synthetic-new-123"}, "confirm": {"synthetic-new-123"}}
	w = request("POST", "/invite", "", form, "bad")
	if w.Code != 403 {
		t.Fatal("enrollment CSRF bypass", w.Code)
	}
	i.nextLogin = time.Time{}
	w = request("POST", "/invite", "", form, csrf)
	if w.Code != 303 {
		t.Fatal("enroll", w.Code, w.Body.String())
	}
	var secondToken string
	for _, c := range w.Result().Cookies() {
		if c.Name == "wall_session" {
			secondToken = c.Value
		}
	}
	if secondToken == "" || secondToken == firstToken {
		t.Fatal("no independent session")
	}
	var second *App
	var key string
	for k, a := range i.boundary.apps {
		key, second = k, a
	}
	if second == nil || second.store.AccountName() != "new-user" {
		t.Fatal("no tenant")
	}
	secondSession, e := second.store.Session(secondToken)
	if e != nil {
		t.Fatal(e)
	}
	i.nextLogin = time.Time{}
	if w = request("POST", "/invite", "", form, csrf); w.Code != 400 {
		t.Fatal("invite replay", w.Code)
	}
	firstCard := relationPut(t, s, "first secret", "inbox", "project:alpha")
	secondCard := relationPut(t, second.store, "second secret", "inbox", "project:alpha")
	for _, tc := range []struct{ tok, own, foreign, secret string }{{firstToken, firstCard.ID, secondCard.ID, "second secret"}, {secondToken, secondCard.ID, firstCard.ID, "first secret"}} {
		w = request("GET", "/cards/"+tc.own, tc.tok, nil, "")
		if w.Code != 200 || strings.Contains(w.Body.String(), tc.secret) {
			t.Fatal("own card missing or foreign exposed", w.Code)
		}
		w = request("GET", "/cards/"+tc.foreign, tc.tok, nil, "")
		if w.Code == 200 || strings.Contains(w.Body.String(), tc.secret) {
			t.Fatal("cross-tenant card", w.Code)
		}
		// Real authenticated WSS handshake and fragment subscription.
		c, e := websocket.NewConfig("ws"+strings.TrimPrefix(base, "http")+"/ws", base)
		if e != nil {
			t.Fatal(e)
		}
		c.Header.Set("Cookie", "wall_session="+tc.tok)
		ws, e := websocket.DialConfig(c)
		if e != nil {
			t.Fatal(e)
		}
		ws.SetDeadline(time.Now().Add(3 * time.Second))
		if e = websocket.JSON.Send(ws, fragmentSubscription{Type: "subscribe", Path: "/cards/" + tc.own, Generation: 1}); e != nil {
			t.Fatal(e)
		}
		var event fragmentEvent
		if e = websocket.JSON.Receive(ws, &event); e != nil || event.Type != "fragment" || strings.Contains(event.HTML, tc.secret) {
			t.Fatal("socket own", e, event.Type)
		}
		if e = websocket.JSON.Send(ws, fragmentSubscription{Type: "subscribe", Path: "/cards/" + tc.foreign, Generation: 2}); e != nil {
			t.Fatal(e)
		}
		if e = websocket.JSON.Receive(ws, &event); e != nil || event.Type != "fragment_error" || strings.Contains(event.HTML, tc.secret) {
			t.Fatal("socket cross tenant", e, event.Type)
		}
		ws.Close()
	}
	if w = request("POST", "/invitations", secondToken, url.Values{"csrf": {secondSession.CSRF}}, ""); w.Code == 200 {
		t.Fatal("invite admin escalation")
	}
	w = request("GET", "/account", secondToken, nil, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "Invite users") {
		t.Fatal("account controls leaked")
	}
	w = request("POST", "/account", secondToken, url.Values{"csrf": {secondSession.CSRF}, "username": {"OWNER-USER"}, "current": {"synthetic-new-123"}, "password": {"synthetic-newer-123"}, "confirm": {"synthetic-newer-123"}}, "")
	if w.Code != 400 {
		t.Fatal("cross-account rename allowed", w.Code)
	}
	i.nextLogin = time.Time{}
	w = request("POST", "/login", "", url.Values{"username": {"new-user"}, "password": {"synthetic-new-123"}}, "")
	if w.Code != 303 {
		t.Fatal("generic login failed for second tenant", w.Code)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == "wall_session" {
			if _, e = second.store.Session(c.Value); e != nil {
				t.Fatal("login misrouted")
			}
		}
	}
	// Real HTTP OAuth registration/authorize/consent/token across isolated
	// issuers. Same tag exists in both stores but grants never cross.
	prefix := "/t/" + key
	redirect := "https://chatgpt.com/connector_platform_oauth_redirect"
	req := httptest.NewRequest("POST", base+prefix+"/oauth/register", strings.NewReader(`{"client_name":"Synthetic","redirect_uris":["`+redirect+`"],"token_endpoint_auth_method":"none"}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	i.Handler().ServeHTTP(w, req)
	var client map[string]any
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &client) != nil {
		t.Fatal("register", w.Code, w.Body.String())
	}
	cid := client["client_id"].(string)
	verifier := strings.Repeat("v", 43)
	q := url.Values{"client_id": {cid}, "redirect_uri": {redirect}, "response_type": {"code"}, "code_challenge": {pkce(verifier)}, "code_challenge_method": {"S256"}, "resource": {base + prefix + "/mcp"}, "scope": {oauthScope}}
	if w = request("GET", "/oauth/authorize?"+q.Encode(), "", nil, ""); w.Code == 303 {
		t.Fatal("cross issuer client accepted")
	}
	w = request("GET", prefix+"/oauth/authorize?"+q.Encode(), "", nil, "")
	if w.Code != 303 {
		t.Fatal("authorize", w.Code, w.Body.String())
	}
	loc := w.Header().Get("Location")
	u, e := url.Parse(loc)
	if e != nil || u.Path != prefix+"/oauth/consent" {
		t.Fatal("wrong consent route", loc)
	}
	if w = request("GET", loc, firstToken, nil, ""); w.Code == 200 {
		t.Fatal("foreign owner consent view")
	}
	if w = request("GET", loc, secondToken, nil, ""); w.Code != 200 {
		t.Fatal("owner consent", w.Code)
	}
	id := u.Query().Get("request")
	consent := url.Values{"csrf": {secondSession.CSRF}, "request": {id}, "decision": {"allow"}, "tag": {"project:alpha"}, "write": {"1"}}
	if w = request("POST", prefix+"/oauth/consent", firstToken, consent, ""); w.Code == 303 && strings.HasPrefix(w.Header().Get("Location"), redirect) {
		t.Fatal("foreign consent accepted")
	}
	w = request("POST", prefix+"/oauth/consent", secondToken, consent, "")
	if w.Code != 303 {
		t.Fatal("consent", w.Code, w.Body.String())
	}
	u, e = url.Parse(w.Header().Get("Location"))
	if e != nil || u.Query().Get("iss") != base+prefix {
		t.Fatal("issuer", u, e)
	}
	code := u.Query().Get("code")
	if code == "" {
		t.Fatal("missing code")
	}
	exchange := url.Values{"client_id": {cid}, "grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}, "code_verifier": {verifier}, "resource": {base + prefix + "/mcp"}}
	if w = request("POST", "/oauth/token", "", exchange, ""); w.Code == 200 {
		t.Fatal("foreign exchange succeeded")
	}
	w = request("POST", prefix+"/oauth/token", "", exchange, "")
	var tokens oauthTokens
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &tokens) != nil || tokens.Access == "" {
		t.Fatal("exchange failed", w.Code, w.Body.String())
	}
	if _, _, e = i.first.authenticateMCP(tokens.Access); e == nil {
		t.Fatal("foreign grant accepted")
	}
	if _, _, e = second.authenticateMCP(tokens.Access); e != nil {
		t.Fatal("own grant rejected", e)
	}
	// A descriptive OAuth client name is displayed, but the stable principal and shared tags remain separate.
	oauthPrincipal, oauthWrite, e := second.authenticateMCP(tokens.Access)
	if e != nil || !oauthWrite {
		t.Fatal(e)
	}
	renameCtx, renameCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer renameCancel()
	renameClient, e := mcp.NewClient(&mcp.Implementation{Name: "name-probe", Version: "1"}, nil).Connect(renameCtx, &mcp.StreamableClientTransport{Endpoint: base + prefix + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{tokens.Access}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	result, e := renameClient.CallTool(renameCtx, &mcp.CallToolParams{Name: "wall_append_post", Arguments: map[string]any{"id": secondCard.ID, "body": "Original OAuth attribution", "event_id": "name-probe"}})
	if e != nil || result.IsError {
		t.Fatal(result, e)
	}
	var beforePost Post
	raw, _ := json.Marshal(result.StructuredContent)
	if e = json.Unmarshal(raw, &beforePost); e != nil || beforePost.DisplayAuthor != "agent:ChatGPT" || !strings.HasPrefix(beforePost.Author, "OAuth: ") {
		t.Fatal(beforePost, e)
	}
	renamePath := "/agents/" + oauthPrincipal.ID + "/rename"
	renameForm := url.Values{"revision": {"1"}, "name": {"Owner chose Reviewer"}, "csrf": {firstSession.CSRF}}
	if w = request("POST", renamePath, firstToken, renameForm, ""); w.Code == 303 {
		t.Fatal("foreign owner renamed agent")
	}
	renameForm.Set("csrf", secondSession.CSRF)
	if w = request("POST", renamePath, secondToken, renameForm, ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if p, write, e := second.authenticateMCP(tokens.Access); e != nil || !write || p.ID != oauthPrincipal.ID || p.Name != "Owner chose Reviewer" {
		t.Fatal(p, write, e)
	}
	result, e = renameClient.CallTool(renameCtx, &mcp.CallToolParams{Name: "wall_identity"})
	if e != nil || result.IsError {
		t.Fatal(result, e)
	}
	var identity identityResult
	raw, _ = json.Marshal(result.StructuredContent)
	if e = json.Unmarshal(raw, &identity); e != nil || identity.ID != oauthPrincipal.ID || !slices.Equal(identity.AllowedTags, []string{"project:alpha"}) {
		t.Fatal(identity, e)
	}
	result, e = renameClient.CallTool(renameCtx, &mcp.CallToolParams{Name: "wall_get_card", Arguments: map[string]any{"id": secondCard.ID}})
	if e != nil || result.IsError {
		t.Fatal(result, e)
	}
	raw, _ = json.Marshal(result.StructuredContent)
	if !bytes.Contains(raw, []byte("agent:Owner chose Reviewer")) || !bytes.Contains(raw, []byte(beforePost.Author)) {
		t.Fatal("MCP current label or audit missing")
	}
	if w = request("GET", "/cards/"+secondCard.ID, secondToken, nil, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Owner chose Reviewer") || strings.Contains(w.Body.String(), "agent:Owner chose Reviewer") {
		t.Fatal("browser attribution missing", w.Code)
	}
	if w = request("GET", "/agents", firstToken, nil, ""); w.Code != 200 || strings.Contains(w.Body.String(), "Owner chose Reviewer") {
		t.Fatal("foreign agent name leaked")
	}
	renameClient.Close()
	// Committed attachments and unfinished stages use the same boundary.
	data := []byte("tenant two private file")
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	p2, token2 := agent(t, second.store, "same agent", "project:alpha")
	_, token1 := agent(t, s, "same agent", "project:alpha")
	post, e := second.store.appendEventFiles(p2, secondCard.ID, "file", false, nil, []FileInput{{Name: "private.log", Size: int64(len(data)), SHA256: digest, Reader: bytes.NewReader(data)}}, "file-test", false, nil, DefaultAttachmentLimits(), AppendAcknowledgement{})
	if e != nil || len(post.Attachments) != 1 {
		t.Fatal("append attachment", e)
	}
	path := "/attachments/" + post.Attachments[0].ID
	if w = request("GET", path, firstToken, nil, ""); w.Code == 200 {
		t.Fatal("foreign attachment")
	}
	if w = request("GET", path, secondToken, nil, ""); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), data) {
		t.Fatal("own attachment", w.Code)
	}
	stage, e := second.store.beginStage(p2, stageBeginArgs{CardID: secondCard.ID, EventID: "same event", Name: "stage.log", Size: int64(len(data)), SHA256: digest}, DefaultAttachmentLimits())
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, tc := range []struct {
		url, token string
		own        bool
	}{{base + "/mcp", token1, false}, {base + prefix + "/mcp", token2, true}} {
		cl := mcp.NewClient(&mcp.Implementation{Name: "tenant-probe", Version: "1"}, nil)
		session, e := cl.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: tc.url, HTTPClient: &http.Client{Transport: bearerTransport{tc.token}}, DisableStandaloneSSE: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		for _, args := range []struct {
			name   string
			values map[string]any
		}{{"wall_get_attachment", map[string]any{"id": post.Attachments[0].ID}}, {"wall_attachment_upload_status", map[string]any{"upload_id": stage.ID}}} {
			result, e := session.CallTool(ctx, &mcp.CallToolParams{Name: args.name, Arguments: args.values})
			if tc.own && (e != nil || result.IsError) || !tc.own && e == nil && !result.IsError {
				t.Fatal("incorrect scope", args.name, tc.own, e)
			}
		}
		session.Close()
	}
	// A real owner preview/confirm is tenant-bound; the same exact source tag
	// in the other account remains unchanged. Existing MCP event receipts replay
	// and both old/new namespace requests resolve the immutable external identity.
	tagClient, e := mcp.NewClient(&mcp.Implementation{Name: "tag-probe", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + prefix + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token2}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer tagClient.Close()
	item := CardBatchItem{EventID: "rename-fixture", Namespace: "project:alpha", ExternalID: "fixture-id", Create: &BatchCreate{Title: "Namespace fixture", InitialPost: "original", InitialKind: CommentInformation, NextActor: NextOwner, Tags: []string{"project:alpha"}}}
	callTagBatch := func(v CardBatchItem) CardBatchResult {
		r, e := tagClient.CallTool(ctx, &mcp.CallToolParams{Name: "wall_apply_card_batch", Arguments: CardBatch{Items: []CardBatchItem{v}}})
		if e != nil || r.IsError {
			t.Fatal(r, e)
		}
		raw, _ := json.Marshal(r.StructuredContent)
		var receipt CardBatchReceipt
		if e = json.Unmarshal(raw, &receipt); e != nil || len(receipt.Items) != 1 {
			t.Fatal(receipt, e)
		}
		return receipt.Items[0]
	}
	created := callTagBatch(item)
	if created.Status != "applied" {
		t.Fatal(created)
	}
	formRename := url.Values{"csrf": {secondSession.CSRF}, "source": {"project:alpha"}, "destination": {"project:beta"}}
	w = request("POST", "/tags/rename/preview", secondToken, formRename, "")
	snap := regexp.MustCompile(`name="snapshot" value="([a-f0-9]{64})"`).FindStringSubmatch(w.Body.String())
	if w.Code != 200 || len(snap) != 2 {
		t.Fatal("rename preview", w.Code, w.Body.String())
	}
	formRename.Set("snapshot", snap[1])
	formRename.Set("confirm", "rename")
	formRename.Set("csrf", firstSession.CSRF)
	if w = request("POST", "/tags/rename/confirm", firstToken, formRename, ""); w.Code == 303 {
		t.Fatal("cross-tenant rename snapshot accepted")
	}
	formRename.Set("csrf", secondSession.CSRF)
	if w = request("POST", "/tags/rename/confirm", secondToken, formRename, ""); w.Code != 303 {
		t.Fatal("rename confirm", w.Code, w.Body.String())
	}
	if w = request("GET", "/tags", firstToken, nil, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "project:alpha") || strings.Contains(w.Body.String(), "project:beta") {
		t.Fatal("foreign catalogue changed")
	}
	if w = request("GET", "/tags", secondToken, nil, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "project:beta") || strings.Contains(w.Body.String(), "project:alpha") {
		t.Fatal("own catalogue not renamed")
	}
	replay := callTagBatch(item)
	if replay.Status != "replayed" || replay.CardID != created.CardID {
		t.Fatal(replay)
	}
	item.EventID = "alias-current"
	item.Namespace = "project:beta"
	item.Create.Tags = []string{"project:beta"}
	if r := callTagBatch(item); r.CardID != created.CardID {
		t.Fatal(r)
	}
	item.EventID = "alias-old"
	item.Namespace = "project:alpha"
	if r := callTagBatch(item); r.CardID != created.CardID {
		t.Fatal(r)
	}
	if p, write, e := second.authenticateMCP(tokens.Access); e != nil || !write {
		t.Fatal(p, write, e)
	} else if tags, e := second.store.grants(p); e != nil || !slices.Equal(tags, []string{"project:beta"}) {
		t.Fatal(tags, e)
	}
	tagClient.Close()
	// Restart reloads only catalog-committed stores, preserving session and OAuth grant.
	server.Close()
	if e = i.Close(); e != nil {
		t.Fatal(e)
	}
	restarted, e := NewInstallation(s, cfg, dir)
	if e != nil {
		t.Fatal(e)
	}
	defer restarted.Close()
	a := restarted.boundary.apps[key]
	if a == nil {
		t.Fatal("tenant absent after restart")
	}
	if _, e = a.store.Session(secondToken); e != nil {
		t.Fatal("session lost", e)
	}
	if _, _, e = a.authenticateMCP(tokens.Access); e != nil {
		t.Fatal("grant lost", e)
	}
}
