package wall

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

type lockedLogBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *lockedLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}
func (b *lockedLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func TestGeminiOAuthLinkingAndRedaction(t *testing.T) {
	for _, method := range []string{"client_secret_post", "client_secret_basic", "default"} {
		t.Run(method, func(t *testing.T) { testGeminiOAuthLinking(t, method) })
	}
}

func testGeminiOAuthLinking(t *testing.T, method string) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	a, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	var logs lockedLogBuffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	h := a.Handler()
	var authorization string
	request := func(method, path, body, content string, ownerSession bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://example.test"+path, strings.NewReader(body))
		if content != "" {
			r.Header.Set("Content-Type", content)
		}
		if ownerSession {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
			r.Header.Set("Origin", "https://example.test")
		}
		if authorization != "" {
			r.Header.Set("Authorization", authorization)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	var redirects []string
	for _, host := range []string{"oauth-redirect", "oauth-redirect-sandbox", "oauth-redirect-test"} {
		for _, prefix := range []string{"/r/", "/a/"} {
			redirects = append(redirects, "https://"+host+".googleusercontent.com"+prefix+"synthetic-connector")
		}
	}
	register := func(uris []string) *httptest.ResponseRecorder {
		metadata := map[string]any{"client_name": "Google", "redirect_uris": uris, "scope": "mcp offline_access"}
		if method != "default" {
			metadata["token_endpoint_auth_method"] = method
		}
		raw, _ := json.Marshal(metadata)
		return request("POST", "/oauth/register", string(raw), "application/json", false)
	}
	w := register(redirects)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body)
	}
	var registration struct {
		Client    string   `json:"client_id"`
		Secret    string   `json:"client_secret"`
		Name      string   `json:"client_name"`
		Method    string   `json:"token_endpoint_auth_method"`
		Redirects []string `json:"redirect_uris"`
	}
	expectedMethod := method
	if method == "default" {
		expectedMethod = "client_secret_basic"
	}
	if e = json.Unmarshal(w.Body.Bytes(), &registration); e != nil || len(registration.Redirects) != 6 || registration.Name != "Google" || registration.Method != expectedMethod || len(registration.Secret) != 64 {
		t.Fatal("invalid registration", e)
	}
	for _, invalid := range []string{"https://oauth-redirect.googleusercontent.com.evil.test/r/synthetic", "https://oauth-redirect.googleusercontent.com:443/r/synthetic", "https://oauth-redirect.googleusercontent.com/r/synthetic?secret=LEAK-ME", "https://oauth-redirect.googleusercontent.com/x/synthetic"} {
		if w = register([]string{invalid}); w.Code != 400 {
			t.Fatal("unsafe callback", w.Code)
		}
	}
	verifier := strings.Repeat("v", 43)
	query := url.Values{"client_id": {registration.Client}, "redirect_uri": {redirects[0]}, "response_type": {"code"}, "code_challenge": {pkce(verifier)}, "code_challenge_method": {"S256"}, "scope": {"wall:read wall:write offline_access"}, "state": {"SYNTHETIC-STATE-SECRET"}}
	query.Set("redirect_uri", redirects[0]+"-unregistered")
	if w = request("GET", "/oauth/authorize?"+query.Encode(), "", "", false); w.Code != 400 {
		t.Fatal("unregistered redirect accepted", w.Code)
	}
	query.Set("redirect_uri", redirects[5])
	w = request("GET", "/oauth/authorize?"+query.Encode(), "", "", true)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	next, _ := url.Parse(w.Header().Get("Location"))
	id := next.Query().Get("request")
	if next.Path != "/oauth/consent" || id == "" {
		t.Fatal("authorization did not continue")
	}
	form := func(path string, values url.Values, ownerSession bool) *httptest.ResponseRecorder {
		return request("POST", path, values.Encode(), "application/x-www-form-urlencoded", ownerSession)
	}
	w = request("GET", next.String(), "", "", true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Authorize Gemini") || !strings.Contains(w.Body.String(), "Registered client name: Google") || !strings.Contains(w.Body.String(), `value="default_new" checked`) {
		t.Fatal(w.Code, w.Body)
	}
	w = form("/oauth/consent", url.Values{"csrf": {session.CSRF}, "request": {id}, "decision": {"allow"}}, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Choose at least one existing access tag") {
		t.Fatal("empty grant must not consume request or redirect", w.Code, w.Body)
	}
	if _, e = s.Put(owner, Put{Title: "Synthetic", Tags: []string{"pilot:yes"}}); e != nil {
		t.Fatal(e)
	}
	w = request("GET", next.String(), "", "", true)
	if w.Code != 200 || strings.Contains(w.Body.String(), `name="tag" value="pilot:yes" checked`) || strings.Contains(w.Body.String(), `name="write" value="1" checked`) {
		t.Fatal("sole unrelated tag must not default, write opt-in", w.Code, w.Body)
	}
	if _, e = s.Put(owner, Put{Title: "Other", Tags: []string{"pilot:no"}}); e != nil {
		t.Fatal(e)
	}
	w = request("GET", next.String(), "", "", true)
	if w.Code != 200 || strings.Contains(w.Body.String(), `name="tag" value="pilot:yes" checked`) {
		t.Fatal("multiple tags must require choice", w.Code, w.Body)
	}
	w = form("/oauth/consent", url.Values{"csrf": {session.CSRF}, "request": {id}, "decision": {"authorize"}, "access": {"existing"}, "tag": {"pilot:yes"}, "write": {"1"}}, true)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	callback, _ := url.Parse(w.Header().Get("Location"))
	code := callback.Query().Get("code")
	if code == "" || callback.Query().Get("state") != "SYNTHETIC-STATE-SECRET" {
		t.Fatal("callback missing code or state")
	}
	values := url.Values{"grant_type": {"authorization_code"}, "client_id": {registration.Client}, "client_secret": {"BAD-SYNTHETIC-SECRET"}, "code": {code}, "redirect_uri": {redirects[5]}, "code_verifier": {verifier}}
	if w = form("/oauth/token", values, false); w.Code != 400 {
		t.Fatal("bad client secret accepted", w.Code)
	}
	values.Set("client_secret", registration.Secret)
	if expectedMethod == "client_secret_basic" {
		if w = form("/oauth/token", values, false); w.Code != 400 {
			t.Fatal("wrong transport accepted", w.Code)
		}
		authorization = "Basic " + base64.StdEncoding.EncodeToString([]byte(registration.Client+":"+registration.Secret))
		if w = form("/oauth/token", values, false); w.Code != 400 {
			t.Fatal("mixed header and body accepted", w.Code)
		}
		values.Del("client_id")
		values.Del("client_secret")
	}
	w = form("/oauth/token", values, false)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	var issued oauthTokens
	if e = json.Unmarshal(w.Body.Bytes(), &issued); e != nil {
		t.Fatal(e)
	}
	refresh := url.Values{"grant_type": {"refresh_token"}, "client_id": {registration.Client}, "client_secret": {registration.Secret}, "refresh_token": {issued.Refresh}}
	if expectedMethod == "client_secret_basic" {
		refresh.Del("client_id")
		refresh.Del("client_secret")
	}
	for i := 0; i < 2; i++ {
		w = form("/oauth/token", refresh, false)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		var rotated oauthTokens
		if e = json.Unmarshal(w.Body.Bytes(), &rotated); e != nil || rotated.Refresh != issued.Refresh || rotated.Access == issued.Access {
			t.Fatal("persistent refresh failed", e)
		}
		if _, _, e = a.authenticateMCP(issued.Access); e == nil {
			t.Fatal("old access remained active")
		}
		issued = rotated
	}
	revocation := url.Values{"client_id": {registration.Client}, "client_secret": {registration.Secret}, "token": {issued.Refresh}}
	if expectedMethod == "client_secret_basic" {
		revocation.Del("client_id")
		revocation.Del("client_secret")
	}
	if w = form("/oauth/revoke", revocation, false); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if _, _, e = a.authenticateMCP(issued.Access); e == nil {
		t.Fatal("revocation failed")
	}
	for _, secret := range []string{registration.Secret, "BAD-SYNTHETIC-SECRET", code, verifier, token, issued.Access, issued.Refresh, "SYNTHETIC-STATE-SECRET", "LEAK-ME"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("log contained a credential or sensitive request parameter")
		}
	}
	if !strings.Contains(logs.String(), "redirect_not_registered") || !strings.Contains(logs.String(), "HTTP request") || !strings.Contains(logs.String(), "request_id") {
		t.Fatal("missing diagnostics")
	}
}

// A newly created access tag is an empty, durable grant scope, not a
// placeholder card or implicit access to existing untagged discussions.
func TestOAuthConsentCreatesEmptyAccessTag(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	a, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	h := a.Handler()
	req := func(method, path string, data url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, a.cfg.BaseURL+path, strings.NewReader(data.Encode()))
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		r.Header.Set("Origin", a.cfg.BaseURL)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	redirect := "https://oauth-redirect.googleusercontent.com/r/synthetic-empty"
	cid, e := s.oauthRegister("Google", []string{redirect}, "gemini", "none", "")
	if e != nil {
		t.Fatal(e)
	}
	verifier := strings.Repeat("v", 43)
	scope := oauthRead
	authorize := func() (string, string) {
		t.Helper()
		q := url.Values{"client_id": {cid}, "redirect_uri": {redirect}, "response_type": {"code"}, "code_challenge": {pkce(verifier)}, "code_challenge_method": {"S256"}, "scope": {scope}, "state": {"new-tag-state"}}
		w := req("GET", "/oauth/authorize?"+q.Encode(), nil)
		if w.Code != 303 {
			t.Fatal(w.Code, w.Body)
		}
		u, e := url.Parse(w.Header().Get("Location"))
		if e != nil || u.Query().Get("request") == "" {
			t.Fatal(u, e)
		}
		return u.String(), u.Query().Get("request")
	}
	post := func(v url.Values) *httptest.ResponseRecorder {
		v.Set("csrf", session.CSRF)
		return req("POST", "/oauth/consent", v)
	}
	path, id := authorize()
	w := req("GET", path, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `name="new_tag"`) || !strings.Contains(w.Body.String(), `value="default_new" checked`) {
		t.Fatal(w.Code, w.Body)
	}
	base := url.Values{"request": {id}, "decision": {"allow_new"}, "new_tag": {"agent:gemini"}}
	// Cannot substitute a write grant or mix new and existing selections.
	base.Set("write", "1")
	if w = post(base); w.Code != 200 {
		t.Fatal("scope escalation", w.Code, w.Body)
	}
	base.Del("write")
	base.Set("tag", "other")
	if w = post(base); w.Code != 200 {
		t.Fatal("mixed grant", w.Code, w.Body)
	}
	base.Del("tag")
	base.Set("new_tag", "defer:invalid")
	if w = post(base); w.Code != 200 {
		t.Fatal("invalid tag", w.Code, w.Body)
	}
	// First-time users can simply authorize the suggested empty scope.
	base = url.Values{"request": {id}, "decision": {"authorize"}, "access": {"default_new"}}
	w = post(base)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	cb, e := url.Parse(w.Header().Get("Location"))
	if e != nil || cb.Query().Get("state") != "new-tag-state" || cb.Query().Get("code") == "" {
		t.Fatal(cb, e)
	}
	tokens, e := s.exchangeOAuth(cb.Query().Get("code"), cid, redirect, verifier, a.resourceURL())
	if e != nil || tokens.Scope != oauthRead {
		t.Fatal(e, tokens.Scope)
	}
	p, write, e := a.authenticateMCP(tokens.Access)
	if e != nil || write {
		t.Fatal(e, "unexpected write")
	}
	tags, e := s.oauthTags()
	if e != nil || len(tags) != 1 || tags[0] != "agent:gemini" {
		t.Fatal(tags, e)
	}
	if _, e = s.Put(owner, Put{Title: "Untagged"}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Put(owner, Put{Title: "Unrelated", Tags: []string{"other"}}); e != nil {
		t.Fatal(e)
	}
	page, e := s.List(p, Filter{Status: "all"})
	if e != nil || len(page.Cards) != 0 {
		t.Fatal(page, e)
	}
	// Another registration can explicitly reuse the same empty scope before
	// any cards are assigned. No duplicate tag name or forced rename.
	originalClient := cid
	cid, e = s.oauthRegister("Google", []string{redirect}, "gemini", "none", "")
	if e != nil {
		t.Fatal(e)
	}
	scope = oauthScope
	path, id = authorize()
	w = req("GET", path, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `value="default_existing" checked`) ||
		!strings.Contains(w.Body.String(), "existing and future cards") ||
		strings.Contains(w.Body.String(), `name="tag" value="other" checked`) ||
		strings.Contains(w.Body.String(), `name="write" value="1" checked`) {
		t.Fatal(w.Code, w.Body)
	}
	// A stale new-tag submission cannot turn into an existing-tag grant.
	w = post(url.Values{"request": {id}, "decision": {"authorize"}, "access": {"default_new"}})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `role="alert"`) ||
		!strings.Contains(w.Body.String(), `value="default_existing" checked`) {
		t.Fatal(w.Code, w.Body)
	}
	w = post(url.Values{"request": {id}, "decision": {"authorize"}, "access": {"default_existing"}, "tag": {"other"}, "new_tag": {"unused"}, "write": {"1"}})
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	cb, _ = url.Parse(w.Header().Get("Location"))
	reused, e := s.exchangeOAuth(cb.Query().Get("code"), cid, redirect, verifier, a.resourceURL())
	if e != nil || reused.Scope != oauthScope {
		t.Fatal(e, reused.Scope)
	}
	reusedPrincipal, reusedWrite, e := a.authenticateMCP(reused.Access)
	if e != nil || !reusedWrite || reusedPrincipal.Name != "OAuth: Gemini" {
		t.Fatal(e, reusedPrincipal.Name)
	}
	page, e = s.List(reusedPrincipal, Filter{Status: "all"})
	if e != nil || len(page.Cards) != 0 {
		t.Fatal(page, e)
	}
	_, id = authorize()
	// Both standalone grant tags and real card tags collide with creation.
	for _, tag := range []string{"agent:gemini", "other"} {
		w = post(url.Values{"request": {id}, "decision": {"authorize"}, "access": {"new"}, "new_tag": {tag}})
		if w.Code != 200 || !strings.Contains(w.Body.String(), "unused access tag") {
			t.Fatal(w.Code, w.Body)
		}
	}
	w = post(url.Values{"request": {id}, "decision": {"deny"}})
	if w.Code != 303 || !strings.Contains(w.Header().Get("Location"), "access_denied") {
		t.Fatal(w.Code, w.Body)
	}
	card, e := s.Put(owner, Put{Title: "Scoped later", Tags: []string{"agent:gemini"}})
	if e != nil {
		t.Fatal(e)
	}
	page, e = s.List(p, Filter{Status: "all"})
	if e != nil || len(page.Cards) != 1 || page.Cards[0].ID != card.ID {
		t.Fatal(page, e)
	}
	page, e = s.List(reusedPrincipal, Filter{Status: "all"})
	if e != nil || len(page.Cards) != 1 || page.Cards[0].ID != card.ID {
		t.Fatal(page, e)
	}
	if e = s.revokeOAuth(tokens.Refresh, originalClient, a.resourceURL()); e != nil {
		t.Fatal(e)
	}
	if _, _, e = a.authenticateMCP(tokens.Access); e == nil {
		t.Fatal("revoked access remains")
	}
	var stored int
	if e = s.db.QueryRow("SELECT count(*) FROM agent_tags WHERE agent_id=? AND tag=?", p.ID, "agent:gemini").Scan(&stored); e != nil || stored != 1 {
		t.Fatal("durable tag scope missing after revocation", stored, e)
	}
	tags, e = s.oauthTags()
	if e != nil || !contains(tags, "agent:gemini") {
		t.Fatal("tag definition lost after revocation", tags, e)
	}
}
