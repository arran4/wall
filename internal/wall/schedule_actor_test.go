package wall

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestScheduleDefaultActorAndExplicitRoutes(t *testing.T) {
	for _, tc := range []struct {
		name, caller, current, target, explicit, want string
		unassigned                                    bool
		reject                                        bool
	}{
		{"owner brings assigned work to self", "owner", NextAssignedAgent, "inbox", "", NextOwner, false, false},
		{"assigned agent brings owner-routed work to self", "assigned", NextOwner, "inbox", "", NextAssignedAgent, false, false},
		{"assigned agent keeps own work", "assigned", NextAssignedAgent, "inbox", "", NextAssignedAgent, false, false},
		{"assigned agent brings inactive route to self", "assigned", NextNone, "inbox", "", NextAssignedAgent, false, false},
		{"owner explicitly returns to agent", "owner", NextAssignedAgent, "inbox", NextAssignedAgent, NextAssignedAgent, false, false},
		{"agent explicitly returns to owner", "assigned", NextAssignedAgent, "inbox", NextOwner, NextOwner, false, false},
		{"explicit none remains non-actionable", "owner", NextAssignedAgent, "inbox", NextNone, NextNone, false, false},
		{"peer cannot infer self wake", "peer", NextAssignedAgent, "inbox", "", "", false, true},
		{"peer cannot infer owner handoff", "peer", NextOwner, "inbox", "", "", false, true},
		{"unassigned writer cannot infer owner handoff", "assigned", NextOwner, "inbox", "", "", true, true},
		{"unassigned writer may explicitly retain owner", "assigned", NextOwner, "inbox", NextOwner, NextOwner, true, false},
		{"peer may explicitly preserve assigned route", "peer", NextAssignedAgent, "inbox", NextAssignedAgent, NextAssignedAgent, false, false},
		{"owner defaults on legacy unassigned", "owner", NextOwner, "inbox", "", NextOwner, true, false},
		{"non Inbox return is not self-wake", "peer", NextAssignedAgent, "planned", "", NextAssignedAgent, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, now := newStore(t)
			assigned, _ := agent(t, s, "Assigned", "project:timer")
			peer, _ := agent(t, s, "Peer", "project:timer")
			creator := assigned
			if tc.unassigned {
				creator = owner
			}
			c, e := s.Put(creator, Put{Title: tc.name, Tags: []string{"project:timer"}, Namespace: "project:timer", ExternalID: tc.name, NextActor: tc.current})
			if e != nil {
				t.Fatal(e)
			}
			p := map[string]Principal{"owner": owner, "assigned": assigned, "peer": peer}[tc.caller]
			in := ScheduleInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: "self-wake", DueMS: now.Add(time.Minute).UnixMilli(), Action: RelationAction{Status: tc.target, NextActor: tc.explicit}}
			x, e := s.ScheduleCard(p, in)
			if tc.reject {
				if !errors.Is(e, ErrScope) || !strings.Contains(e.Error(), "next_actor") {
					t.Fatal("default route error", e)
				}
				got := relationGet(t, s, c.ID)
				if got.Revision != c.Revision || got.Schedule != nil || got.NextActor != c.NextActor {
					t.Fatal(got)
				}
				timers, e := s.ListTimedActions(owner, c.ID, 10)
				if e != nil || len(timers) != 0 {
					t.Fatal(timers, e)
				}
				return
			}
			if e != nil || x.Card.Schedule == nil || x.Card.Schedule.ReturnActor != tc.want || x.Card.NextActor != tc.current {
				t.Fatal(x, e)
			}
			retry, e := s.ScheduleCard(p, in)
			if e != nil || retry.TimerID != x.TimerID {
				t.Fatal(retry, e)
			}
			*now = now.Add(time.Minute)
			if ids, e := s.ProcessDueTimers(10); e != nil || len(ids) != 1 || ids[0] != c.ID {
				t.Fatal(ids, e)
			}
			got := relationGet(t, s, c.ID)
			if got.Status != tc.target || got.NextActor != tc.want || got.Schedule != nil {
				t.Fatal(got)
			}
			if tc.unassigned && got.Assignment != nil || !tc.unassigned && (got.Assignment == nil || got.Assignment.AgentID != assigned.ID) {
				t.Fatal("assignment changed", got)
			}
			for _, q := range []struct {
				p    Principal
				want bool
			}{{owner, tc.target == "inbox" && tc.want == NextOwner}, {assigned, tc.target == "inbox" && tc.want == NextAssignedAgent}, {peer, false}} {
				page, e := s.List(q.p, Filter{Status: "all", Search: "ActionFor(me)"})
				if e != nil || (len(page.Cards) == 1) != q.want {
					t.Fatal("queue", q, p, page, e)
				}
			}
			retry, e = s.ScheduleCard(p, in)
			if e != nil || retry.TimerID != x.TimerID {
				t.Fatal("replay after due", retry, e)
			}
			if ids, e := s.ProcessDueTimers(10); e != nil || len(ids) != 0 {
				t.Fatal(ids, e)
			}
		})
	}
}

func TestSelfScheduledAssigneeBindingSurvivesLegacyRescheduleAndRename(t *testing.T) {
	s, now := newStore(t)
	a, _ := agent(t, s, "Original", "agent:timer")
	b, _ := agent(t, s, "Replacement", "agent:timer")
	c, e := s.Put(a, Put{Title: "Own CI check", Tags: []string{"agent:timer"}, Namespace: "agent:timer", ExternalID: "ci", NextActor: NextAssignedAgent})
	if e != nil {
		t.Fatal(e)
	}
	x, e := s.ScheduleCard(a, ScheduleInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: "self-schedule", DueMS: now.Add(time.Minute).UnixMilli(), Action: RelationAction{Status: "inbox"}})
	if e != nil {
		t.Fatal(e)
	}
	readGuard := func(want string) string {
		t.Helper()
		timer, e := scanTimedAction(s.db.QueryRow("SELECT "+timedCols+" FROM timed_actions WHERE card_id=? AND state='pending'", c.ID))
		if e != nil || timer.requiredAssignee != want {
			t.Fatal(timer, e)
		}
		return timer.ID
	}
	if readGuard(a.ID) != x.TimerID {
		t.Fatal("wrong pending timer")
	}
	// Legacy timestamp edits preserve the already recorded advanced action
	// and guard; they do not silently create a different self-wake.
	due := now.Add(2 * time.Minute).UnixMilli()
	current, e := s.Update(a, Update{ID: c.ID, ExpectedRevision: &x.Card.Revision, EventID: "legacy-reschedule", DeferUntil: &due})
	if e != nil {
		t.Fatal(e)
	}
	if readGuard(a.ID) == x.TimerID {
		t.Fatal("not replaced")
	}
	preview, e := s.PreviewAccessTagRename(owner, "agent:timer", "agent:renamed")
	if e != nil || len(preview.Blockers) > 0 {
		t.Fatal(preview, e)
	}
	if e = s.RenameAccessTag(owner, "agent:timer", "agent:renamed", preview.Snapshot); e != nil {
		t.Fatal(e)
	}
	readGuard(a.ID)
	current = relationGet(t, s, c.ID)
	current, e = s.SetAssignment(owner, c.ID, current.Revision, &CardAssignment{AgentID: b.ID, Tag: "agent:renamed"}, false)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.CancelSchedule(owner, CancelScheduleInput{CardID: c.ID, ExpectedRevision: current.Revision, EventID: "bad-return", ReturnNow: true}); !errors.Is(e, ErrConflict) {
		t.Fatal("return-now followed different assignee", e)
	}
	audit, e := s.TimerAudit(owner, 10)
	if e != nil || len(audit) != 1 || !strings.Contains(audit[0].Issue, "self-scheduled return agent") {
		t.Fatal(audit, e)
	}
	*now = now.Add(2 * time.Minute)
	if ids, e := s.ProcessDueTimers(10); e != nil || len(ids) != 1 || ids[0] != c.ID {
		t.Fatal(ids, e)
	}
	current = relationGet(t, s, c.ID)
	if current.Status != "scheduled" || current.Schedule == nil || current.Schedule.State != "needs_review" || !strings.Contains(current.Schedule.Issue, "self-scheduled return agent") {
		t.Fatal(current)
	}
	page, e := s.List(b, Filter{Status: "all", Search: "ActionFor(me)"})
	if e != nil || len(page.Cards) != 0 {
		t.Fatal("wrong assignee received wake", page, e)
	}
	// Recovery is still an explicit owner decision.
	recovered, e := s.CancelSchedule(owner, CancelScheduleInput{CardID: c.ID, ExpectedRevision: current.Revision, EventID: "recover", Action: RelationAction{Status: "inbox", NextActor: NextOwner}})
	if e != nil || recovered.Status != "inbox" || recovered.NextActor != NextOwner {
		t.Fatal(recovered, e)
	}
}

func TestExplicitHistoricalTimerStillReturnsRelativeToAssignment(t *testing.T) {
	s, now := newStore(t)
	a, _ := agent(t, s, "Original", "project:timer")
	b, _ := agent(t, s, "Replacement", "project:timer")
	c, e := s.Put(a, Put{Title: "Explicit relative return", Tags: []string{"project:timer"}, Namespace: "project:timer", ExternalID: "historical", NextActor: NextAssignedAgent})
	if e != nil {
		t.Fatal(e)
	}
	x, e := s.ScheduleCard(a, ScheduleInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: "explicit", DueMS: now.Add(time.Minute).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: NextAssignedAgent}})
	if e != nil {
		t.Fatal(e)
	}
	var raw string
	if e = s.db.QueryRow("SELECT action_json FROM timed_actions WHERE id=?", x.TimerID).Scan(&raw); e != nil || raw != `{"next_actor":"assigned_agent","status":"inbox"}` {
		t.Fatal("historical shape changed", raw, e)
	}
	if _, e = s.SetAssignment(owner, c.ID, x.Card.Revision, &CardAssignment{AgentID: b.ID, Tag: "project:timer"}, false); e != nil {
		t.Fatal(e)
	}
	*now = now.Add(time.Minute)
	if ids, e := s.ProcessDueTimers(10); e != nil || len(ids) != 1 {
		t.Fatal(ids, e)
	}
	got := relationGet(t, s, c.ID)
	if got.Status != "inbox" || got.NextActor != NextAssignedAgent || got.Assignment.AgentID != b.ID {
		t.Fatal(got)
	}
	var after string
	if e = s.db.QueryRow("SELECT action_json FROM timed_actions WHERE id=?", x.TimerID).Scan(&after); e != nil || after != raw {
		t.Fatal("stored action rewritten", after, e)
	}
}

func TestScheduleBlockedReturnKeepsPrerequisiteRouting(t *testing.T) {
	s, now := newStore(t)
	a, _ := agent(t, s, "Assigned", "project:timer")
	c, e := s.Put(a, Put{Title: "Wait on upstream", Status: "blocked", StatusReason: "CI not verified", Tags: []string{"project:timer"}, Namespace: "project:timer", ExternalID: "blocked", NextActor: NextOwner})
	if e != nil {
		t.Fatal(e)
	}
	x, e := s.ScheduleCard(a, ScheduleInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: "blocked-check", DueMS: now.Add(time.Minute).UnixMilli(), Action: RelationAction{Status: "blocked"}})
	if e != nil || x.Card.Schedule == nil || x.Card.Schedule.ReturnActor != NextOwner || x.Card.Schedule.ReturnStatus != "blocked" {
		t.Fatal(x, e)
	}
	*now = now.Add(time.Minute)
	if ids, e := s.ProcessDueTimers(10); e != nil || len(ids) != 1 {
		t.Fatal(ids, e)
	}
	got := relationGet(t, s, c.ID)
	if got.Status != "blocked" || got.StatusReason != "CI not verified" || got.NextActor != NextOwner {
		t.Fatal(got)
	}
}

func TestBrowserScheduleOwnDefaultAndPreservedSelections(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	a, _ := agent(t, s, "Assigned", "project:timer")
	c, e := s.Put(a, Put{Title: "Schedule", Tags: []string{"project:timer"}, Namespace: "project:timer", ExternalID: "browser", NextActor: NextAssignedAgent})
	if e != nil {
		t.Fatal(e)
	}
	req := func(method, route string, v url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/cards/"+c.ID+route, strings.NewReader(v.Encode()))
		r.Header.Set("Origin", "http://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	checkSelected := func(actor string) {
		t.Helper()
		w := req("GET", "", nil)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		matches := regexp.MustCompile(`(?s)<select name="return_actor">.*?</select>`).FindAllString(w.Body.String(), -1)
		if len(matches) == 0 {
			t.Fatal("no browser return queue form")
		}
		for _, m := range matches {
			if !regexp.MustCompile(`<option value="` + actor + `"\s+selected`).MatchString(m) {
				t.Fatal("wrong selected destination", m)
			}
		}
	}
	checkSelected(NextOwner)
	prefs, e := readScheduleSettings(s.db, owner)
	if e != nil {
		t.Fatal(e)
	}
	schedule := func(actor string) {
		t.Helper()
		v := url.Values{"csrf": {session.CSRF}, "expected_revision": {strconv.FormatInt(c.Revision, 10)}, "preference_version": {prefs.Version}, "due_preset": {"0"}, "return_status": {"inbox"}, "return_actor": {actor}}
		confirmation := scheduleTokenFromResponse(t, req("POST", "/schedule/preview", v))
		w := req("POST", "/schedule", url.Values{"csrf": {session.CSRF}, "schedule_token": {confirmation}})
		if w.Code != 303 {
			t.Fatal(w.Code, w.Body.String())
		}
		c = relationGet(t, s, c.ID)
		if c.Schedule == nil || c.Schedule.ReturnActor != actor {
			t.Fatal(c)
		}
	}
	// An explicit browser selection remains explicit and survives the
	// reschedule form rather than falling back to the new default.
	schedule(NextAssignedAgent)
	checkSelected(NextAssignedAgent)
	schedule(NextOwner)
	checkSelected(NextOwner)
}

func TestTypedRescheduleDefaultsToNewCaller(t *testing.T) {
	s, now := newStore(t)
	a, _ := agent(t, s, "CI monitor", "project:timer")
	c, err := s.Put(a, Put{Title: "Owner-routed work", Namespace: "project:timer", ExternalID: "typed-replace", Tags: []string{"project:timer"}, NextActor: NextOwner})
	if err != nil {
		t.Fatal(err)
	}
	in := ScheduleInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: "owner-wake", DueMS: now.Add(time.Minute).UnixMilli(), Action: RelationAction{Status: "inbox"}}
	first, err := s.ScheduleCard(owner, in)
	if err != nil || first.Card.Schedule.ReturnActor != NextOwner {
		t.Fatal(first, err)
	}
	in.ExpectedRevision = first.Card.Revision
	in.EventID = "agent-wake"
	in.DueMS = now.Add(2 * time.Minute).UnixMilli()
	replacement, err := s.ScheduleCard(a, in)
	if err != nil || replacement.TimerID == first.TimerID || replacement.Card.Schedule.ReturnActor != NextAssignedAgent {
		t.Fatal(replacement, err)
	}
	*now = now.Add(time.Minute)
	if ids, e := s.ProcessDueTimers(10); e != nil || len(ids) != 0 {
		t.Fatal("old timer fired", ids, e)
	}
	*now = now.Add(time.Minute)
	if ids, e := s.ProcessDueTimers(10); e != nil || len(ids) != 1 || ids[0] != c.ID {
		t.Fatal(ids, e)
	}
	got := relationGet(t, s, c.ID)
	if got.NextActor != NextAssignedAgent || got.Status != "inbox" || got.Assignment.AgentID != a.ID {
		t.Fatal(got)
	}
}
