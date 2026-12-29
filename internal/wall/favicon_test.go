package wall

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFaviconPublicAssetAndPageLinks(t *testing.T) {
	s, _ := newStore(t)
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true, BootstrapToken: "synthetic-favicon-bootstrap-token"})
	if e != nil {
		t.Fatal(e)
	}
	get := func(path, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	w := get("/assets/favicon.svg", "")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/svg+xml" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal(w.Code, w.Header())
	}
	var icon struct {
		XMLName xml.Name
		ViewBox string `xml:"viewBox,attr"`
	}
	if e = xml.Unmarshal(w.Body.Bytes(), &icon); e != nil || icon.XMLName.Space != "http://www.w3.org/2000/svg" || icon.XMLName.Local != "svg" || icon.ViewBox == "" {
		t.Fatal("invalid embedded favicon", icon, e)
	}
	const link = `<link rel="icon" type="image/svg+xml" href="/assets/favicon.svg">`
	w = get("/login", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), link) {
		t.Fatal("public bootstrap missing favicon", w.Code)
	}
	if e = s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	w = get("/login", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), link) {
		t.Fatal("login missing favicon", w.Code)
	}
	token, _, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{"/", "/account", "/synthetic-missing-page"} {
		w = get(path, token)
		if !strings.Contains(w.Body.String(), link) {
			t.Fatalf("%s missing favicon (status %d)", path, w.Code)
		}
	}
}
