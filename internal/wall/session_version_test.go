package wall

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func TestWebSessionVersionChangePreservesAgents(t *testing.T) {
	s, _ := newStore(t)
	const username, password = "fixture", "synthetic-password"
	if err := s.BootstrapAccount(username, password); err != nil {
		t.Fatal(err)
	}
	log := func(lifetime time.Duration) string {
		t.Helper()
		token, _, err := s.loginAccountFor(username, password, lifetime)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	legacy := log(sessionLifetime)
	_, direct := agent(t, s, "Synthetic", "pilot:direct")
	redirect := "https://chatgpt.com/connector_platform_oauth_redirect"
	resource := "https://example.test/mcp"
	client, err := s.oauthRegister("Fixture", []string{redirect}, "legacy", "none", "")
	if err != nil {
		t.Fatal(err)
	}
	verifier := strings.Repeat("v", 43)
	request, err := s.oauthRequest(oauthRequest{Client: client, Redirect: redirect, Resource: resource, Scope: oauthScope, Challenge: pkce(verifier)})
	if err != nil {
		t.Fatal(err)
	}
	_, code, err := s.oauthConsent(request, nil, "pilot:oauth", true, true, false)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := s.exchangeOAuth(code, client, redirect, verifier, resource)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	start := func(version string) {
		t.Helper()
		i, err := NewInstallation(s, Config{BaseURL: "https://example.test", CookieSecure: true, Version: version}, dir)
		if err != nil {
			t.Fatal(err)
		}
		if err = i.Close(); err != nil {
			t.Fatal(err)
		}
	}
	gone := func(token string) {
		t.Helper()
		if _, err := s.Session(token); err == nil {
			t.Fatal("obsolete browser session remains active")
		}
	}
	start("v0.0.9")
	gone(legacy)
	short, long := log(sessionLifetime), log(DefaultRememberDuration)
	start("v0.0.9")
	for _, tok := range []string{short, long} {
		if _, err = s.Session(tok); err != nil {
			t.Fatal("same-version restart", err)
		}
	}
	start("v0.0.10")
	gone(short)
	gone(long)
	newToken := log(DefaultRememberDuration)
	start("v0.0.9")
	gone(short)
	gone(long)
	gone(newToken)
	if _, err = s.Authenticate(direct); err != nil {
		t.Fatal("direct agent grant", err)
	}
	if _, write, err := s.authenticateOAuth(tokens.Access, resource); err != nil || !write {
		t.Fatal("OAuth access", err)
	}
	if _, err = s.refreshOAuth(tokens.Refresh, client, resource, "", false); err != nil {
		t.Fatal("OAuth refresh", err)
	}
}

func TestConditionalLoginFactorPrompt(t *testing.T) {
	s, now := newStore(t)
	const username, password, base = "fixture", "synthetic-password", "https://example.test"
	if err := s.BootstrapAccount(username, password); err != nil {
		t.Fatal(err)
	}
	a, err := NewApp(s, Config{BaseURL: base, CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	h := a.Handler()
	request := func(method, path string, fields url.Values) *httptest.ResponseRecorder {
		a.nextLogin = time.Time{}
		r := httptest.NewRequest(method, base+path, strings.NewReader(fields.Encode()))
		r.Header.Set("Origin", base)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	initial := request("GET", "/login", nil)
	if initial.Code != 200 || strings.Contains(initial.Body.String(), `name="factor"`) {
		t.Fatal("unenrolled factor displayed")
	}
	fields := url.Values{"username": {username}, "password": {password}, "remember": {"1"}, "next": {"/?q=fixture"}}
	if w := request("POST", "/login", fields); w.Code != 303 {
		t.Fatal(w.Code)
	}
	_, session, err := s.LoginAccount(username, password)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := s.beginTOTP(session, password)
	if err != nil {
		t.Fatal(err)
	}
	code, err := totp.GenerateCode(secret, *now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.activateTOTP(session, code); err != nil {
		t.Fatal(err)
	}
	if w := request("GET", "/login", nil); strings.Contains(w.Body.String(), `name="factor"`) {
		t.Fatal("factor enrollment disclosed before first-factor proof")
	}
	fields.Set("password", "wrong")
	if w := request("POST", "/login", fields); w.Code != 401 || strings.Contains(w.Body.String(), `name="factor"`) {
		t.Fatal("factor enrollment disclosed on bad password", w.Code)
	}
	fields.Set("password", password)
	w := request("POST", "/login", fields)
	body := w.Body.String()
	if w.Code != 401 || len(w.Result().Cookies()) != 0 || !strings.Contains(body, `name="factor" required`) || !strings.Contains(body, `name="username" value="fixture"`) || !strings.Contains(body, `name="next" value="/?q=fixture"`) || !strings.Contains(body, `value="1" checked`) {
		t.Fatal("missing second-factor prompt/context", w.Code, body)
	}
	fields.Set("factor", "bad")
	if w = request("POST", "/login", fields); w.Code != 401 || !strings.Contains(w.Body.String(), `name="factor" required`) {
		t.Fatal("retry lost factor prompt", w.Code)
	}
	*now = now.Add(30 * time.Second)
	code, err = totp.GenerateCode(secret, *now)
	if err != nil {
		t.Fatal(err)
	}
	fields.Set("factor", code)
	w = request("POST", "/login", fields)
	if w.Code != 303 || w.Header().Get("Location") != "/?q=fixture" || len(w.Result().Cookies()) != 1 || w.Result().Cookies()[0].MaxAge != int(DefaultRememberDuration/time.Second) {
		t.Fatal("valid second factor failed", w.Code, w.Header())
	}
	if w = request("POST", "/login", fields); w.Code != 401 {
		t.Fatal("factor replay accepted")
	}
}
