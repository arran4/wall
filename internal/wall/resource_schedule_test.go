package wall

import (
	"database/sql"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	wallDB "github.com/arran4/wall/internal/db"
)

func TestResourceCheckCronValidationAndDST(t *testing.T) {
	cronSchedule := Resource{ScheduleMode: resourceCron, ScheduleCron: "30 2 * * *", ScheduleZone: "Australia/Melbourne"}
	for _, p := range []struct{ after, want string }{
		// Spring forward: no local 02:30 on October 3.
		{"2027-10-02T16:00:00Z", "2027-10-03T15:30:00Z"},
		// Fall back: both local 02:30 instants are eligible.
		{"2027-04-03T15:00:00Z", "2027-04-03T15:30:00Z"},
		{"2027-04-03T15:30:00Z", "2027-04-03T16:30:00Z"},
	} {
		after, e := time.Parse(time.RFC3339, p.after)
		if e != nil {
			t.Fatal(e)
		}
		got, e := cronSchedule.nextCheckAfter(after.UnixMilli())
		if e != nil || time.UnixMilli(got).UTC().Format(time.RFC3339) != p.want {
			t.Fatal(p, time.UnixMilli(got).UTC(), e)
		}
	}
	for _, text := range []string{"@daily", "0 0 * * * *", "CRON_TZ=UTC 0 9 * * *", "0 24 * * *", "*/0 * * * *", "0 0 * * *; touch /tmp/a", "0 0 * * *\n"} {
		if _, e := parseResourceCron(text, "UTC"); !errors.Is(e, ErrInvalid) {
			t.Fatal(text, e)
		}
	}
	if _, e := parseResourceCron("0 9 * * MON-FRI", "Local"); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	impossible := Resource{ScheduleMode: resourceCron, ScheduleCron: "0 0 31 FEB *", ScheduleZone: "UTC"}
	if _, e := impossible.nextCheckAfter(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()); !errors.Is(e, ErrInvalid) {
		t.Fatal("impossible dates", e)
	}
	if _, e := parseResourceCron("15,45 9-17/2 * JAN-MAR MON-FRI", "Australia/Melbourne"); e != nil {
		t.Fatal(e)
	}
}

func TestResourceCheckScheduleDueOrderAndEdits(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2030, 1, 1, 21, 58, 0, 0, time.UTC) // 08:58 Melbourne
	card, e := s.Put(owner, Put{Title: "Schedule test", Tags: []string{"project:alpha"}})
	if e != nil {
		t.Fatal(e)
	}
	writer, _ := agent(t, s, "alpha", "project:alpha")
	other, _ := agent(t, s, "beta", "project:beta")
	spec := Resource{CardID: card.ID, Provider: "github", Repository: "example/repo", Kind: "issue", Identifier: "1", ScheduleMode: resourceCron, ScheduleCron: "0 9 * * *", ScheduleZone: "Australia/Melbourne"}
	cr, e := s.CreateResource(owner, spec)
	if e != nil {
		t.Fatal(e)
	}
	if again, e := s.CreateResource(owner, spec); e != nil || again.ID != cr.ID {
		t.Fatal(again, e)
	}
	interval := resourceAdd(t, s, card, "issue", "2")
	if _, e = s.ListResources(other, ResourceFilter{DueOnly: true}); e != nil {
		t.Fatal(e)
	}
	got, e := s.ListResources(other, ResourceFilter{DueOnly: true})
	if e != nil || len(got.Resources) != 0 {
		t.Fatal(got, e)
	}
	if page, e := s.ListResources(writer, ResourceFilter{DueOnly: true, Limit: 1}); e != nil || len(page.Resources) != 1 || page.NextOffset == nil {
		t.Fatal(page, e)
	}
	report := resourceObserve(t, s, writer, ObserveResourceInput{ResourceID: cr.ID, ExpectedRevision: cr.Revision, EventID: "first", State: "open", EvidenceURL: cr.URL})
	intervalReport := resourceObserve(t, s, writer, ObserveResourceInput{ResourceID: interval.ID, ExpectedRevision: interval.Revision, EventID: "second", State: "open", EvidenceURL: interval.URL})
	if v := resourceGet(t, s, writer, cr.ID); v.Due || v.DueMS != now.Add(2*time.Minute).UnixMilli() || v.ScheduleMode != resourceCron || v.CheckMinutes != 0 {
		t.Fatal(v)
	}
	if v := resourceGet(t, s, writer, interval.ID); v.Due || v.DueMS != now.Add(5*time.Minute).UnixMilli() || v.ScheduleMode != resourceInterval {
		t.Fatal(v)
	}
	*now = now.Add(72 * time.Hour)
	page, e := s.ListResources(writer, ResourceFilter{DueOnly: true, Limit: 1})
	if e != nil || len(page.Resources) != 1 || page.Resources[0].ID != cr.ID || page.NextOffset == nil {
		t.Fatal(page, e)
	}
	page, e = s.ListResources(writer, ResourceFilter{DueOnly: true, Limit: 1, Offset: *page.NextOffset})
	if e != nil || len(page.Resources) != 1 || page.Resources[0].ID != interval.ID {
		t.Fatal(page, e)
	}
	if e = s.PauseResource(owner, cr.ID, report.Revision, true); e != nil {
		t.Fatal(e)
	}
	if v := resourceGet(t, s, owner, cr.ID); v.Due || !v.Paused {
		t.Fatal(v)
	}
	if e = s.PauseResource(owner, cr.ID, report.Revision+1, false); e != nil {
		t.Fatal(e)
	}
	if v := resourceGet(t, s, owner, cr.ID); !v.Due {
		t.Fatal(v)
	}
	latest := resourceObserve(t, s, writer, ObserveResourceInput{ResourceID: cr.ID, ExpectedRevision: report.Revision + 2, EventID: "catchup", State: "open", EvidenceURL: cr.URL})
	if v := resourceGet(t, s, writer, cr.ID); v.Due || v.DueMS != now.Add(2*time.Minute).UnixMilli() {
		t.Fatal(v)
	}
	choice := Resource{ScheduleMode: resourceCron, ScheduleCron: "0 10 * * *", ScheduleZone: "Australia/Melbourne"}
	if e = s.SetResourceSchedule(writer, cr.ID, latest.Revision, choice); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if e = s.SetResourceSchedule(owner, cr.ID, latest.Revision-1, choice); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if e = s.SetResourceSchedule(owner, cr.ID, latest.Revision, choice); e != nil {
		t.Fatal(e)
	}
	if v := resourceGet(t, s, owner, cr.ID); v.Revision != latest.Revision+1 || v.Latest.ID != latest.ID || v.DueMS != now.Add(62*time.Minute).UnixMilli() {
		t.Fatal(v)
	}
	if e = s.SetResourceSchedule(owner, interval.ID, intervalReport.Revision, Resource{ScheduleMode: resourceInterval, CheckMinutes: 60}); e != nil {
		t.Fatal(e)
	}
	if v := resourceGet(t, s, owner, interval.ID); !v.Due || v.DueMS != intervalReport.CheckedMS+3600000 {
		t.Fatal(v)
	}
}

func TestResourceCheckScheduleMigrationFromV38(t *testing.T) {
	files, e := wallDB.Migrations()
	if e != nil {
		t.Fatal(e)
	}
	entries, e := fs.ReadDir(files, ".")
	if e != nil {
		t.Fatal(e)
	}
	oldFiles := fstest.MapFS{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() >= "00046" {
			continue
		}
		data, e := fs.ReadFile(files, entry.Name())
		if e != nil {
			t.Fatal(e)
		}
		oldFiles[entry.Name()] = &fstest.MapFile{Data: data}
	}
	db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "resource-v38.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if e = migrateStoreWith(db, oldFiles); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO cards(id,title,status,namespace,external_id,created,updated) VALUES('old','Old','inbox','','',1,1);
      INSERT INTO resource_links(id,card_id,provider,origin,repository,kind,identifier,parent_id,expected_commit,expected_branch,check_minutes,revision,paused) VALUES ('checked','old','github','https://github.com','example/repo','issue','1','','','',17,7,1),('initial','old','github','https://github.com','example/repo','issue','2','','','',60,1,0);
      INSERT INTO resource_observations VALUES('obs','checked',7,'owner','open','','https://github.com/example/repo/issues/1',12345,0,'','')`); e != nil {
		t.Fatal(e)
	}
	s, e := OpenStore(db)
	if e != nil {
		t.Fatal(e)
	}
	v := resourceGet(t, s, owner, "checked")
	if v.ScheduleMode != resourceInterval || v.CheckMinutes != 17 || v.DueMS != 12345+17*60000 || v.Revision != 7 || !v.Paused || v.Latest.ID != "obs" {
		t.Fatal(v)
	}
	if v = resourceGet(t, s, owner, "initial"); v.DueMS != 0 || !v.Due {
		t.Fatal(v)
	}
}

func TestResourceCheckScheduleHTTP(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	cookie, session, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	card, e := s.Put(owner, Put{Title: "External"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.setUserTimezone(owner, "Australia/Melbourne", false); e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	pagePath := "/cards/" + card.ID + "?tab=external"
	route := "/cards/" + card.ID + "/resources"
	get := httptest.NewRequest(http.MethodGet, pagePath, nil)
	get.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, get)
	for _, needle := range []string{"Approximate interval", "Advanced cron schedule", "name=\"schedule_zone\" value=\"Australia/Melbourne\"", "not an exact execution promise", "name=\"provider_origin\""} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), needle) {
			t.Fatal(needle, w.Code, w.Body.String())
		}
	}
	post := func(path string, v url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(v.Encode()))
		req.Header.Set("Origin", "http://example.test")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, req)
		return w
	}
	nav := (queueOrigin{Path: "/", Name: "Inbox"}).forCard(card).token()
	form := url.Values{"csrf": {session.CSRF}, "origin": {nav}, "provider_origin": {""}, "provider": {"github"}, "repository": {"example/repo"}, "kind": {"issue"}, "identifier": {"3"}, "schedule_mode": {"cron"}, "schedule_cron": {"0 9 * * 1-5"}, "schedule_zone": {"Australia/Melbourne"}, "check_preset": {"custom"}, "custom_check_minutes": {"bad ignored"}}
	if w = post(route, form); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	page, e := s.ListResources(owner, ResourceFilter{CardID: card.ID})
	if e != nil || len(page.Resources) != 1 {
		t.Fatal(page, e)
	}
	v := page.Resources[0]
	if v.Origin != "https://github.com" {
		t.Fatal("navigation origin displaced provider default", v.Origin)
	}
	for _, legacy := range []bool{false, true} {
		identifier := "4"
		if legacy {
			identifier = "5"
		}
		other := url.Values{"csrf": {session.CSRF}, "origin": {nav}, "provider_origin": {"https://gitlab.example.test"}, "provider": {"gitlab"}, "repository": {"example/repo"}, "kind": {"issue"}, "identifier": {identifier}, "schedule_mode": {"interval"}, "check_preset": {"60"}}
		if legacy {
			other.Del("provider_origin")
			other.Add("origin", "https://gitlab.example.test")
		}
		if w = post(route, other); w.Code != 303 {
			t.Fatal("provider origin form", legacy, w.Code, w.Body.String())
		}
	}
	page, e = s.ListResources(owner, ResourceFilter{CardID: card.ID})
	if e != nil || len(page.Resources) != 3 {
		t.Fatal(page, e)
	}
	for _, resource := range page.Resources {
		if resource.Provider == "gitlab" && resource.Origin != "https://gitlab.example.test" {
			t.Fatal("wrong persisted provider origin", resource)
		}
	}
	edit := url.Values{"csrf": {session.CSRF}, "expected_revision": {strconv.FormatInt(v.Revision, 10)}, "schedule_mode": {"interval"}, "check_preset": {"1440"}, "schedule_cron": {"invalid ignored"}}
	if w = post(route+"/"+v.ID+"/schedule", edit); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = post(route+"/"+v.ID+"/schedule", edit); w.Code != 409 {
		t.Fatal("stale revision", w.Code)
	}
	if v = resourceGet(t, s, owner, v.ID); v.ScheduleMode != resourceInterval || v.CheckMinutes != 1440 || v.ScheduleCron != "" || v.ScheduleZone != "" {
		t.Fatal(v)
	}
}
