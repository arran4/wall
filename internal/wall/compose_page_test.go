package wall

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestGlobalComposeUsesValidatedOriginAndNativeForm(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	tok, sess, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	context := queueOrigin{Search: "=Status(blocked)", Name: "Blocked", Path: "/"}
	path := "/new?" + (url.Values{"context": {context.token()}}).Encode()
	req := func(method, path string, form url.Values, auth, fragment bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://example.test"+path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://example.test")
		if auth {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
		}
		if fragment {
			r.Header.Set("X-Wall-Fragment", "1")
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	if w := req("GET", path, nil, false, false); w.Code != 303 {
		t.Fatal(w.Code)
	}
	for _, fragment := range []bool{false, true} {
		w := req("GET", path, nil, true, fragment)
		if w.Code != 200 || strings.Count(w.Body.String(), `action="/cards"`) != 1 || !strings.Contains(w.Body.String(), "Back to Blocked") || !strings.Contains(w.Body.String(), `name="compose_context"`) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	w := req("POST", "/cards", url.Values{"csrf": {sess.CSRF}, "title": {"Native new discussion"}, "body": {"Initial evidence"}, "compose_context": {context.token()}}, true, false)
	loc, e := url.Parse(w.Header().Get("Location"))
	if e != nil || w.Code != 303 {
		t.Fatal(w.Code, w.Header(), e)
	}
	if loc.Query().Has("origin") {
		t.Fatal("native capture redirect exposed origin", loc)
	}
	id := strings.TrimPrefix(loc.Path, "/cards/")
	r := httptest.NewRequest("GET", "https://example.test"+loc.Path, nil)
	r.Header.Set("X-Wall-Fragment", "1")
	r.Header.Set("X-Wall-Origin", context.token())
	r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
	fragment := httptest.NewRecorder()
	app.Handler().ServeHTTP(fragment, r)
	if fragment.Code != 200 || !strings.Contains(fragment.Body.String(), "Back to Blocked") {
		t.Fatal(fragment.Code)
	}
	thread, e := s.Get(owner, id, 0, 2)
	if e != nil || len(thread.Posts) != 1 || thread.Posts[0].Body != "Initial evidence" {
		t.Fatal(thread, e)
	}
}
