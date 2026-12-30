package wall

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoginDestinationValidation(t *testing.T) {
	card := "/cards/" + strings.Repeat("a", 32)
	for _, v := range []string{"https://evil.invalid", "//evil.invalid", "/\\evil.invalid", "/%2f%2fevil.invalid", "/%5cevil.invalid", "/cards/../login", "/oauth/consent?request=secret", "/login?next=//evil.invalid", "/cards/" + strings.Repeat("a", 32) + "?after=%0d%0aLocation:evil"} {
		if got := loginDestination(v); got != "/" {
			t.Fatalf("unsafe destination %q: %q", v, got)
		}
	}
	if got := loginDestination(card + "?after=3&token=not-retained"); got != card+"?after=3" {
		t.Fatal(got)
	}
	replacement := card + "/posts/42/replacement"
	if got := loginDestination(replacement + "?discussion_after=3&before=50&token=discard"); got != replacement+"?before=50&discussion_after=3" {
		t.Fatal(got)
	}
	if got := loginDestination(card + "/posts/../replacement"); got != "/" {
		t.Fatal(got)
	}
	if got := loginDestination("/?view=blocked&q=some+text"); got != "/?q=some+text&view=blocked" {
		t.Fatal(got)
	}
}

func TestRememberSessionAndDeepLink(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	dbPath := filepath.Join(t.TempDir(), "wall.sqlite")
	db, e := sql.Open("sqlite", dbPath)
	if e != nil {
		t.Fatal(e)
	}
	s, e := OpenStore(db, func() time.Time { return now })
	if e != nil {
		t.Fatal(e)
	}
	const password = "synthetic-owner-password"
	if e = s.BootstrapAccount("fixture", password); e != nil {
		t.Fatal(e)
	}
	const base = "https://wall.example.invalid"
	app, e := NewApp(s, Config{BaseURL: base, CookieSecure: true, RememberDuration: 30 * 24 * time.Hour})
	if e != nil {
		t.Fatal(e)
	}
	h := app.Handler()
	created, e := s.Put(owner, Put{Title: "Synthetic deep link", Status: "inbox"})
	if e != nil {
		t.Fatal(e)
	}
	card := "/cards/" + created.ID + "?after=3"
	call := func(method, path string, fields url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, base+path, strings.NewReader(fields.Encode()))
		r.Header.Set("Origin", base)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := call("GET", card, nil)
	loc, e := url.Parse(w.Header().Get("Location"))
	if e != nil || w.Code != 303 || loc.Path != "/login" || loc.Query().Get("next") != card {
		t.Fatal(w.Code, loc, e)
	}
	page := call("GET", loc.RequestURI(), nil)
	if !strings.Contains(page.Body.String(), `name="next" value="`+card+`"`) {
		t.Fatal("missing deep-link form state")
	}
	login := func(remember bool, next string) *http.Cookie {
		app.nextLogin = time.Time{}
		fields := url.Values{"username": {"fixture"}, "password": {password}, "next": {next}}
		if remember {
			fields.Set("remember", "1")
		}
		w := call("POST", "/login", fields)
		if w.Code != 303 || w.Header().Get("Location") != loginDestination(next) {
			t.Fatal(w.Code, w.Header().Get("Location"), w.Body.String())
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatal(cookies)
		}
		c := cookies[0]
		if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
			t.Fatal("cookie flags")
		}
		return c
	}
	short := login(false, card)
	long := login(true, card)
	bad := login(false, "//evil.invalid")
	// Simulate a top-level cross-site GET with the cookie a Lax browser sends.
	req := httptest.NewRequest(http.MethodGet, base+card, nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.AddCookie(long)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Synthetic deep link") {
		t.Fatal(w.Code, w.Body.String())
	}
	// Cookie delivery never substitutes for the origin and CSRF checks on a write.
	req = httptest.NewRequest(http.MethodPost, base+"/cards/"+created.ID+"/read", nil)
	req.Header.Set("Origin", "https://other.invalid")
	req.AddCookie(long)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal("cross-site POST accepted", w.Code)
	}
	if short.MaxAge != int(sessionLifetime/time.Second) || long.MaxAge != int(30*24*time.Hour/time.Second) {
		t.Fatal("wrong cookie lifetime")
	}
	s.Logout(bad.Value)
	if _, e = s.Session(bad.Value); e == nil {
		t.Fatal("logout failed")
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	db, e = sql.Open("sqlite", dbPath)
	if e != nil {
		t.Fatal(e)
	}
	s, e = OpenStore(db, func() time.Time { return now })
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	now = now.Add(13 * time.Hour)
	if _, e = s.Session(short.Value); e == nil {
		t.Fatal("regular session accepted after expiry")
	}
	active, e := s.Session(long.Value)
	if e != nil {
		t.Fatal("remember lost on restart", e)
	}
	_, e = s.ChangeAccount(active, password, "fixture", "synthetic-replacement-password", "synthetic-replacement-password")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Session(long.Value); e == nil {
		t.Fatal("credential rotation retained remember session")
	}
}
