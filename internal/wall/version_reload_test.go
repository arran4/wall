package wall

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicRuntimeVersionAvailableWithoutSession(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Bootstrap("synthetic-version-password"); err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true, Version: "v0.1.2"})
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "https://example.test"+path, nil)
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	health := get("/healthz")
	if health.Code != http.StatusOK || health.Body.String() != "ok\n" ||
		health.Header().Get("X-Wall-Version") != "v0.1.2" || health.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(health.Code, health.Header(), health.Body.String())
	}
	page := get("/login")
	if !strings.Contains(page.Body.String(), `data-wall-version="v0.1.2"`) {
		t.Fatal("browser document has no runtime version marker")
	}
	module := get("/assets/version-reload.mjs")
	if module.Code != 200 || !strings.Contains(module.Body.String(), "installVersionReload") {
		t.Fatal("version reload module not served", module.Code)
	}
}
