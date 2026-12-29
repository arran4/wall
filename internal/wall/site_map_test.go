package wall

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCanonicalSettingsPagesAndLegacyAliases(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-menu-password"); e != nil {
		t.Fatal(e)
	}
	tok, _, e := s.Login("synthetic-menu-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	handler := app.Handler()
	req := func(path, method string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://example.test"+path, nil)
		if auth {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, page := range settingsPages {
		for _, path := range []string{page.Path, page.Legacy} {
			if path == "" {
				continue
			}
			if loginDestination(path) != path {
				t.Fatalf("sign-in resume rejected %s", path)
			}
			w := req(path, http.MethodGet, true)
			if w.Code != 200 {
				t.Fatal(path, w.Code, w.Body.String())
			}
			if page.View != "settings" && !strings.Contains(w.Body.String(), `aria-label="Settings breadcrumb"`) {
				t.Fatal("missing breadcrumb", path)
			}
			w = req(path, http.MethodGet, false)
			if w.Code == 200 {
				t.Fatal("unauthenticated page opened", path)
			}
		}
	}
	w := req(settingsHomePath, http.MethodGet, true)
	for _, page := range settingsPages {
		if page.View != "settings" && !strings.Contains(w.Body.String(), `href="`+page.Path+`"`) {
			t.Fatal("settings menu missing", page)
		}
	}
	if strings.Contains(w.Body.String(), `href="/account"`) || !strings.Contains(w.Body.String(), `href="/groups"`) {
		t.Fatal("menu route drift")
	}
	if w = req(settingsAccountPath, http.MethodPost, true); w.Code != http.StatusMethodNotAllowed {
		t.Fatal("canonical alias exposed new account mutation", w.Code)
	}
	if loginDestination("/settings/account/passkeys/begin") != "/" || loginDestination("/settings/not-a-route") != "/" {
		t.Fatal("expanded sign-in allowlist")
	}
}
