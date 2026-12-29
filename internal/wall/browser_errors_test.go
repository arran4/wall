package wall

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestBrowserErrorResponsesPreserveStatusPolicyAndVersion(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	cookie, session, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	card, e := s.Put(owner, Put{Title: "Synthetic private card"})
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test", Version: "v9.8.7-test"})
	if e != nil {
		t.Fatal(e)
	}
	handler := app.Handler()
	request := func(method, path, body, origin string, logged bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if logged {
			req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	good := url.Values{"csrf": {session.CSRF}}.Encode()
	for _, c := range []struct {
		name, method, path, body, origin string
		logged                           bool
		status                           int
	}{
		{"missing route", "GET", "/missing", "", "", true, 404},
		{"missing card", "GET", "/cards/missing", "", "", true, 404},
		{"method", "POST", "/cards/" + card.ID, good, "http://example.test", true, 405},
		{"login required", "POST", "/cards", good, "http://example.test", false, 401},
		{"bad origin", "POST", "/cards", good, "null", true, 403},
		{"bad csrf", "POST", "/cards", "csrf=bad", "http://example.test", true, 403},
		{"malformed form", "POST", "/cards", "csrf=%ZZ", "http://example.test", true, 400},
		{"stale card", "POST", "/cards/" + card.ID + "/done", good + "&expected_revision=999", "http://example.test", true, 409},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := request(c.method, c.path, c.body, c.origin, c.logged)
			if w.Code != c.status || !strings.Contains(w.Header().Get("Content-Type"), "text/html") || !strings.Contains(w.Body.String(), "data-wall-error") || !strings.Contains(w.Body.String(), ">Wall</a> v9.8.7-test") {
				t.Fatalf("status=%d headers=%v body=%s", w.Code, w.Header(), w.Body)
			}
			if w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") || w.Header().Get("Referrer-Policy") != "same-origin" {
				t.Fatal("security headers lost", w.Header())
			}
			if strings.Contains(w.Body.String(), "Synthetic private card") || strings.Contains(w.Body.String(), "csrf=%ZZ") {
				t.Fatal("private request/card content reflected")
			}
			if c.status == 405 && !strings.Contains(w.Header().Get("Allow"), "GET") {
				t.Fatal("Allow missing", w.Header())
			}
		})
	}
	app.nextLogin = time.Now().Add(time.Minute)
	w := request("POST", "/login", "password=wrong", "http://example.test", false)
	if w.Code != 429 || w.Header().Get("Retry-After") != "1" || !strings.Contains(w.Body.String(), ">Wall</a> v9.8.7-test") {
		t.Fatal(w.Code, w.Header())
	}
	app.nextLogin = time.Time{}
	w = request("POST", "/login", "password=wrong", "http://example.test", false)
	if w.Code != 401 || !strings.Contains(w.Header().Get("Content-Type"), "text/html") || !strings.Contains(w.Body.String(), "Incorrect sign-in credentials") || !strings.Contains(w.Body.String(), ">Wall</a> v9.8.7-test") {
		t.Fatal(w.Code, w.Header())
	}
	// Binary endpoints and MCP authentication/health keep protocol responses.
	for _, c := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/mcp", 401}, {"GET", "/images/missing", 404}, {"GET", "/assets/missing.js", 404}, {"GET", "/healthz", 200}, {"POST", "/healthz", 405}, {"GET", "/ws", 403},
	} {
		w := request(c.method, c.path, "", "", false)
		if w.Code != c.status || strings.Contains(w.Header().Get("Content-Type"), "text/html") || strings.Contains(w.Body.String(), ">Wall</a> v9.8.7-test") {
			t.Fatal(c, w.Code, w.Header(), w.Body.String())
		}
	}
	for _, status := range []int{422, 500} {
		w = httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/synthetic", nil)
		if status == 500 {
			app.browserFail(w, req, errors.New("private storage exception token"))
		} else {
			app.browserError(w, req, status, "")
		}
		if w.Code != status || strings.Contains(w.Body.String(), "private storage exception token") || !strings.Contains(w.Body.String(), ">Wall</a> v9.8.7-test") {
			t.Fatal(status, w.Code, w.Body.String())
		}
	}
}

func TestBrowserRenderFailureUsesSafeFallbackFooter(t *testing.T) {
	s, _ := newStore(t)
	app, e := NewApp(s, Config{BaseURL: "http://example.test", BootstrapToken: "synthetic-test-bootstrap-token", Version: "v9.8.7-test"}, fstest.MapFS{"page.gohtml": {Data: []byte("{{.Nonexistent}}")}})
	if e != nil {
		t.Fatal(e)
	}
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login", nil))
	if w.Code != 500 || !strings.Contains(w.Header().Get("Content-Type"), "text/html") || !strings.Contains(w.Body.String(), ">Wall</a> v9.8.7-test") || strings.Contains(w.Body.String(), "Nonexistent") {
		t.Fatal(w.Code, w.Header(), w.Body.String())
	}
}

func TestFooterReleaseLinks(t *testing.T) {
	for _, tc := range []struct {
		version, releaseURL string
	}{
		{"v0.0.6", "https://github.com/arran4/wall/releases/tag/v0.0.6"},
		{"dev", ""},
		{"v0.0.6-next", ""},
		{"v01.0.6", ""},
		{"v0.0.6/other", ""},
		{"<unsafe>", ""},
	} {
		t.Run(tc.version, func(t *testing.T) {
			s, _ := newStore(t)
			app, e := NewApp(s, Config{BaseURL: "http://example.test", BootstrapToken: "synthetic-test-bootstrap-token", Version: tc.version})
			if e != nil {
				t.Fatal(e)
			}
			w := httptest.NewRecorder()
			app.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login", nil))
			body := w.Body.String()
			if w.Code != 200 || !strings.Contains(body, `<footer><a href="https://github.com/arran4/wall">Wall</a> `) || strings.Contains(body, "Self-hosted work queue") {
				t.Fatal(w.Code, body)
			}
			if got := (pageData{Version: tc.version}).ReleaseURL(); got != tc.releaseURL {
				t.Fatal(got)
			}
			if tc.releaseURL != "" {
				if !strings.Contains(body, `href="`+tc.releaseURL+`">`+tc.version+`</a>`) {
					t.Fatal(body)
				}
			} else if strings.Contains(body, "/releases/tag/") {
				t.Fatal(body)
			}
		})
	}
}
