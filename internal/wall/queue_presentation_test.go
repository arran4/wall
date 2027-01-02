package wall

import (
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestQueueCountsFullScopeAndUnreadDistinction(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "Writer", "project:queue")
	peer, _ := agent(t, s, "Peer", "project:queue")
	foreign, _ := agent(t, s, "Foreign", "project:foreign")
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var cards []Card
	for i := 0; i < 55; i++ {
		c, e := s.Put(owner, Put{Title: fmt.Sprintf("Count fixture %02d", i), Tags: []string{"project:queue"}, Labels: []string{"project:collection"}})
		must(e)
		cards = append(cards, c)
		_, e = s.Append(a, c.ID, "Agent initial comment", false, nil)
		must(e)
	}
	// 55 new/unread, independent of offset, sort and 50-item page.
	search := `=AND(Tag(project:queue) Label(project:collection)) OrderBy(Created,asc)`
	check := func(who Principal, q string, want queueCount) {
		t.Helper()
		got, e := s.queueCount(who, q)
		if e != nil || got != want {
			t.Fatalf("count %+v want %+v: %v (%s)", got, want, e, q)
		}
	}
	check(owner, search, queueCount{55, 55})
	page, e := s.List(owner, Filter{Status: "all", Search: search, Limit: 50})
	must(e)
	if len(page.Cards) != 50 || page.NextOffset == nil {
		t.Fatal("fixture not paginated")
	}
	must(s.MarkRead(owner, cards[0].ID, 0))
	must(s.MarkRead(owner, cards[1].ID, 0))
	check(owner, search, queueCount{53, 53})
	_, e = s.Append(a, cards[0].ID, "Later unread reply", false, nil)
	must(e)
	must(s.MarkUnread(owner, cards[1].ID))
	check(owner, search, queueCount{53, 55})
	// Own participation and explicit read/dismiss records are not new cards.
	_, e = s.Append(owner, cards[2].ID, "Owner participated", false, nil)
	must(e)
	check(owner, search, queueCount{52, 55})
	check(a, search, queueCount{0, 1})
	check(peer, search, queueCount{55, 55})
	check(foreign, search, queueCount{})
	// Hidden private messages do not affect peer unread/new counts or search.
	must(s.MarkRead(peer, cards[0].ID, 0))
	_, e = s.Append(a, cards[0].ID, "Invisible private evidence", true, nil)
	must(e)
	check(peer, search, queueCount{54, 54})
	check(peer, `=Text("Invisible private evidence")`, queueCount{})
	hidden, e := s.Put(owner, Put{Title: "Hidden other tenant-scope card", Tags: []string{"project:foreign"}, Labels: []string{"project:collection"}})
	must(e)
	_, e = s.Append(foreign, hidden.ID, "Hidden actor initial", false, nil)
	must(e)
	check(peer, `=Label(project:collection)`, queueCount{54, 54})
	check(owner, `=Label(project:collection)`, queueCount{53, 56})
	// A collection button adds its exact label rather than counting the global query.
	buttons := queueButtons([]QueueShortcut{{Name: "All fixtures", View: "all"}}, "all", "", "", "")
	must(s.countQueueButtons(peer, buttons, "project:collection"))
	if got := *buttons[0].Count; got != (queueCount{54, 54}) {
		t.Fatal(got)
	}
	other, _ := newStore(t)
	got, e := other.queueCount(owner, search)
	if e != nil || got != (queueCount{}) {
		t.Fatal("foreign store leaked", got, e)
	}
}

func TestQueueBlockerProjectionAndReturnLinks(t *testing.T) {
	s, now := newStore(t)
	p, _ := agent(t, s, "Visible peer", "project:visible")
	create := func(title, status, tag string) Card {
		t.Helper()
		c, e := s.Put(owner, Put{Title: title, Status: status, StatusReason: fixtureWaitingReason(status), Tags: []string{tag}})
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	source := create("Visible prerequisite", "inbox", "project:visible")
	hidden := create("Hidden prerequisite", "inbox", "project:hidden")
	target := create("Blocked work", "inbox", "project:visible")
	group := PrerequisiteDeclaration{Operation: "create", All: []PrerequisiteSource{{ID: source.ID, ExpectedRevision: source.Revision}, {ID: hidden.ID, ExpectedRevision: hidden.Revision}}, OnSuccess: RelationAction{Status: "inbox", NextActor: NextOwner}}
	target, e := s.Update(owner, Update{ID: target.ID, ExpectedRevision: &target.Revision, Prerequisites: &group})
	if e != nil || target.Status != "blocked" {
		t.Fatal(target, e)
	}
	b, e := s.queueBlockers(owner, []Card{target})
	if e != nil || len(b[target.ID]) != 2 {
		t.Fatal(b, e)
	}
	scoped, e := s.queueBlockers(p, []Card{target})
	if e != nil || len(scoped[target.ID]) != 0 {
		t.Fatal("invisible group leaked", scoped, e)
	}
	hold := create("Hold", "hold", "project:visible")
	if blockers := queueBlockersFrom(hold, nil, []RelationView{{Relation: Relation{TargetID: hold.ID, SourceID: source.ID, Enabled: true, Action: RelationAction{Status: "inbox"}}, TargetMatches: true}}); len(blockers) != 0 {
		t.Fatal("hold became a dependency")
	}
	// Actual timezone formatting and real return state are projected from the timer.
	due := now.Add(time.Hour).UnixMilli()
	scheduled := create("Scheduled work", "inbox", "project:visible")
	receipt, e := s.ScheduleCard(owner, ScheduleInput{CardID: scheduled.ID, ExpectedRevision: scheduled.Revision, EventID: "queue-schedule", DueMS: due, Action: RelationAction{Status: "inbox", NextActor: NextOwner}})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Bootstrap("synthetic-queue-password"); e != nil {
		t.Fatal(e)
	}
	cookie, _, e := s.Login("synthetic-queue-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	request := func(path string) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	query := `=Status(blocked) OrderBy(Created,asc)`
	context := queueOrigin{Search: query, Name: "Blocked oldest", Path: "/"}.forCard(target)
	queue := request(queueSearchURL(query))
	detail := request(originCardURL(target, context))
	for _, body := range []string{queue, detail} {
		for _, want := range []string{"Waiting for:", source.Title, hidden.Title, "data-queue-return="} {
			if !strings.Contains(body, want) {
				t.Fatal("missing", want)
			}
		}
	}
	for _, path := range []string{"/cards/" + receipt.Card.ID, queueSearchURL(`=Status(scheduled)`)} {
		if body := request(path); !strings.Contains(body, displayTime(due, time.UTC)) || !strings.Contains(body, "Return to inbox / owner") {
			t.Fatal("missing scheduled return", path)
		}
	}
	if _, e = s.setUserTimezone(owner, "Australia/Melbourne", false); e != nil {
		t.Fatal(e)
	}
	loc, _ := time.LoadLocation("Australia/Melbourne")
	if body := request("/cards/" + receipt.Card.ID); !strings.Contains(body, displayTime(due, loc)) {
		t.Fatal("local timezone not displayed")
	}
	// A direct card always uses the default Inbox, while explicit tab context
	// remains isolated and carries the exact filter and sort expression.
	p1 := pageData{OriginToken: context.token()}
	p2 := pageData{View: "queue", Search: "=Status(done)"}
	if p1.QueueHomeURL() != queueSearchURL(query) || p2.QueueHomeURL() != queueSearchURL("=Status(done)") {
		t.Fatal("queue context crossed tabs")
	}
	if body := request("/cards/" + target.ID); !strings.Contains(html.UnescapeString(body), `data-queue-return-link href="`+defaultOrigin().BackURL()+`"`) {
		t.Fatal("direct card lost Inbox fallback")
	}
	u, _ := url.Parse(p1.QueueHomeURL())
	if u.Query().Get("q") != query {
		t.Fatal(u)
	}
}
