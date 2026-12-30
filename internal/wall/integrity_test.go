package wall

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIntegrityAuditValidAccountAndScope(t *testing.T) {
	s, now := newStore(t)
	p, _ := agent(t, s, "writer", "agent:fixture")
	c, e := s.Put(p, Put{Title: "synthetic valid assigned", Namespace: "agent:fixture", ExternalID: "fixture", NextActor: NextAssignedAgent, Tags: []string{"agent:fixture"}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Append(p, c.ID, "do not include this private body", true, nil); e != nil {
		t.Fatal(e)
	}
	fresh, e := s.Get(owner, c.ID, 0, 20)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.ScheduleCard(owner, ScheduleInput{CardID: c.ID, ExpectedRevision: fresh.Card.Revision, EventID: "valid-return", DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: NextAssignedAgent}}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.IntegrityAudit(context.Background(), p, "all"); !errors.Is(e, ErrScope) {
		t.Fatal("agent saw the audit", e)
	}
	for _, category := range []string{"all", "schedules", "assignments", "references", "database"} {
		report, e := s.IntegrityAudit(context.Background(), owner, category)
		if e != nil || report.Incomplete || len(report.Findings) != 0 {
			t.Fatalf("%s valid account: %+v %v", category, report, e)
		}
		if report.DeepDatabase != (category == "database") {
			t.Fatal("unexpected deep check")
		}
	}
	if _, e = s.IntegrityAudit(context.Background(), owner, "../../other"); !errors.Is(e, ErrInvalid) {
		t.Fatal("invalid filter", e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, e := s.IntegrityAudit(ctx, owner, "all")
	if e != nil || !r.Incomplete {
		t.Fatal("cancelled check claimed success", r, e)
	}
}

func TestIntegrityAuditCorruptReferencesAndLegacyTimer(t *testing.T) {
	s, now := newStore(t)
	put := func(title string) Card {
		c, e := s.Put(owner, Put{Title: title})
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	exec := func(q string, args ...any) {
		if _, e := s.db.Exec(q, args...); e != nil {
			t.Fatal(q, e)
		}
	}
	legacy := put("legacy seconds fixture")
	missing := put("missing timer fixture")
	bad := put("invalid timer fixture")
	duplicate := put("duplicate current timers fixture")
	p, _ := agent(t, s, "old writer", "agent:old")
	assigned, e := s.Put(p, Put{Title: "unreachable assignment", Namespace: "agent:old", ExternalID: "fixture", NextActor: NextAssignedAgent, Tags: []string{"agent:old"}})
	if e != nil {
		t.Fatal(e)
	}
	exec("UPDATE agents SET revoked=1 WHERE id=?", p.ID)
	exec("UPDATE cards SET status='scheduled' WHERE id IN (?,?,?,?)", legacy.ID, missing.ID, bad.ID, duplicate.ID)
	due := now.Add(time.Hour).Unix() // intentionally NOT milliseconds; must not silently normalize.
	exec("INSERT INTO timed_actions(id,card_id,actor,due_ms,action_json,state,outcome,created) VALUES(?,?, 'owner',?, '{}','needs_review','legacy destination unknown',?)", "legacy-seconds", legacy.ID, due, now.UnixMilli())
	exec("INSERT INTO timed_actions(id,card_id,actor,due_ms,action_json,state,outcome,created) VALUES(?,?, 'owner',?, 'not-json','pending','',?)", "invalid-return", bad.ID, now.Add(time.Hour).UnixMilli(), now.UnixMilli())
	exec(`INSERT INTO timed_actions(id,card_id,actor,due_ms,action_json,state,outcome,created) VALUES(?,?, 'owner',?, '{"status":"inbox","next_actor":"owner"}','pending','',?)`, "duplicate-pending", duplicate.ID, now.Add(time.Hour).UnixMilli(), now.UnixMilli())
	exec("INSERT INTO timed_actions(id,card_id,actor,due_ms,action_json,state,outcome,created) VALUES(?,?, 'owner',?, '{}','needs_review','legacy destination unknown',?)", "duplicate-review", duplicate.ID, now.Add(time.Hour).UnixMilli(), now.UnixMilli())
	parent, child, unrelated := put("parent fixture"), put("child fixture"), put("wrong parent fixture")
	post, e := s.Append(owner, unrelated.ID, "private-body-is-not-copied", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	exec("INSERT INTO card_forks(child_id,parent_id,post_id,actor,request_id) VALUES(?,?,?,'owner','fixture')", child.ID, parent.ID, post.ID)
	exec("PRAGMA foreign_keys=OFF")
	exec("INSERT INTO card_relations(source_id,target_id,condition_json,target_condition_json,action_json,enabled) VALUES(?,?, '{}','{}','{}',1)", parent.ID, "missing-rule-target")
	exec("INSERT INTO attachments(id,post_id,name,mime,size) VALUES('missing-attachment-parent',999999,'fixture-secret-filename','text/plain',1)")
	exec("INSERT INTO attachment_chunks(attachment_id,chunk_no,data) VALUES('missing-metadata',0,X'78')")
	exec("PRAGMA foreign_keys=ON")
	r, e := s.IntegrityAudit(context.Background(), owner, "all")
	if e != nil || r.Incomplete || r.DeepDatabase {
		t.Fatal(r, e)
	}
	loc, e := time.LoadLocation("Australia/Melbourne")
	if e != nil {
		t.Fatal(e)
	}
	page := pageData{Integrity: &r, Timezone: loc, BaseURL: "https://example.test"}
	copy := page.IntegrityCopyText()
	for _, want := range []string{"legacy-seconds", "Stored due_ms: ", "Legacy scheduled timestamp preserved", "Australia/Melbourne", "missing timer fixture", "invalid-return", "stored return action is invalid", "unreachable assignment", assigned.ID, p.ID, "Assigned agent is revoked", "Fork endpoints or parent post", "missing-rule-target", "missing-attachment-parent", "missing-metadata", "more than one"} {
		if !strings.Contains(copy, want) {
			t.Fatalf("Missing %q in %s", want, copy)
		}
	}
	for _, unexpected := range []string{"private-body-is-not-copied", "fixture-secret-filename", "/cards/missing-rule-target"} {
		if strings.Contains(copy, unexpected) {
			t.Fatal("unexpected data", unexpected)
		}
	}
	var actualDue int64
	var state, action string
	if e = s.db.QueryRow("SELECT due_ms,state,action_json FROM timed_actions WHERE id='legacy-seconds'").Scan(&actualDue, &state, &action); e != nil || actualDue != due || state != "needs_review" || action != "{}" {
		t.Fatal("audit changed legacy timer", e, actualDue, state, action)
	}
	filter, e := s.IntegrityAudit(context.Background(), owner, "assignments")
	if e != nil || len(filter.Findings) != 1 || filter.Findings[0].CardID != assigned.ID {
		t.Fatal(filter, e)
	}
	deep, e := s.IntegrityAudit(context.Background(), owner, "database")
	if e != nil || deep.Incomplete || !deep.DeepDatabase {
		t.Fatal(deep, e)
	}
	deepPage := pageData{Integrity: &deep, Timezone: loc}
	if !strings.Contains(deepPage.IntegrityCopyText(), "Foreign key check") {
		t.Fatal(deep)
	}
	// Simulate missing Goose history after opening the DB.
	exec("DELETE FROM goose_db_version WHERE version_id=(SELECT MAX(version_id) FROM goose_db_version)")
	deep, e = s.IntegrityAudit(context.Background(), owner, "database")
	if e != nil || !strings.Contains((pageData{Integrity: &deep}).IntegrityCopyText(), "Migration history is missing") {
		t.Fatal(deep, e)
	}
	other, _ := newStore(t)
	otherReport, e := other.IntegrityAudit(context.Background(), owner, "all")
	if e != nil || len(otherReport.Findings) != 0 || otherReport.Incomplete {
		t.Fatal("separate tenant leaked", otherReport, e)
	}
}

func TestIntegrityBrowserAliasesFiltersAndReadOnly(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-integrity-password"); e != nil {
		t.Fatal(e)
	}
	tok, _, e := s.Login("synthetic-integrity-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	request := func(path, method string, authenticated bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://example.test"+path, nil)
		if authenticated {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/settings/integrity", "/settings/integrity?category=references", "/settings/integrity?category=database", "/settings/schedules"} {
		w := request(path, "GET", true)
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, "Settings breadcrumb") || !strings.Contains(body, "Read-only checks") || !strings.Contains(body, "No findings") && !strings.Contains(body, "No inconsistent") {
			t.Fatalf("%s: %d unexpected report", path, w.Code)
		}
		if request(path, "GET", false).Code == 200 || request(path, "POST", true).Code != http.StatusMethodNotAllowed {
			t.Fatal("unauthenticated access or mutation route", path)
		}
	}
	if loginDestination("/settings/integrity?category=database") != "/settings/integrity?category=database" || loginDestination("/settings/integrity?category=unknown") != "/settings/integrity" {
		t.Fatal("unsafe login continuation")
	}
}

func TestIntegrityAuditTruncatesVisibleFindings(t *testing.T) {
	s, _ := newStore(t)
	if _, e := s.db.Exec(`WITH RECURSIVE fixture(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM fixture WHERE n<105)
 INSERT INTO cards(id,title,status,namespace,external_id,created,updated) SELECT printf('%032x',n),'fixture '||n,'scheduled','','',0,0 FROM fixture`); e != nil {
		t.Fatal(e)
	}
	report, e := s.IntegrityAudit(context.Background(), owner, "schedules")
	if e != nil || report.Incomplete || !report.Truncated || len(report.Findings) != 100 {
		t.Fatal(report, e)
	}
	var count int
	if e = s.db.QueryRow("SELECT count(*) FROM timed_actions").Scan(&count); e != nil || count != 0 {
		t.Fatal("audit invented timers", count, e)
	}
}
