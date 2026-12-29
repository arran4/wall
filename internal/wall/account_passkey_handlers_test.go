package wall

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestPasskeyChallengeIsolationAndExpiry(t *testing.T) {
	a, clock := newStore(t)
	b, _ := newStore(t)
	for _, s := range []*Store{a, b} {
		if e := s.BootstrapAccount("same-fixture", "synthetic-password-123"); e != nil {
			t.Fatal(e)
		}
	}
	token, sess, e := a.LoginAccount("same-fixture", "synthetic-password-123")
	if e != nil {
		t.Fatal(e)
	}
	_, peer, e := a.LoginAccount("same-fixture", "synthetic-password-123")
	if e != nil {
		t.Fatal(e)
	}
	_, other, e := b.LoginAccount("same-fixture", "synthetic-password-123")
	if e != nil {
		t.Fatal(e)
	}
	rp, e := passkeyRP("https://example.test")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = passkeyRP("http://example.test"); e == nil {
		t.Fatal("insecure remote origin accepted")
	}
	_, id, e := a.beginPasskeyRegister(rp, sess, "synthetic-password-123", "", "Synthetic key")
	if e != nil {
		t.Fatal(e)
	}
	get := func(s *Store, session Session) error {
		tx, e := s.db.Begin()
		if e != nil {
			return e
		}
		defer tx.Rollback()
		_, _, e = s.getPasskeyChallenge(tx, id, "register", hash(session.CSRF), "same-fixture")
		return e
	}
	if e = get(a, sess); e != nil {
		t.Fatal(e)
	}
	if e = get(a, peer); e == nil {
		t.Fatal("challenge crossed sessions")
	}
	if e = get(b, other); e == nil {
		t.Fatal("challenge crossed tenant")
	}
	*clock = clock.Add(6 * time.Minute)
	if e = get(a, sess); e == nil {
		t.Fatal("expired challenge accepted")
	}
	app, e := NewApp(a, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	data := url.Values{"csrf": {sess.CSRF}, "name": {"Origin test"}, "current": {"synthetic-password-123"}}
	request := httptest.NewRequest("POST", "https://example.test/account/passkeys/begin", strings.NewReader(data.Encode()))
	request.Header.Set("Origin", "https://wrong.test")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, request)
	if w.Code != 403 {
		t.Fatal("wrong HTTP origin", w.Code)
	}

	data.Set("csrf", "wrong")
	request = httptest.NewRequest("POST", "https://example.test/account/passkeys/begin", strings.NewReader(data.Encode()))
	request.Header.Set("Origin", "https://example.test")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
	w = httptest.NewRecorder()
	app.Handler().ServeHTTP(w, request)
	if w.Code != 403 {
		t.Fatal("wrong CSRF", w.Code)
	}
	var n int
	if e = a.db.QueryRow("SELECT count(*) FROM account_passkeys").Scan(&n); e != nil || n != 0 {
		t.Fatal(n, e)
	}
}
