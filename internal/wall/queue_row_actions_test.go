package wall

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestQueueRowActionsRenderAndCommit(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-queue-password"); e != nil {
		t.Fatal(e)
	}
	cookie, session, e := s.Login("synthetic-queue-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	p, _ := agent(t, s, "Queue writer", "project:row-actions")
	c, e := s.CaptureWithMetadata(Put{Title: "Queue actions test", NextActor: NextOwner}, "Information", &CardAssignment{AgentID: p.ID, Tag: "project:row-actions"}, PostMetadata{Kind: CommentInformation})
	if e != nil {
		t.Fatal(e)
	}
	q := "/?q=" + url.QueryEscape("Queue actions test")
	base := func(card Card) url.Values {
		return url.Values{"csrf": {session.CSRF}, "expected_revision": {strconv.FormatInt(card.Revision, 10)}, "return_to": {q}}
	}
	req := func(method, path string, form url.Values, enhanced, auth bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Origin", "http://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if enhanced {
			r.Header.Set("X-Wall-Queue-Action", "1")
		}
		if auth {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	get := func() Card {
		t.Helper()
		thread, e := s.Get(owner, c.ID, 0, 1)
		if e != nil {
			t.Fatal(e)
		}
		return thread.Card
	}
	receipt := func(w *httptest.ResponseRecorder, status, actor string) Card {
		t.Helper()
		got := get()
		if w.Code != http.StatusNoContent || w.Header().Get("X-Wall-Queue-Card") != c.ID || w.Header().Get("X-Wall-Queue-Revision") != strconv.FormatInt(got.Revision, 10) || got.Status != status || got.NextActor != actor {
			t.Fatal(w.Code, w.Header(), got)
		}
		return got
	}
	w := req("GET", q, nil, false, true)
	for _, want := range []string{`class="queue-row-actions"`, `data-queue-row-menu="` + c.ID + `"`, `aria-label="Actions for Queue actions test"`, `Snooze / Schedule`, `Send to assigned agent`, `Close card`} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("queue row missing %s (status %d)", want, w.Code)
		}
	}
	form := base(c)
	form.Set("next_actor", NextAssignedAgent)
	if w = req("POST", c.URL+"/update", form, true, false); w.Code == 204 || w.Header().Get("X-Wall-Queue-Revision") != "" {
		t.Fatal("unauthenticated mutation received receipt", w.Code)
	}
	form.Set("csrf", "wrong")
	if w = req("POST", c.URL+"/update", form, true, true); w.Code != 403 || get().Revision != c.Revision {
		t.Fatal("bad CSRF accepted", w.Code)
	}
	form.Set("csrf", session.CSRF)
	c = receipt(req("POST", c.URL+"/update", form, true, true), "inbox", NextAssignedAgent)
	if w = req("POST", c.URL+"/update", form, true, true); w.Code != 409 || w.Header().Get("X-Wall-Queue-Revision") != "" {
		t.Fatal("stale revision accepted", w.Code)
	}
	w = req("GET", q, nil, false, true)
	if !strings.Contains(w.Body.String(), "Already queued for the assigned agent.") {
		t.Fatal("agent disabled reason absent")
	}
	form = base(c)
	form.Set("status", "done")
	c = receipt(req("POST", c.URL+"/update", form, true, true), "done", NextNone)
	w = req("GET", q, nil, false, true)
	if !strings.Contains(w.Body.String(), "Reopen to Inbox") || !strings.Contains(w.Body.String(), "Snooze unavailable:") {
		t.Fatal("terminal action options misplaced")
	}
	form = base(c)
	form.Set("status", "inbox")
	c = receipt(req("POST", c.URL+"/update", form, true, true), "inbox", NextOwner)
	prefs, e := readScheduleSettings(s.db, owner)
	if e != nil {
		t.Fatal(e)
	}
	preview := base(c)
	for k, v := range map[string]string{"preference_version": prefs.Version, "due_preset": "custom", "due_local": "2035-01-04T11:42", "return_status": "inbox", "return_actor": "owner"} {
		preview.Set(k, v)
	}
	token := scheduleTokenFromResponse(t, req("POST", c.URL+"/schedule/preview", preview, false, true))
	form = base(c)
	form.Set("schedule_token", token)
	w = req("POST", c.URL+"/schedule", form, true, true)
	c = receipt(w, "scheduled", NextOwner)
	if c.Schedule == nil || c.Schedule.ReturnActor != NextOwner {
		t.Fatal("schedule return target lost", c.Schedule)
	}
	form = base(c)
	form.Set("timer_action", "return-now")
	c = receipt(req("POST", c.URL+"/schedule/cancel", form, true, true), "inbox", NextOwner)
	if c.Schedule != nil {
		t.Fatal("timer not removed")
	}
	form = base(c)
	form.Set("status", "done")
	w = req("POST", c.URL+"/update", form, false, true)
	if w.Code != 303 || w.Header().Get("Location") != q || w.Header().Get("X-Wall-Queue-Revision") != "" {
		t.Fatal("native fallback no longer redirects to queue", w.Code, w.Header())
	}
	w = req("GET", "/?q=unmatchable-fixture", nil, false, true)
	if !strings.Contains(w.Body.String(), `<td colspan="3">No cards in this view.`) {
		t.Fatal("empty table colspan not updated")
	}
}
