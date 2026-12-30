package wall

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestMuseOAuthExactCallback(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Bootstrap("synthetic-password"); err != nil {
		t.Fatal(err)
	}
	tok, session, err := s.Login("synthetic-password")
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	h := a.Handler()
	request := func(method, path, body, content string, signed bool, client, secret string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, a.cfg.BaseURL+path, strings.NewReader(body))
		r.Header.Set("Content-Type", content)
		if signed {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
			r.Header.Set("Origin", a.cfg.BaseURL)
		}
		if client != "" {
			r.SetBasicAuth(client, secret)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	register := func(redirects ...string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]any{"client_name": "Synthetic name", "redirect_uris": redirects, "token_endpoint_auth_method": "client_secret_basic", "scope": "wall:read wall:write offline_access"})
		return request("POST", "/oauth/register", string(b), "application/json", false, "", "")
	}
	for _, redirects := range [][]string{
		{museCallback + "?bad=1"}, {museCallback + "#bad"}, {museCallback + "/"},
		{"https://agent.meta.ai.evil.test/connect/hatch/oauth/callback"}, {"https://agent.meta.ai:443/connect/hatch/oauth/callback"},
		{museCallback, "https://chatgpt.com/connector_platform_oauth_redirect"},
		{"https://chatgpt.com/connector_platform_oauth_redirect", museCallback},
		{"http://localhost:8080/callback"},
	} {
		w := register(redirects...)
		if w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_redirect_uri") || !strings.Contains(w.Body.String(), "error_description") {
			t.Fatal(w.Code, w.Body)
		}
	}
	w := register(museCallback)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body)
	}
	var reg map[string]any
	if err = json.Unmarshal(w.Body.Bytes(), &reg); err != nil {
		t.Fatal(err)
	}
	id, secret := reg["client_id"].(string), reg["client_secret"].(string)
	var provider string
	if err = s.db.QueryRow("SELECT provider FROM oauth_clients WHERE id=?", id).Scan(&provider); err != nil || provider != "muse" {
		t.Fatal(provider, err)
	}
	verifier := strings.Repeat("v", 43)
	q := url.Values{"client_id": {id}, "redirect_uri": {museCallback}, "resource": {a.resourceURL()}, "response_type": {"code"}, "code_challenge": {pkce(verifier)}, "code_challenge_method": {"S256"}, "state": {"fixture"}, "scope": {"wall:read wall:write offline_access"}}
	w = request("GET", "/oauth/authorize?"+q.Encode(), "", "", false, "", "")
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	consentURL := w.Header().Get("Location")
	u, err := url.Parse(consentURL)
	if err != nil {
		t.Fatal(err)
	}
	w = request("GET", consentURL, "", "", true, "", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Authorize Muse") || !strings.Contains(w.Body.String(), "agent:muse (recommended)") {
		t.Fatal(w.Code, w.Body)
	}
	consent := url.Values{"csrf": {session.CSRF}, "request": {u.Query().Get("request")}, "decision": {"authorize"}, "access": {"default_new"}, "write": {"1"}}
	w = request("POST", "/oauth/consent", consent.Encode(), "application/x-www-form-urlencoded", true, "", "")
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	callback, err := url.Parse(w.Header().Get("Location"))
	if err != nil || callback.Scheme+"://"+callback.Host+callback.Path != museCallback {
		t.Fatal(callback, err)
	}
	code := callback.Query().Get("code")
	if code == "" || callback.Query().Get("state") != "fixture" {
		t.Fatal("missing code/state")
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {museCallback}, "resource": {a.resourceURL()}, "code_verifier": {verifier}}
	w = request("POST", "/oauth/token", form.Encode(), "application/x-www-form-urlencoded", false, id, secret)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	var tokens oauthTokens
	if err = json.Unmarshal(w.Body.Bytes(), &tokens); err != nil || tokens.Scope != oauthScope {
		t.Fatal(err, tokens.Scope)
	}
	p, write, err := a.authenticateMCP(tokens.Access)
	if err != nil || !write || p.Owner {
		t.Fatal(p, write, err)
	}
	tags, err := s.grants(p)
	if err != nil || len(tags) != 1 || tags[0] != "agent:muse" {
		t.Fatal(tags, err)
	}
	form = url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens.Refresh}}
	w = request("POST", "/oauth/token", form.Encode(), "application/x-www-form-urlencoded", false, id, secret)
	var next oauthTokens
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &next) != nil || next.Refresh == tokens.Refresh {
		t.Fatal("refresh did not rotate", w.Code)
	}
}
