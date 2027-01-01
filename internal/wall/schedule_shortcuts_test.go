package wall

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

func scheduleTokenFromResponse(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	m := regexp.MustCompile(`name="schedule_token" value="([A-Za-z0-9_.-]+)"`).FindStringSubmatch(w.Body.String())
	if w.Code != 200 || len(m) != 2 {
		t.Fatal(w.Code, w.Body.String())
	}
	return m[1]
}
func TestScheduleShortcutDST(t *testing.T) {
	zone, e := time.LoadLocation("Australia/Melbourne")
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct{ now, calendar, midnight string }{{"2027-10-02T15:00:00Z", "2027-10-03T22:00:00Z", "2027-10-03T13:00:00Z"}, {"2027-04-03T14:00:00Z", "2027-04-04T23:00:00Z", "2027-04-04T14:00:00Z"}} {
		now, e := time.Parse(time.RFC3339, tc.now)
		if e != nil {
			t.Fatal(e)
		}
		d := defaultScheduleShortcuts()
		elapsed, e := d[2].resolve(now, zone)
		if e != nil || elapsed != now.Add(8*time.Hour).UnixMilli() {
			t.Fatal(elapsed, e)
		}
		for i, want := range []string{tc.calendar, tc.midnight} {
			expected, _ := time.Parse(time.RFC3339, want)
			due, e := d[i].resolve(now, zone)
			if e != nil || due != expected.UnixMilli() {
				t.Fatal(tc, i, time.UnixMilli(due).UTC(), e)
			}
		}
	}
	prior, _ := time.Parse(time.RFC3339, "2027-10-02T12:00:00Z")
	fold, _ := time.Parse(time.RFC3339, "2027-04-03T12:00:00Z")
	for _, now := range []time.Time{prior, fold} {
		if _, e := (ScheduleShortcut{Name: "DST", Kind: "calendar", Amount: 1, Clock: "02:30"}).resolve(now, zone); !errors.Is(e, ErrInvalid) {
			t.Fatal(now, e)
		}
	}
	for _, bad := range []ScheduleShortcut{{Name: "bad", Kind: "elapsed", Amount: 0}, {Name: "bad", Kind: "weekday", Weekday: 7, Clock: "09:00"}, {Name: "bad", Kind: "calendar", Amount: 1, Clock: "2:30"}} {
		if validateScheduleShortcuts([]ScheduleShortcut{bad}) == nil {
			t.Fatal(bad)
		}
	}
}
func TestScheduleShortcutSettingsAndConfirmation(t *testing.T) {
	s, clock := newStore(t)
	other, _ := newStore(t)
	p, _ := agent(t, s, "agent", "access:test")
	prefs, e := readScheduleSettings(s.db, owner)
	if e != nil || len(prefs.Shortcuts) != 8 {
		t.Fatal(prefs, e)
	}
	if e = s.saveScheduleShortcuts(p, prefs.Shortcuts, prefs.Version); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if e = s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	cookie, session, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	req := func(method, path string, v url.Values, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(v.Encode()))
		r.Header.Set("Origin", "http://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if auth {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	if w := req("GET", "/settings/schedule-shortcuts", nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), "Next midnight") {
		t.Fatal(w.Code, w.Body.String())
	}
	save := url.Values{"csrf": {session.CSRF}, "operation": {"save"}, "count": {"3"}, "preference_version": {prefs.Version}, "0-name": {"Edited"}, "0-kind": {"elapsed"}, "0-amount": {"480"}, "0-position": {"2"}, "1-name": {"First"}, "1-kind": {"weekday"}, "1-clock": {"09:00"}, "1-weekday": {"1"}, "1-position": {"1"}, "2-name": {"Removed"}, "2-remove": {"1"}}
	if w := req("POST", "/settings/schedule-shortcuts", save, false); w.Code == 303 {
		t.Fatal("unauthenticated settings")
	}
	if w := req("POST", "/settings/schedule-shortcuts", save, true); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := req("POST", "/settings/schedule-shortcuts", save, true); w.Code != 409 {
		t.Fatal("stale settings", w.Code)
	}
	prefs, e = readScheduleSettings(s.db, owner)
	if e != nil || len(prefs.Shortcuts) != 2 || prefs.Shortcuts[0].Name != "First" || prefs.Shortcuts[1].Name != "Edited" {
		t.Fatal(prefs, e)
	}
	independent, e := readScheduleSettings(other.db, owner)
	if e != nil || len(independent.Shortcuts) != 8 {
		t.Fatal(independent, e)
	}
	c, e := s.Put(owner, Put{Title: "Schedule test"})
	if e != nil {
		t.Fatal(e)
	}
	path := "/cards/" + c.ID + "/schedule"
	form := url.Values{"csrf": {session.CSRF}, "expected_revision": {"1"}, "preference_version": {prefs.Version}, "due_preset": {"1"}, "due_local": {""}, "return_status": {"inbox"}, "return_actor": {"owner"}}
	// A native enhanced preset disables due_local; FormData omits it.
	form.Del("due_local")
	now := *clock
	w := req("POST", path+"/preview", form, true)
	token := scheduleTokenFromResponse(t, w)
	form["due_local"] = []string{"", ""}
	if w := req("POST", path+"/preview", form, true); w.Code != http.StatusBadRequest {
		t.Fatal("duplicate custom date on preset", w.Code)
	}
	form.Del("due_local")
	form.Set("due_preset", "custom")
	if w := req("POST", path+"/preview", form, true); w.Code != http.StatusBadRequest {
		t.Fatal("missing custom date", w.Code)
	}
	form.Set("due_preset", "1")
	conf, e := verifySchedule(s.db, token)
	if e != nil || conf.DueMS != now.Add(8*time.Hour).UnixMilli() || !strings.Contains(w.Body.String(), conf.UTC()) {
		t.Fatal(conf, e)
	}
	if _, e = verifySchedule(other.db, token); e == nil {
		t.Fatal("foreign tenant token accepted")
	}
	confirm := url.Values{"csrf": {session.CSRF}, "schedule_token": {token}}
	*clock = now.Add(2 * time.Hour)
	if _, e = s.setUserTimezone(owner, "Asia/Tokyo", false); e != nil {
		t.Fatal(e)
	}
	if w = req("POST", path, confirm, true); w.Code != 409 {
		t.Fatal("stale timezone", w.Code)
	}
	if w = req("POST", path+"/preview", form, true); w.Code != 409 {
		t.Fatal("stale modal", w.Code)
	}
	prefs, e = readScheduleSettings(s.db, owner)
	if e != nil {
		t.Fatal(e)
	}
	form.Set("preference_version", prefs.Version)
	token = scheduleTokenFromResponse(t, req("POST", path+"/preview", form, true))
	confirm.Set("schedule_token", token)
	conf, e = verifySchedule(s.db, token)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.saveScheduleShortcuts(owner, defaultScheduleShortcuts(), prefs.Version); e != nil {
		t.Fatal(e)
	}
	if w = req("POST", path, confirm, true); w.Code != 409 {
		t.Fatal("stale shortcuts", w.Code)
	}
	prefs, e = readScheduleSettings(s.db, owner)
	if e != nil {
		t.Fatal(e)
	}
	form.Set("preference_version", prefs.Version)
	form.Set("due_preset", "2")
	token = scheduleTokenFromResponse(t, req("POST", path+"/preview", form, true))
	confirm.Set("schedule_token", token)
	conf, e = verifySchedule(s.db, token)
	if e != nil {
		t.Fatal(e)
	}
	*clock = clock.Add(time.Hour)
	if w = req("POST", path, confirm, true); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = req("POST", path, confirm, true); w.Code != 303 {
		t.Fatal("exact replay", w.Code, w.Body.String())
	}
	th, e := s.Get(owner, c.ID, 0, 10)
	if e != nil || th.Card.DeferUntil != conf.DueMS || th.Card.Schedule.ReturnActor != "owner" {
		t.Fatal(th, e)
	}
}

func TestBusinessDayShortcutAndSavedDefaults(t *testing.T) {
	zone, e := time.LoadLocation("Australia/Melbourne")
	if e != nil {
		t.Fatal(e)
	}
	p := ScheduleShortcut{Name: "Next workday", Kind: "business-day", Clock: "09:00"}
	for _, tc := range []struct{ now, want string }{
		{"2027-10-01T09:00:00+10:00", "2027-10-04T09:00:00+11:00"},
		{"2027-10-02T09:00:00+10:00", "2027-10-04T09:00:00+11:00"},
		{"2027-10-03T09:00:00+11:00", "2027-10-04T09:00:00+11:00"},
		{"2027-10-04T08:00:00+11:00", "2027-10-05T09:00:00+11:00"},
	} {
		now, _ := time.Parse(time.RFC3339, tc.now)
		want, _ := time.Parse(time.RFC3339, tc.want)
		due, e := p.resolve(now, zone)
		if e != nil || due != want.UnixMilli() {
			t.Fatal(tc, due, e)
		}
	}
	original := defaultScheduleShortcuts()[:4]
	s, _ := newStore(t)
	prefs, e := readScheduleSettings(s.db, owner)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.saveScheduleShortcuts(owner, original, prefs.Version); e != nil {
		t.Fatal(e)
	}
	prefs, e = readScheduleSettings(s.db, owner)
	if e != nil || len(prefs.Shortcuts) != 4 {
		t.Fatal("saved legacy list replaced", prefs, e)
	}
	if e = s.saveScheduleShortcuts(owner, []ScheduleShortcut{}, prefs.Version); e != nil {
		t.Fatal(e)
	}
	prefs, e = readScheduleSettings(s.db, owner)
	if e != nil || len(prefs.Shortcuts) != 0 {
		t.Fatal("saved empty list replaced", prefs, e)
	}
}
