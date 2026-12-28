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
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Authorize Gemini") || !strings.Contains(w.Body.String(), "Registered client name: Google") || !strings.Contains(w.Body.String(), `value="allow" disabled`) {
		t.Fatal(w.Code, w.Body)
	}
	w = form("/oauth/consent", url.Values{"csrf": {session.CSRF}, "request": {id}, "decision": {"allow"}}, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "No access tags exist") {
		t.Fatal("empty grant must not consume request or redirect", w.Code, w.Body)
	}
	if _, e = s.Put(owner, Put{Title: "Synthetic", Tags: []string{"pilot:yes"}}); e != nil {
		t.Fatal(e)
	}
	w = request("GET", next.String(), "", "", true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `name="tag" value="pilot:yes" checked`) || strings.Contains(w.Body.String(), `name="write" value="1" checked`) {
		t.Fatal("sole tag default, write opt-in", w.Code, w.Body)
	}
	if _, e = s.Put(owner, Put{Title: "Other", Tags: []string{"pilot:no"}}); e != nil {
		t.Fatal(e)
	}
	w = request("GET", next.String(), "", "", true)
	if w.Code != 200 || strings.Contains(w.Body.String(), `name="tag" value="pilot:yes" checked`) {
		t.Fatal("multiple tags must require choice", w.Code, w.Body)
	}
	w = form("/oauth/consent", url.Values{"csrf": {session.CSRF}, "request": {id}, "decision": {"allow"}, "tag": {"pilot:yes"}, "write": {"1"}}, true)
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
