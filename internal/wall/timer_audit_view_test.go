package wall

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestScheduleAuditRenderedDiagnosticsAreReadOnlyAndScoped(t *testing.T) {
	s, now := newStore(t)
	if e := s.Bootstrap("synthetic-audit-password"); e != nil {
		t.Fatal(e)
	}
	tok, _, e := s.Login("synthetic-audit-password")
	if e != nil {
		t.Fatal(e)
	}
	c, e := s.Put(owner, Put{Title: "Legacy timestamp fixture"})
	if e != nil {
		t.Fatal(e)
	}
	due := now.Add(3 * time.Hour).UnixMilli()
	if _, e = s.db.Exec("UPDATE cards SET status='scheduled' WHERE id=?", c.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("INSERT INTO timed_actions(id,card_id,actor,due_ms,action_json,state,outcome,created) VALUES(?,?, 'owner',?, '{}','needs_review','legacy destination unknown',?)", "legacy-"+c.ID, c.ID, due, now.UnixMilli()); e != nil {
		t.Fatal(e)
	}
	p, _ := agent(t, s, "unrelated", "scope:no")
	if _, e = s.TimerAudit(p, 100); e == nil {
		t.Fatal("audit visible to agent")
	}
	a, e := s.TimerAudit(owner, 100)
	if e != nil || len(a) != 1 {
		t.Fatal(a, e)
	}
	item := a[0]
	if item.TimerID != "legacy-"+c.ID || item.DueMS != due || item.ReturnStatus != "" || item.ReturnActor != "" || !strings.Contains(item.Issue, "timestamp preserved") {
		t.Fatal(item)
	}
	loc, e := time.LoadLocation("Australia/Melbourne")
	if e != nil {
		t.Fatal(e)
	}
	text := item.CopyText("https://example.test", loc)
	for _, part := range []string{c.Title, c.ID, item.TimerID, "https://example.test/cards/" + c.ID, item.DateLabel(loc), "Australia/Melbourne", "return status and next actor were not recorded", "needs_review", "Not recorded"} {
		if !strings.Contains(text, part) {
			t.Fatal("missing copy diagnostic", part, text)
		}
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	r := httptest.NewRequest(http.MethodGet, "https://example.test/settings/schedules", nil)
	r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, r)
	for _, part := range []string{"Schedule integrity", c.Title, item.TimerID, "/cards/" + c.ID, "Copy all", "data-post-copy", "data-post-text", "Legacy scheduled timestamp preserved"} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), part) {
			t.Fatal("missing rendered diagnostic", part, w.Code)
		}
	}
	if strings.Contains(w.Body.String(), "Open card</a>") {
		t.Fatal("anonymous card link")
	}
	// A separate tenant/store can't inherit the first account's diagnostics.
	other, _ := newStore(t)
	if result, e := other.TimerAudit(owner, 100); e != nil || len(result) != 0 {
		t.Fatal("cross-store audit exposed", result, e)
	}
	var state, outcome string
	if e = s.db.QueryRow("SELECT state,outcome FROM timed_actions WHERE id=?", item.TimerID).Scan(&state, &outcome); e != nil || state != "needs_review" || outcome != "legacy destination unknown" {
		t.Fatal("audit mutated timer", state, outcome, e)
	}
}
