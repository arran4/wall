package wall

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestCardContextualControls(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	token, sess, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	p, _ := agent(t, s, "example", "project:example")
	c, e := s.Put(owner, Put{
		Title: "Synthetic card", Status: "inbox", Link: "https://example.test/issue/1",
		Namespace: "project:example", ExternalID: "1", Tags: []string{"project:example"}, Labels: []string{"review"},
	})
	if e != nil {
		t.Fatal(e)
	}
	path := "/cards/" + c.ID
	request := func(method, route string, values url.Values, logged bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path+route, strings.NewReader(values.Encode()))
		req.Header.Set("Origin", "http://example.test")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if logged {
			req.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, req)
		return w
	}
	get := func() Card {
		t.Helper()
		got, e := s.Get(owner, c.ID, 0, 20)
		if e != nil {
			t.Fatal(e)
		}
		return got.Card
	}
	update := func(values url.Values, expected int64, status int) {
		t.Helper()
		values.Set("csrf", sess.CSRF)
		values.Set("expected_revision", strconv.FormatInt(expected, 10))
		w := request("POST", "/update", values, true)
		if w.Code != status {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	w := request("GET", "", nil, true)
	for _, want := range []string{"Status: ", "Labels +", "Access +", ">Edit</summary>", "data-dialog-editor", "Back to Inbox", "Schedule", "Mark unread"} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("missing %q: %d %s", want, w.Code, w.Body.String())
		}
	}
	if strings.Count(w.Body.String(), ">Edit</summary>") != 1 || strings.Index(w.Body.String(), ">Edit</summary>") < strings.Index(w.Body.String(), ">Actions</summary>") {
		t.Fatal("card edit must be a single card Actions entry")
	}
	if strings.Contains(w.Body.String(), "Edit card / status / defer") {
		t.Fatal("old combined form remains")
	}
	update(url.Values{"status": {"done"}}, c.Revision, 303)
	got := get()
	if got.Status != "done" || got.Title != c.Title || got.Link != c.Link || len(got.Tags) != 1 || len(got.Labels) != 1 {
		t.Fatal(got)
	}
	update(url.Values{"defer": {"2030-02-03"}}, got.Revision, 400)
	update(url.Values{"status": {"inbox"}}, got.Revision, 303)
	got = get()
	prefs, e := readScheduleSettings(s.db, owner)
	if e != nil {
		t.Fatal(e)
	}
	w = request("POST", "/schedule/preview", url.Values{"preference_version": {prefs.Version}, "csrf": {sess.CSRF}, "expected_revision": {strconv.FormatInt(got.Revision, 10)}, "due_preset": {"custom"}, "due_local": {"2030-02-03T09:12"}, "return_status": {"inbox"}, "return_actor": {"owner"}}, true)
	previewToken := scheduleTokenFromResponse(t, w)
	w = request("POST", "/schedule", url.Values{"csrf": {sess.CSRF}, "schedule_token": {previewToken}}, true)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	got = get()
	if got.Schedule == nil || got.Status != "scheduled" {
		t.Fatal(got)
	}
	w = request("POST", "/schedule/cancel", url.Values{"csrf": {sess.CSRF}, "expected_revision": {strconv.FormatInt(got.Revision, 10)}, "timer_action": {"return-now"}}, true)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	got = get()
	if got.Schedule != nil || got.Status != "inbox" || got.DeferUntil != 0 {
		t.Fatal(got)
	}
	update(url.Values{"status": {"done"}}, got.Revision, 303)
	got = get()
	update(url.Values{"labels": {"ready"}}, got.Revision, 303)
	got = get()
	if len(got.Labels) != 1 || got.Labels[0] != "ready" || got.Link != c.Link {
		t.Fatal(got)
	}
	update(url.Values{"title": {"Renamed"}, "link": {""}}, got.Revision, 303)
	got = get()
	if got.Title != "Renamed" || got.Link != "" || got.Status != "done" {
		t.Fatal(got)
	}
	update(url.Values{"status": {"inbox"}}, c.Revision, 409)
	update(url.Values{"tags": {"defer:2030-03-01"}}, got.Revision, 400)
	update(url.Values{"tags": {""}}, got.Revision, 400) // namespace remains mandatory
	update(url.Values{"status": {"done", "inbox"}}, got.Revision, 400)
	update(url.Values{"status": {"unread"}}, got.Revision, 400)
	for _, operation := range []string{"unread", "read"} {
		w = request("POST", "/read", url.Values{"csrf": {sess.CSRF}, "read_state": {operation}}, true)
		want := operation == "unread"
		if w.Code != 303 || get().Unread != want {
			t.Fatal(operation, w.Code, get())
		}
		page, e := s.List(owner, Filter{Status: "all", Unread: true})
		if e != nil || (len(page.Cards) == 1) != want {
			t.Fatal(page, e)
		}
		other, e := s.Get(p, c.ID, 0, 20)
		if e != nil || other.Card.Unread {
			t.Fatal("owner read state leaked", other, e)
		}
	}
	// Merely fetching the HTTP card or opening it in an agent API remains
	// read-only. The visible browser POST acknowledges only its snapshot.
	if _, e = s.Append(p, c.ID, "First visible reply", false, nil); e != nil {
		t.Fatal(e)
	}
	first, e := s.Get(owner, c.ID, 0, 20)
	if e != nil {
		t.Fatal(e)
	}
	if !first.Card.Unread || first.ReadThrough <= 0 {
		t.Fatal(first)
	}
	w = request("GET", "", nil, true)
	if w.Code != 200 || !get().Unread || !strings.Contains(w.Body.String(), "data-unread=\"true\"") {
		t.Fatal(w.Code, get())
	}
	if _, e = s.Append(p, c.ID, "Newer reply", false, nil); e != nil {
		t.Fatal(e)
	}
	w = request("POST", "/read", url.Values{"csrf": {sess.CSRF}, "read_state": {"opened"}, "through": {strconv.FormatInt(first.ReadThrough, 10)}}, true)
	if w.Code != 204 || !get().Unread {
		t.Fatal(w.Code, get())
	}
	latest, e := s.Get(owner, c.ID, 0, 20)
	if e != nil {
		t.Fatal(e)
	}
	w = request("POST", "/read", url.Values{"csrf": {sess.CSRF}, "read_state": {"opened"}, "through": {strconv.FormatInt(latest.ReadThrough, 10)}}, true)
	if w.Code != 204 || get().Unread {
		t.Fatal(w.Code, get())
	}
	w = request("POST", "/read", url.Values{"csrf": {"wrong"}, "read_state": {"unread"}}, true)
	if w.Code != 403 || get().Unread {
		t.Fatal(w.Code)
	}
	w = request("POST", "/update", url.Values{"csrf": {sess.CSRF}, "expected_revision": {strconv.FormatInt(got.Revision, 10)}, "tags": {"project:example,project:other"}}, false)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}

func TestQueuePillFilterLinksKeepNamespacesSeparate(t *testing.T) {
	p := pageData{View: "all", Search: "Link.Host(example.test)", TagQuery: "project:a OR project:b", LabelQuery: "ready"}
	base, e := combineLegacySearch(p.Search, p.TagQuery, p.LabelQuery)
	if e != nil {
		t.Fatal(e)
	}
	for _, tt := range []struct {
		url, field, tag string
		exclude         bool
	}{
		{p.QueueTagURL("review", true, false), "Label", "review", false},
		{p.QueueTagURL("project:a", false, true), "Tag", "project:a", true},
	} {
		u, e := url.Parse(tt.url)
		if e != nil {
			t.Fatal(e)
		}
		want, e := addCardSearchTerm(base, tt.field, tt.tag, tt.exclude)
		if e != nil {
			t.Fatal(e)
		}
		q := u.Query()
		if q.Has("view") || q.Get("tags") != "" || q.Get("labels") != "" || q.Get("q") != want {
			t.Fatal(q)
		}
	}
	u, e := url.Parse(p.QueueViewURL("done"))
	if e != nil || u.Query().Has("view") || u.Query().Has("tags") || u.Query().Has("labels") || u.Query().Get("q") != `=status("done")` {
		t.Fatal(u, e)
	}
}

func TestCardActionMenuDirectAgentHandoff(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	p, _ := agent(t, s, "assigned", "project:menu")
	c, e := s.PutWithInitialPostKind(p, Put{Title: "Agent menu proof", Namespace: "project:menu", ExternalID: "agent-menu", Tags: []string{"project:menu"}, NextActor: NextOwner}, "Review", CommentAction)
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	path := "/cards/" + c.ID
	request := func(method, suffix string, v url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path+suffix, strings.NewReader(v.Encode()))
		r.Header.Set("Origin", "http://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	w := request("GET", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Send to agent queue") || !strings.Contains(w.Body.String(), "Change agent preference") {
		t.Fatal(w.Code, w.Body.String())
	}
	// Explicit shared routing choice uses the existing guarded claim transaction.
	v := url.Values{"csrf": {session.CSRF}, "expected_revision": {strconv.FormatInt(c.Revision, 10)}, "status": {"route_agent"}, "send_agent": {p.ID}}
	if w = request("POST", "/update", v); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	th, e := s.Get(owner, c.ID, 0, 10)
	if e != nil || th.Card.Status != "inbox" || th.Card.NextActor != NextAssignedAgent || th.Card.Assignment.AgentID != p.ID || th.Card.OpenActions != 1 {
		t.Fatal(th, e)
	}
	if strings.Contains(request("GET", "", nil).Body.String(), `data-open-routing="route_agent"`) {
		t.Fatal("already queued card has redundant direct action")
	}
	if w = request("POST", "/update", v); w.Code != 409 {
		t.Fatal("stale actor handoff", w.Code)
	}
	v.Set("expected_revision", strconv.FormatInt(th.Card.Revision, 10))
	v.Del("send_agent")
	v.Set("status", "blocked")
	v.Set("status_reason", "Fixture waiting reason")
	if w = request("POST", "/update", v); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if strings.Contains(request("GET", "", nil).Body.String(), `data-open-routing="route_agent"`) {
		t.Fatal("blocked card offered direct queue action")
	}
}
