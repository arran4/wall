package wall

import (
	"encoding/json"
	"github.com/pquerna/otp/totp"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestCLIDeviceAuthorization(t *testing.T) {
	s, now := newStore(t)
	const user = "fixture"
	const pass = "synthetic-password-123"
	const base = "https://example.test"
	if err := s.BootstrapAccount(user, pass); err != nil {
		t.Fatal(err)
	}
	cookie, session, err := s.LoginAccount(user, pass)
	if err != nil {
		t.Fatal(err)
	}
	card, err := s.Put(owner, Put{Title: "Selected card", Status: "inbox"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewApp(s, Config{BaseURL: base, CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	h := a.Handler()
	request := func(method, path, body, typ, origin string, browser bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, base+path, strings.NewReader(body))
		if typ != "" {
			r.Header.Set("Content-Type", typ)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if browser {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	get := func(path string, browser bool) *httptest.ResponseRecorder {
		return request("GET", path, "", "", "", browser)
	}
	post := func(path, body string) *httptest.ResponseRecorder {
		return request("POST", path, body, "application/json", "", false)
	}
	start := func() (code, verifier string) {
		t.Helper()
		w := post("/api/v1/cli/device/start", "{}")
		if w.Code != 201 {
			t.Fatal(w.Code, w.Body)
		}
		var v map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if v["verification_url"] != base+"/cli-login" || v["tenant_id"] != "" {
			t.Fatal(v)
		}
		return v["user_code"].(string), v["device_verifier"].(string)
	}
	exchange := func(verifier string) map[string]string {
		t.Helper()
		w := post("/api/v1/cli/device/exchange", `{"device_verifier":"`+verifier+`"}`)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		var v map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if w := get("/cli-login", false); w.Code != 303 || w.Header().Get("Location") != "/login?next=%2Fcli-login" {
		t.Fatal(w.Code, w.Header())
	}
	if w := get("/login?next=%2Fcli-login", false); w.Code != 200 || !strings.Contains(w.Body.String(), `name="next" value="/cli-login"`) {
		t.Fatal(w.Code, w.Body)
	}
	if w := get("/cli-login", true); w.Code != 200 || !strings.Contains(w.Body.String(), "Authorize Wall CLI") {
		t.Fatal(w.Code, w.Body)
	}
	if w := request("POST", "/api/v1/cli/device/start", "{}", "application/json", base, false); w.Code != 400 {
		t.Fatal(w.Code)
	}
	code, verifier := start()
	if v := exchange(verifier); v["state"] != "pending" || v["token"] != "" {
		t.Fatal(v)
	}
	if v := exchange(strings.Repeat("a", 64)); v["state"] != "expired" {
		t.Fatal(v)
	}
	var codeHash, verifierHash string
	if e := s.db.QueryRow("SELECT code_hash,verifier_hash FROM cli_device_logins").Scan(&codeHash, &verifierHash); e != nil || codeHash != hash(code) || verifierHash != hash(verifier) {
		t.Fatal(e)
	}
	form := url.Values{"csrf": {session.CSRF}, "name": {"Desktop"}, "code": {code}, "current": {pass}, "scope": {"card"}, "card_id": {card.ID}, "days": {"30"}, "permission": {"append"}, "decision": {"approve"}}
	consent := func(origin string, browser bool) *httptest.ResponseRecorder {
		a.nextLogin = time.Time{}
		return request("POST", "/cli-login", form.Encode(), "application/x-www-form-urlencoded", origin, browser)
	}
	if w := consent(base, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := consent("https://other.test", true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	form.Set("csrf", "bad")
	if w := consent(base, true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	form.Set("csrf", session.CSRF)
	if w := consent(base, true); w.Code != 400 {
		t.Fatal("approval without lookup accepted", w.Code)
	}
	form.Set("decision", "lookup")
	if w := consent(base, true); w.Code != 200 || !strings.Contains(w.Body.String(), "Step 2 of 2") {
		t.Fatal("lookup failed", w.Code)
	}
	form.Set("decision", "approve")
	form.Set("current", "wrong")
	if w := consent(base, true); w.Code != 400 {
		t.Fatal(w.Code)
	}
	form.Set("current", pass)
	form.Set("scope", "all")
	if w := consent(base, true); w.Code != 400 {
		t.Fatal("scope broadened", w.Code)
	}
	form.Set("scope", "card")
	if w := consent(base, true); w.Code != 200 || strings.Contains(w.Body.String(), cliTokenPrefix) {
		t.Fatal(w.Code, w.Body)
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM owner_cli_tokens").Scan(&n); err != nil || n != 0 {
		t.Fatal("premature issuance", n, err)
	}
	v := exchange(verifier)
	if v["state"] != "approved" || v["token"] == "" {
		t.Fatal("exchange failed")
	}
	grant, err := s.authenticateCLI(v["token"])
	if err != nil || grant.CardID != card.ID {
		t.Fatal(grant, err)
	}
	if v := exchange(verifier); v["state"] != "expired" || v["token"] != "" {
		t.Fatal("replay")
	}
	if _, _, err := a.authenticateMCP(v["token"]); err == nil {
		t.Fatal("agent scope amplification")
	}
	if err := s.revokeCLISelf(v["token"]); err != nil {
		t.Fatal(err)
	}
	code, verifier = start()
	form.Set("code", code)
	form.Set("decision", "lookup")
	if w := consent(base, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	form.Set("decision", "deny")
	if w := consent(base, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if v := exchange(verifier); v["state"] != "denied" || v["token"] != "" {
		t.Fatal(v)
	}
	_, verifier = start()
	if w := post("/api/v1/cli/device/cancel", `{"device_verifier":"`+verifier+`"}`); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if v := exchange(verifier); v["state"] != "expired" {
		t.Fatal(v)
	}
	_, verifier = start()
	*now = now.Add(11 * time.Minute)
	if v := exchange(verifier); v["state"] != "expired" {
		t.Fatal(v)
	}
}

func TestCLIDeviceMFAAndTenantBoundary(t *testing.T) {
	const pass = "synthetic-password-123"
	const base = "https://example.test"
	first, _ := newStore(t)
	second, now := newStore(t)
	for s, name := range map[*Store]string{first: "first", second: "second"} {
		if err := s.BootstrapAccount(name, pass); err != nil {
			t.Fatal(err)
		}
	}
	firstCookie, _, err := first.LoginAccount("first", pass)
	if err != nil {
		t.Fatal(err)
	}
	_, session, err := second.LoginAccount("second", pass)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := second.beginTOTP(session, pass)
	if err != nil {
		t.Fatal(err)
	}
	factor, err := totp.GenerateCode(secret, *now)
	if err != nil {
		t.Fatal(err)
	}
	cookie, _, err := second.activateTOTP(session, factor)
	if err != nil {
		t.Fatal(err)
	}
	session, err = second.Session(cookie)
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(30 * time.Second)
	factor, err = totp.GenerateCode(secret, *now)
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewApp(first, Config{BaseURL: base, CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	tenant := strings.Repeat("a", 32)
	prefix := "/t/" + tenant
	b, err := NewApp(second, Config{BaseURL: base, TenantID: tenant, CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	boundary, err := newTenantBoundary(a, map[string]*App{tenant: b})
	if err != nil {
		t.Fatal(err)
	}
	install := &Installation{first: a, boundary: boundary}
	h := install.Handler()
	req := func(method, path, body, cookie string, jsonBody bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, base+path, strings.NewReader(body))
		if jsonBody {
			r.Header.Set("Content-Type", "application/json")
		} else {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", base)
		}
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := req("GET", "/login?next=%2Fcli-login", "", cookie, false); w.Code != 200 || !strings.Contains(w.Body.String(), "Sign in") {
		t.Fatal("first tenant session loop", w.Code)
	}
	if w := req("GET", prefix+"/cli-login", "", firstCookie, false); w.Code != 303 || !strings.HasPrefix(w.Header().Get("Location"), prefix+"/login?") {
		t.Fatal("wrong tenant session", w.Code, w.Header())
	}
	w := req("POST", prefix+"/api/v1/cli/device/start", "{}", "", true)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body)
	}
	var challenge map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &challenge); err != nil {
		t.Fatal(err)
	}
	if challenge["tenant_id"] != tenant || challenge["verification_url"] != base+prefix+"/cli-login" {
		t.Fatal(challenge)
	}
	code := challenge["user_code"].(string)
	verifier := challenge["device_verifier"].(string)
	form := url.Values{"csrf": {session.CSRF}, "code": {code}, "decision": {"approve"}, "current": {pass}, "name": {"Second CLI"}, "scope": {"all"}, "days": {"30"}, "permission": {"append"}}
	consent := func(cookie string) *httptest.ResponseRecorder {
		b.nextLogin = time.Time{}
		return req("POST", prefix+"/cli-login", form.Encode(), cookie, false)
	}
	if w := consent(firstCookie); w.Code != 401 {
		t.Fatal(w.Code)
	}
	form.Set("decision", "lookup")
	if w := consent(cookie); w.Code != 200 {
		t.Fatal("tenant review failed", w.Code)
	}
	form.Set("decision", "approve")
	if w := consent(cookie); w.Code != 400 {
		t.Fatal("missing MFA accepted", w.Code)
	}
	form.Set("factor", factor)
	if w := consent(cookie); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	body := `{"device_verifier":"` + verifier + `"}`
	if w := req("POST", "/api/v1/cli/device/exchange", body, "", true); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"expired"`) {
		t.Fatal("cross-tenant exchange", w.Code)
	}
	w = req("POST", prefix+"/api/v1/cli/device/exchange", body, "", true)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	var out map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["state"] != "approved" || out["tenant_id"] != tenant {
		t.Fatal("tenant mismatch")
	}
	if _, err := first.authenticateCLI(out["token"]); err == nil {
		t.Fatal("cross tenant grant")
	}
	if _, err := second.authenticateCLI(out["token"]); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", base+"/api/v1/cli/identity", nil)
	r.Header.Set("Authorization", "Bearer "+out["token"])
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), tenant) || strings.Contains(w.Body.String(), out["token"]) {
		t.Fatal("bearer tenant route", w.Code)
	}
}

func TestTypedCLIDeviceRequestShortConsentAndNarrowing(t *testing.T) {
	s, now := newStore(t)
	const password = "synthetic-password-123"
	if e := s.BootstrapAccount("fixture", password); e != nil {
		t.Fatal(e)
	}
	_, session, e := s.LoginAccount("fixture", password)
	if e != nil {
		t.Fatal(e)
	}
	c, e := s.Put(owner, Put{Title: "Requested card", Status: "inbox"})
	if e != nil {
		t.Fatal(e)
	}
	request := cliDeviceDetails{Scope: "card", CardID: c.ID, Name: "Requested device", Permission: "append_read", Minutes: 60}
	code, verifier, _, e := s.beginRequestedCLIDevice(&request)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.consentReviewedCLIDevice(session, code, "approve", "", "", request); e == nil {
		t.Fatal("consent without review")
	}
	r, e := s.reviewCLIDevice(session, code)
	if e != nil || r.CardTitle != "Requested card" || r.Requested == nil || *r.Requested != request {
		t.Fatal(r, e)
	}
	wrong := request
	wrong.Scope = "all"
	wrong.CardID = ""
	if e = s.consentReviewedCLIDevice(session, code, "approve", password, "", wrong); e == nil {
		t.Fatal("widened card request")
	}
	wrong = request
	wrong.Minutes = 720
	if e = s.consentReviewedCLIDevice(session, code, "approve", "", "", wrong); e == nil {
		t.Fatal("widened lifetime")
	}
	actual := request
	actual.Minutes = 15
	actual.Permission = "append"
	actual.Name = "Reviewed name"
	if e = s.consentReviewedCLIDevice(session, code, "approve", "", "", actual); e != nil {
		t.Fatal(e)
	}
	token, state, e := s.exchangeCLIDevice(verifier)
	if e != nil || state != "approved" {
		t.Fatal(state, e)
	}
	grant, e := s.authenticateCLI(token)
	if e != nil || grant.Name != actual.Name || grant.CardID != c.ID || grant.Permission != "append" || grant.Expires != now.Add(15*time.Minute).UnixMilli() {
		t.Fatal(grant, e)
	}
	if _, state, e = s.exchangeCLIDevice(verifier); e != nil || state != "expired" {
		t.Fatal("replay", state, e)
	}
	*now = now.Add(16 * time.Minute)
	if _, e = s.authenticateCLI(token); e == nil {
		t.Fatal("expired token")
	}
}
