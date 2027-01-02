package wall

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"
)

func TestQueueOriginStablePositionAndCurrentEligibility(t *testing.T) {
	s, _ := newStore(t)
	cards := []Card{}
	for _, title := range []string{"A", "B", "C", "D"} {
		c, e := s.Put(owner, Put{Title: title, Tags: []string{"agent:one"}})
		if e != nil {
			t.Fatal(e)
		}
		cards = append(cards, c)
	}
	sort.Slice(cards, func(i, j int) bool { return cards[i].ID < cards[j].ID })
	// Test equal timestamps and ID tie in both directions.
	q := "=Status(inbox) OrderBy(created,asc)"
	o := queueOrigin{Search: q, Name: "Inbox oldest", Path: "/", Opened: 100}.forCard(cards[1])
	before, e := s.adjacentQueueCard(owner, o, true)
	if e != nil || before.ID != cards[0].ID {
		t.Fatal(before, e)
	}
	after, e := s.adjacentQueueCard(owner, o, false)
	if e != nil || after.ID != cards[2].ID {
		t.Fatal(after, e)
	}
	// Current anchor survives completion/movement and a later candidate is skipped.
	done := "done"
	for _, c := range []Card{cards[1], cards[2]} {
		if _, e = s.Update(owner, Update{ID: c.ID, Status: &done}); e != nil {
			t.Fatal(e)
		}
	}
	after, e = s.adjacentQueueCard(owner, o, false)
	if e != nil || after.ID != cards[3].ID {
		t.Fatal(after, e)
	}
	if c, e := s.adjacentQueueCard(owner, o.forCard(after), false); e != nil || c.ID != "" {
		t.Fatal(c, e)
	}
	// Second tab sorts independently by title, not a mutable global cursor.
	reverse := queueOrigin{Search: "=Status(inbox) OrderBy(title,desc)", Name: "Reverse", Path: "/", Opened: 200}.forCard(cards[0])
	parsed, e := parseQueueOrigin(reverse.token())
	if e != nil || parsed != reverse || parsed.Opened == o.Opened {
		t.Fatal(parsed, e)
	}
	if _, e = parseQueueOrigin((queueOrigin{Search: q, Name: "bad", Path: "//outside.test", ID: o.ID, Key: o.Key}).token()); e == nil {
		t.Fatal("external return accepted")
	}
	p, _ := agent(t, s, "unrelated", "agent:two")
	if c, e := s.adjacentQueueCard(p, o, false); e != nil || c.ID != "" {
		t.Fatal("scope bypass", c, e)
	}
}

func TestQueueOriginHTTPAndNativeRedirect(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	tok, sess, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	c, e := s.Put(owner, Put{Title: "Fixture", Status: "blocked"})
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	q := "=Status(blocked) OrderBy(created,desc)"
	p := pageData{Search: q, QueueButtons: []queueButton{{Name: "Blocked oldest", Current: true}}}
	dest := p.QueueCardURL(c)
	u, e := url.Parse(dest)
	if e != nil {
		t.Fatal(e)
	}
	o, e := parseQueueOrigin(u.Query().Get("origin"))
	if e != nil || o.Search != q || o.Opened != 0 || o.Name != "Blocked oldest" {
		t.Fatal(o, e)
	}
	req := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://example.test"+path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://example.test")
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	w := req("GET", dest, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Back to Blocked oldest") {
		t.Fatal(w.Code, w.Body.String())
	}
	r := httptest.NewRequest("GET", "https://example.test"+c.URL, nil)
	r.Header.Set("X-Wall-Fragment", "1")
	r.Header.Set("X-Wall-Origin", o.token())
	r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
	w = httptest.NewRecorder()
	app.Handler().ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Back to Blocked oldest") || strings.Contains(w.Body.String(), "href=\""+c.URL+"?origin=") {
		t.Fatal(w.Code, w.Body.String())
	}
	r.Header.Set("X-Wall-Origin", "invalid")
	w = httptest.NewRecorder()
	app.Handler().ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Back to Inbox") {
		t.Fatal("invalid header fallback", w.Code)
	}
	if w = req("GET", c.URL, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Back to Inbox") {
		t.Fatal("deep link fallback", w.Code)
	}
	// Native actions redirect to a clean card URL. Enhanced requests carry the context separately.
	form := url.Values{"csrf": {sess.CSRF}, "origin": {o.token()}, "read_state": {"unread"}}
	w = req("POST", c.URL+"/read", form)
	loc, _ := url.Parse(w.Header().Get("Location"))
	if w.Code != 303 || loc.Query().Has("origin") {
		t.Fatal(w.Code, w.Header())
	}
}

func TestQueueTitlePreservesPresetWithoutLeakingQuery(t *testing.T) {
	q, _ := queueViewSearch("inbox", "")
	if got := queueTitle(queueButtons(defaultQueueShortcuts(), "all", q, "", ""), q); got != "Inbox" {
		t.Fatal(got)
	}
	custom := "private unshared search phrase"
	if got := queueTitle(queueButtons(defaultQueueShortcuts(), "all", custom, "", ""), custom); got != "Search" {
		t.Fatal(got)
	}
}

func TestDefaultCompletionPresetKeepsComposableReadFilters(t *testing.T) {
	completed := false
	for _, v := range defaultQueueShortcuts() {
		if v.Name == "New" || v.Name == "Unread" {
			t.Fatal("standalone read queue is not default")
		}
		if v.Name == "Closed unread" {
			completed = true
		}
	}
	if !completed {
		t.Fatal("missing completed unread")
	}
	q, e := queueViewSearch("unread", "")
	if e != nil || !strings.Contains(strings.ToLower(q), "new()") {
		t.Fatal(q, e)
	}
}

func TestAgentQueueQuickFillUsesActiveID(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-queue-password"); e != nil {
		t.Fatal(e)
	}
	p, _ := agent(t, s, "Writer", "agent:shared")
	_, _ = agent(t, s, "Same tag", "agent:shared")
	a, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	q, e := queueViewSearch("agent-queues", "")
	if e != nil {
		t.Fatal(e)
	}
	q, e = addCardSearchTerm(q, "assignedto", p.ID, false)
	if e != nil {
		t.Fatal(e)
	}
	buttons, e := a.agentQueueButtons(q, "/")
	if e != nil || len(buttons) != 8 {
		t.Fatal(buttons, e)
	}
	for _, b := range buttons {
		u, e := url.Parse(b.URL)
		if e != nil {
			t.Fatal(e)
		}
		if b.Name == "Agent Writer" {
			if !b.Current || u.Query().Get("q") != q {
				t.Fatal(b)
			}
		} else if b.Current {
			t.Fatal(b)
		}
	}
	if queueTitle(buttons, q) != "Agent Writer" {
		t.Fatal(buttons)
	}
	reader, _, e := s.AddAgent("Read only", []string{"agent:shared"}, false)
	if e != nil {
		t.Fatal(e)
	}
	revoked, _, e := s.AddAgent("Revoked", []string{"agent:shared"})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Revoke(revoked.ID); e != nil {
		t.Fatal(e)
	}
	custom := `=AND(Tag(agent:shared) Status(blocked)) OrderBy(Created,asc)`
	expanded, e := a.agentQueueButtons(custom, collectionURL("project:fixture"))
	if e != nil {
		t.Fatal(e)
	}
	found := map[string]bool{}
	for _, b := range expanded {
		if b.AgentID != p.ID && b.AgentID != reader.ID && b.AgentID != revoked.ID {
			continue
		}
		u, e := url.Parse(b.URL)
		if e != nil {
			t.Fatal(e)
		}
		actual := u.Query().Get("q")
		if b.AgentID == reader.ID || b.AgentID == revoked.ID {
			if b.MenuLabel == "Queue" {
				t.Fatal("non-writer offered actionable inbox", b)
			}
		}
		if b.MenuLabel == "Add assignment filter to current search" {
			want, e := addCardSearchTerm(custom, "assignedto", b.AgentID, false)
			if e != nil || want != actual {
				t.Fatal("lost current query", b, e)
			}
			found[b.AgentID] = true
		}
		if b.MenuLabel == "All assigned work" {
			want, e := addCardSearchTerm("", "assignedto", b.AgentID, false)
			if e != nil || want != actual {
				t.Fatal("all assigned was not identity filter", b, e)
			}
		}
	}
	if len(found) != 3 {
		t.Fatal("agent registry incomplete", found)
	}
	collectionButtons, e := a.agentQueueButtons(q, collectionURL("project:fixture"))
	if e != nil || !strings.HasPrefix(collectionButtons[0].URL, collectionURL("project:fixture")+"?") {
		t.Fatal(collectionButtons, e)
	}
}

func TestConfiguredDefaultOriginUsesSavedQuickSearchName(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Bootstrap("synthetic-queue-password"); err != nil {
		t.Fatal(err)
	}
	a, err := NewApp(s, Config{BaseURL: "http://example.test"})
	if err != nil {
		t.Fatal(err)
	}
	q := defaultOrigin().Search
	if got := a.configuredDefaultOrigin(); got.Name != "Inbox" || got.Search != q {
		t.Fatalf("default: %+v", got)
	}
	if err := s.saveQueueShortcuts(owner, []QueueShortcut{{Name: "Personal review", View: "all", Search: q}}); err != nil {
		t.Fatal(err)
	}
	if got := a.configuredDefaultOrigin(); got.Name != "Personal review" || got.Search != q {
		t.Fatalf("renamed: %+v", got)
	}
	if err := s.saveQueueShortcuts(owner, []QueueShortcut{{Name: "Everything", View: "all", Search: "another"}}); err != nil {
		t.Fatal(err)
	}
	if got := a.configuredDefaultOrigin(); got.Name != "Search" || got.Search != q {
		t.Fatalf("unmatched: %+v", got)
	}
}
