package wall

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestAfterReplyNavigatesOnlyOnCommittedReceipt(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	create := func(name string) Card {
		t.Helper()
		c, e := s.Put(owner, Put{Title: name, NextActor: NextOwner})
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	a, b, c := create("A"), create("B"), create("C")
	origin := queueOrigin{Search: "=Status(inbox) OrderBy(title,asc)", Name: "Inbox by title", Path: "/", Opened: 100}
	form := func(card Card, event, disposition, navigation, originToken string) url.Values {
		return url.Values{"csrf": {session.CSRF}, "reply_event": {event}, "reply_revision": {fmt.Sprint(card.Revision)}, "reply_disposition": {disposition}, "reply_navigation": {navigation}, "post_kind": {CommentInformation}, "body": {"Verified update"}, "origin": {originToken}}
	}
	request := func(card Card, v url.Values, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/cards/"+card.ID+"/posts", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "http://example.test")
		r.Header.Set("X-Wall-Reply", "1")
		if auth {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	values := form(b, "close-next", ReplyComplete, navNext, origin.forCard(b).token())
	w := request(b, values, false)
	if w.Code != 401 || w.Header().Get("X-Wall-Reply-Location") != "" {
		t.Fatal(w.Code)
	}
	w = request(b, values, true)
	loc, e := url.Parse(w.Header().Get("X-Wall-Reply-Location"))
	if e != nil || w.Code != 204 || loc.Path != "/cards/"+c.ID || w.Header().Get("X-Wall-Reply-Navigation") != navNext {
		t.Fatal(w.Code, w.Body.String(), loc)
	}
	nextOrigin, e := parseQueueOrigin(loc.Query().Get("origin"))
	if e != nil || nextOrigin.ID != c.ID || nextOrigin.Search != origin.Search {
		t.Fatal(nextOrigin, e)
	}
	receipt := w.Header().Get("X-Wall-Reply-Post")
	saved, e := s.Get(owner, b.ID, 0, 20)
	if e != nil || saved.Card.Status != "done" || len(saved.Posts) != 1 {
		t.Fatal(saved, e)
	}
	w = request(b, values, true)
	if w.Code != 204 || w.Header().Get("X-Wall-Reply-Post") != receipt {
		t.Fatal(w.Code, w.Body.String())
	}
	saved, e = s.Get(owner, b.ID, 0, 20)
	if e != nil || len(saved.Posts) != 1 {
		t.Fatal(saved, e)
	}
	values.Set("reply_event", "different-stale-event")
	w = request(b, values, true)
	if w.Code != 409 || w.Header().Get("X-Wall-Reply-Location") != "" {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request(c, form(c, "previous", ReplyUnchanged, navPrev, origin.forCard(c).token()), true)
	loc, e = url.Parse(w.Header().Get("X-Wall-Reply-Location"))
	if e != nil || w.Code != 204 || loc.Path != "/cards/"+a.ID {
		t.Fatal(w.Code, loc, e)
	}
	w = request(a, form(a, "wrong-origin", ReplyUnchanged, navBack, origin.forCard(c).token()), true)
	loc, e = url.Parse(w.Header().Get("X-Wall-Reply-Location"))
	if e != nil || w.Code != 204 || loc.Path != "/cards/"+a.ID || w.Header().Get("X-Wall-Reply-Navigation") != navStay || loc.Query().Get("origin") != "" {
		t.Fatal(w.Code, loc, e)
	}
	// Invalid/forged next context never navigates and an invalid mode never adds a post.
	current, e := s.Get(owner, a.ID, 0, 20)
	if e != nil {
		t.Fatal(e)
	}
	v := form(current.Card, "invalid-mode", ReplyUnchanged, "external", origin.forCard(a).token())
	w = request(current.Card, v, true)
	if w.Code != 400 || w.Header().Get("X-Wall-Reply-Location") != "" {
		t.Fatal(w.Code, w.Body.String())
	}
	after, e := s.Get(owner, a.ID, 0, 20)
	if e != nil || len(after.Posts) != len(current.Posts) {
		t.Fatal(after, e)
	}
	w = request(after.Card, form(after.Card, "back", ReplyUnchanged, navBack, origin.forCard(after.Card).token()), true)
	if w.Code != 204 || w.Header().Get("X-Wall-Reply-Location") != origin.BackURL() {
		t.Fatal(w.Code, w.Header())
	}
}

func TestSnoozeNextUsesSignedPreviewAndIdempotentTimerReceipt(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	source, e := s.Put(owner, Put{Title: "Schedule A", NextActor: NextOwner})
	if e != nil {
		t.Fatal(e)
	}
	next, e := s.Put(owner, Put{Title: "Schedule Z", NextActor: NextOwner})
	if e != nil {
		t.Fatal(e)
	}
	o := queueOrigin{Search: "=Status(inbox) OrderBy(title,asc)", Name: "Inbox by title", Path: "/", Opened: 100}.forCard(source)
	prefs, e := readScheduleSettings(s.db, owner)
	if e != nil {
		t.Fatal(e)
	}
	base := "/cards/" + source.ID + "/schedule"
	request := func(path string, v url.Values, receipt bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "http://example.test")
		if receipt {
			r.Header.Set("X-Wall-Schedule", "1")
		}
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	fields := url.Values{"csrf": {session.CSRF}, "expected_revision": {fmt.Sprint(source.Revision)}, "preference_version": {prefs.Version}, "due_preset": {"0"}, "due_local": {""}, "return_status": {"inbox"}, "return_actor": {"owner"}, "schedule_navigation": {"next"}, "origin": {o.token()}}
	w := request(base+"/preview", fields, false)
	signed := scheduleTokenFromResponse(t, w)
	conf, e := verifySchedule(s.db, signed)
	if e != nil || conf.Navigation != navNext || !strings.Contains(w.Body.String(), "Snooze &amp; next") {
		t.Fatal(conf, e, w.Code)
	}
	before, e := s.Get(owner, source.ID, 0, 20)
	if e != nil || before.Card.Status != "inbox" || before.Card.Schedule != nil {
		t.Fatal(before, e)
	}
	confirm := url.Values{"csrf": {session.CSRF}, "schedule_token": {signed + "bad"}, "origin": {o.token()}}
	w = request(base, confirm, true)
	if w.Code != 400 || w.Header().Get("X-Wall-Schedule-Location") != "" {
		t.Fatal(w.Code, w.Body.String())
	}
	confirm.Set("schedule_token", signed)
	w = request(base, confirm, true)
	loc, e := url.Parse(w.Header().Get("X-Wall-Schedule-Location"))
	receipt := w.Header().Get("X-Wall-Schedule-Timer")
	if e != nil || w.Code != 204 || receipt == "" || loc.Path != "/cards/"+next.ID || w.Header().Get("X-Wall-Schedule-Navigation") != navNext {
		t.Fatal(w.Code, w.Body.String(), loc)
	}
	scheduled, e := s.Get(owner, source.ID, 0, 20)
	if e != nil || scheduled.Card.Status != "scheduled" || scheduled.Card.Schedule == nil || len(scheduled.Posts) != 0 {
		t.Fatal(scheduled, e)
	}
	w = request(base, confirm, true)
	if w.Code != 204 || w.Header().Get("X-Wall-Schedule-Timer") != receipt {
		t.Fatal(w.Code, w.Body.String())
	}
	// Replay with invalid context confirms the same timer; it cannot move to an
	// unrelated search or manufacture a second timer.
	confirm.Set("origin", o.forCard(next).token())
	w = request(base, confirm, true)
	loc, e = url.Parse(w.Header().Get("X-Wall-Schedule-Location"))
	if e != nil || w.Code != 204 || loc.Path != "/cards/"+source.ID || w.Header().Get("X-Wall-Schedule-Timer") != receipt {
		t.Fatal(w.Code, loc, e)
	}
}
