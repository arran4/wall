package wall

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestLocalDeferDST(t *testing.T) {
	for _, tc := range []struct{ local, zone, want string }{
		{"2027-01-02T08:30", "Australia/Melbourne", "2027-01-01T21:30:00Z"},
		{"2027-07-02T08:30", "Australia/Melbourne", "2027-07-01T22:30:00Z"},
		{"2027-01-02", "Australia/Melbourne", "2027-01-01T13:00:00Z"},
		{"2027-01-02", "", "2027-01-02T00:00:00Z"},
		{"2027-01-02T08:30:01.125", "Asia/Kathmandu", "2027-01-02T02:45:01.125Z"},
	} {
		got, e := parseDeferIn(tc.local, tc.zone)
		want, _ := time.Parse(time.RFC3339Nano, tc.want)
		if e != nil || got != want.UnixMilli() {
			t.Fatal(tc, got, e)
		}
	}
	for _, v := range []string{"2027-10-03T02:30", "2027-04-04T02:30"} {
		if _, e := parseDeferIn(v, "Australia/Melbourne"); !errors.Is(e, ErrInvalid) {
			t.Fatal("unexpected DST wall clock accepted", v, e)
		}
	}
	for _, v := range []string{"Local", "../../etc/passwd", "Australia/NotAZone", ""} {
		if _, e := loadTimezone(v); !errors.Is(e, ErrInvalid) {
			t.Fatal("accepted invalid zone", v, e)
		}
	}
	if got, e := parseDeferIn("", "Australia/Melbourne"); e != nil || got != 0 {
		t.Fatal(got, e)
	}
}

func TestTimezoneFormsAndAutoDetection(t *testing.T) {
	s, _ := newStore(t)
	if loc, set, e := s.userTimezone(owner); e != nil || loc != time.UTC || set {
		t.Fatal(loc, set, e)
	}
	agentPrincipal, _ := agent(t, s, "alpha", "project:a")
	if _, e := s.setUserTimezone(agentPrincipal, "Asia/Tokyo", false); !errors.Is(e, ErrScope) {
		t.Fatal("agent changed owner setting", e)
	}
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	a, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	h := a.Handler()
	req := func(method, path string, form url.Values, logged bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if logged {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		r.Header.Set("Origin", "http://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	auto := url.Values{"timezone": {"Australia/Melbourne"}, "csrf": {session.CSRF}}
	if w := req("POST", "/settings/timezone/auto", auto, false); w.Code == 204 {
		t.Fatal("unauthenticated auto accepted")
	}
	bad := url.Values{"timezone": {"Australia/Melbourne"}, "csrf": {"bad"}}
	if w := req("POST", "/settings/timezone/auto", bad, true); w.Code == 204 {
		t.Fatal("bad CSRF accepted")
	}
	if _, set, e := s.userTimezone(owner); e != nil || set {
		t.Fatal(set, e)
	}
	if w := req("GET", "/settings/timezone", nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), "data-timezone-auto=") || !strings.Contains(w.Body.String(), "Australia/Melbourne") {
		t.Fatal(w.Code)
	}
	if w := req("POST", "/settings/timezone/auto", auto, true); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := req("POST", "/settings/timezone", url.Values{"timezone": {"Asia/Tokyo"}, "csrf": {session.CSRF}}, true); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := req("POST", "/settings/timezone/auto", auto, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if loc, set, e := s.userTimezone(owner); e != nil || !set || loc.String() != "Asia/Tokyo" {
		t.Fatal(loc, set, e)
	}
	if w := req("GET", "/settings/timezone", nil, true); w.Code != 200 || strings.Contains(w.Body.String(), "data-timezone-auto=") {
		t.Fatal(w.Code)
	}
	card, e := s.Put(owner, Put{Title: "Zone test"})
	if e != nil {
		t.Fatal(e)
	}
	form := url.Values{"csrf": {session.CSRF}, "expected_revision": {"1"}, "due_preset": {"custom"}, "due_local": {"2031-01-02T08:30"}, "return_status": {"inbox"}, "return_actor": {"owner"}}
	prefs, e := readScheduleSettings(s.db, owner)
	if e != nil {
		t.Fatal(e)
	}
	form.Set("preference_version", prefs.Version)
	previewToken := scheduleTokenFromResponse(t, req("POST", "/cards/"+card.ID+"/schedule/preview", form, true))
	if w := req("POST", "/cards/"+card.ID+"/schedule", url.Values{"csrf": {session.CSRF}, "schedule_token": {previewToken}}, true); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	thread, e := s.Get(owner, card.ID, 0, 10)
	want, _ := time.Parse(time.RFC3339, "2031-01-01T23:30:00Z")
	if e != nil || thread.Card.DeferUntil != want.UnixMilli() {
		t.Fatal(thread, e)
	}
	if w := req("GET", "/cards/"+card.ID, nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), "2031-01-02T08:30") || !strings.Contains(w.Body.String(), "Asia/Tokyo") {
		t.Fatal(w.Code, w.Body.String())
	}
}
