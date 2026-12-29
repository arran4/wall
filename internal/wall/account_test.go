package wall

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestAccountCredentialTransition(t *testing.T) {
	s, _ := newStore(t)
	const old = "synthetic-old-password"
	const next = "synthetic-new-password"
	if e := s.Bootstrap(old); e != nil {
		t.Fatal(e)
	}
	oldToken, session, e := s.Login(old)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.ChangeAccount(session, old, "fixture", old, old); !errors.Is(e, ErrInvalid) {
		t.Fatal("legacy password retained", e)
	}
	if _, e = s.ChangeAccount(session, "wrong", "fixture", next, next); !errors.Is(e, ErrInvalid) {
		t.Fatal("wrong current password", e)
	}
	if _, e = s.ChangeAccount(session, old, "fixture", next, "mismatch"); !errors.Is(e, ErrInvalid) {
		t.Fatal("mismatch", e)
	}
	if _, e = s.Session(oldToken); e != nil {
		t.Fatal("failed changes revoked session", e)
	}
	if s.AccountName() != "" {
		t.Fatal("failed changes enrolled username")
	}
	// Force the final session write to fail after the password and old sessions
	// have changed inside the transaction; neither change may survive rollback.
	if _, e = s.db.Exec("CREATE TRIGGER fail_session BEFORE INSERT ON sessions BEGIN SELECT RAISE(ABORT,'synthetic failure'); END"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.ChangeAccount(session, old, "fixture", next, next); e == nil {
		t.Fatal("failed session write succeeded")
	}
	if _, e = s.Session(oldToken); e != nil {
		t.Fatal("rollback lost existing session", e)
	}
	if s.AccountName() != "" {
		t.Fatal("rollback left new username")
	}
	if _, e = s.db.Exec("DROP TRIGGER fail_session"); e != nil {
		t.Fatal(e)
	}
	newToken, e := s.ChangeAccount(session, old, "fixture", next, next)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Session(oldToken); e == nil {
		t.Fatal("old session accepted")
	}
	active, e := s.Session(newToken)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.ChangeAccount(session, next, "bad", "synthetic-third-password", "synthetic-third-password"); !errors.Is(e, ErrScope) {
		t.Fatal("stale session accepted", e)
	}
	for _, attempt := range [][2]string{{"", old}, {"fixture", old}, {"", next}, {"other", next}} {
		if _, _, e = s.LoginAccount(attempt[0], attempt[1]); !errors.Is(e, ErrInvalid) {
			t.Fatal("invalid login accepted", e)
		}
	}
	if _, _, e = s.LoginAccount("fixture", next); e != nil {
		t.Fatal(e)
	}
	if _, e = s.ChangeAccount(active, next, "renamed", next, next); e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.LoginAccount("fixture", next); !errors.Is(e, ErrInvalid) {
		t.Fatal("renamed account still accepted", e)
	}
	if _, _, e = s.LoginAccount("renamed", next); e != nil {
		t.Fatal(e)
	}
	if e = s.Bootstrap(old); !errors.Is(e, ErrInvalid) {
		t.Fatal("bootstrap reenabled", e)
	}
}

func TestAccountHTTP(t *testing.T) {
	s, _ := newStore(t)
	const old = "synthetic-old-password"
	const next = "synthetic-new-password"
	if e := s.Bootstrap(old); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login(old)
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://wall.example.invalid"})
	if e != nil {
		t.Fatal(e)
	}
	h := app.Handler()
	call := func(method, path, origin, cookie string, fields url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://wall.example.invalid"+path, strings.NewReader(fields.Encode()))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const origin = "http://wall.example.invalid"
	form := url.Values{"current": {old}, "username": {"fixture"}, "password": {next}, "confirm": {next}, "csrf": {session.CSRF}}
	if w := call("GET", "/account", origin, "", nil); w.Code != 303 {
		t.Fatal(w.Code)
	}
	if w := call("GET", "/account", origin, token, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Choose a username") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("POST", "/account", "http://wrong.invalid", token, form); w.Code != 403 {
		t.Fatal(w.Code)
	}
	form.Set("csrf", "wrong")
	if w := call("POST", "/account", origin, token, form); w.Code != 403 {
		t.Fatal(w.Code)
	}
	form.Set("csrf", session.CSRF)
	if w := call("POST", "/account", origin, token, form); w.Code != 303 || w.Header().Get("Location") != settingsAccountPath {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("GET", "/login", origin, "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "name=\"username\"") || strings.Contains(w.Body.String(), "fixture") {
		t.Fatal(w.Code, w.Body.String())
	}
	app.nextLogin = time.Time{}
	if w := call("POST", "/login", origin, "", url.Values{"password": {old}}); w.Code != 401 {
		t.Fatal(w.Code)
	}
	app.nextLogin = time.Time{}
	if w := call("POST", "/login", origin, "", url.Values{"username": {"fixture"}, "password": {next}}); w.Code != 303 {
		t.Fatal(w.Code)
	}
}

func TestLegacyOwnerMigration(t *testing.T) {
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(schema); e != nil {
		t.Fatal(e)
	}
	const old = "synthetic-old-password"
	h, e := passwordHash(old)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO owner VALUES(1,?)", h); e != nil {
		t.Fatal(e)
	}
	s, e := OpenStore(db)
	if e != nil {
		t.Fatal(e)
	}
	_, session, e := s.Login(old)
	if e != nil {
		t.Fatal("legacy login unavailable", e)
	}
	token, e := s.ChangeAccount(session, old, "fixture", "synthetic-new-password", "synthetic-new-password")
	if e != nil {
		t.Fatal(e)
	}
	s, e = OpenStore(db)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Session(token); e != nil {
		t.Fatal("session lost on restart", e)
	}
	if _, _, e = s.Login(old); !errors.Is(e, ErrInvalid) {
		t.Fatal("legacy password accepted after restart", e)
	}
	if _, _, e = s.LoginAccount("fixture", "synthetic-new-password"); e != nil {
		t.Fatal(e)
	}
}
