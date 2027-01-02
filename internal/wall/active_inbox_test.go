package wall

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const activeInboxQuery = `=AND(status("inbox") OR(actionfor("owner") attentionfor("owner")))`
const formerInboxQuery = `=AND(NOT(status("done")) OR(actionfor("owner") attentionfor("owner")))`

func TestActiveOwnerInboxKeepsAttentionIndependentOfLifecycle(t *testing.T) {
	s, now := newStore(t)
	writer, _ := agent(t, s, "active-inbox-writer", "project:active-inbox")
	create := func(name, status string, attention bool) Card {
		t.Helper()
		card, err := s.PutWithInitialPostKind(writer, Put{
			Title: name, Namespace: "project:active-inbox", ExternalID: name,
			Tags: []string{"project:active-inbox"}, NextActor: NextAssignedAgent,
		}, "Agent status", CommentInformation)
		if err != nil {
			t.Fatal(err)
		}
		if attention {
			if _, err := s.AppendEventWithMetadata(writer, card.ID, "Directed notice", false, nil, "attention-"+name, PostMetadata{Kind: CommentInformation, OwnerAttention: true}); err != nil {
				t.Fatal(err)
			}
		}
		if status == "scheduled" {
			fresh, err := s.Get(owner, card.ID, 0, 10)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.ScheduleCard(owner, ScheduleInput{CardID: card.ID, ExpectedRevision: fresh.Card.Revision, EventID: "schedule-" + name, DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: NextOwner}}); err != nil {
				t.Fatal(err)
			}
		} else if status != "inbox" {
			fresh, err := s.Get(owner, card.ID, 0, 10)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.Update(owner, Update{ID: card.ID, Status: &status, StatusReason: "Fixture reason", ExpectedRevision: &fresh.Card.Revision}); err != nil {
				t.Fatal(status, err)
			}
		}
		fresh, err := s.Get(owner, card.ID, 0, 10)
		if err != nil || fresh.Card.Status != status {
			t.Fatal(status, fresh.Card, err)
		}
		return fresh.Card
	}

	ownerWork, err := s.Put(owner, Put{Title: "Ready owner work", Status: "inbox"})
	if err != nil {
		t.Fatal(err)
	}
	activeNotice := create("Ready notice", "inbox", true)
	ordinaryAgent := create("Agent work only", "inbox", false)
	var inactive []Card
	for _, status := range workflowStatuses {
		if status == "inbox" {
			continue
		}
		inactive = append(inactive, create("Inactive "+status, status, true))
	}
	query, err := queueViewSearch("inbox", "")
	if err != nil || query != activeInboxQuery {
		t.Fatal(query, err)
	}
	shortcut, err := s.queueShortcuts(owner)
	if err != nil || shortcut[0].Name != "Inbox" || shortcut[0].Search != activeInboxQuery {
		t.Fatal(shortcut, err)
	}
	if help := queueButtonHelp(query); help != "Actionable cards routed to your queue or with pending directed notices" {
		t.Fatal(help)
	}
	actual := func(q string) []string {
		t.Helper()
		page, err := s.List(owner, Filter{Status: "all", Search: q})
		if err != nil {
			t.Fatal(q, err)
		}
		var ids []string
		for _, card := range page.Cards {
			ids = append(ids, card.ID)
		}
		slices.Sort(ids)
		return ids
	}
	expected := []string{ownerWork.ID, activeNotice.ID}
	slices.Sort(expected)
	if got := actual(query); !reflect.DeepEqual(got, expected) {
		t.Fatal(query, got, expected)
	}
	// Historical broad query and explicit AttentionFor still include all
	// directed notices; the fix is the default view, not query semantics.
	attention := []string{activeNotice.ID}
	var closed string
	for _, card := range inactive {
		attention = append(attention, card.ID)
		if card.Status == "done" {
			closed = card.ID
		}
	}
	slices.Sort(attention)
	if got := actual("AttentionFor(owner)"); !reflect.DeepEqual(got, attention) {
		t.Fatal(got, attention)
	}
	closedUnread, err := queueViewSearch("completed-unread", "")
	if err != nil || !reflect.DeepEqual(actual(closedUnread), []string{closed}) {
		t.Fatal(closedUnread, err)
	}
	if got := actual(formerInboxQuery); len(got) != len(expected)+len(inactive)-1 {
		t.Fatal("custom former query changed", got)
	}
	if err := s.Bootstrap("synthetic-active-inbox"); err != nil {
		t.Fatal(err)
	}
	token, _, err := s.Login("synthetic-active-inbox")
	if err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(s, Config{BaseURL: "http://example.test"})
	if err != nil {
		t.Fatal(err)
	}
	httpPage := func(path string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		response := httptest.NewRecorder()
		app.Handler().ServeHTTP(response, req)
		if response.Code != 200 {
			t.Fatal(response.Code, response.Body.String())
		}
		return response.Body.String()
	}
	body := httpPage("/")
	for _, c := range []Card{ownerWork, activeNotice} {
		if !strings.Contains(body, c.Title) {
			t.Fatalf("active card missing from web Inbox: %s", c.Title)
		}
	}
	for _, c := range append(inactive, ordinaryAgent) {
		if strings.Contains(body, c.Title) {
			t.Fatalf("inactive card leaked into web Inbox: %s", c.Title)
		}
	}
	body = httpPage(queueSearchURL("AttentionFor(owner)"))
	for _, c := range inactive {
		if !strings.Contains(body, c.Title) {
			t.Fatalf("explicit notice lookup no longer finds %s", c.Title)
		}
	}
	body = httpPage(queueSearchURL(closedUnread))
	if !strings.Contains(body, "Inactive done") {
		t.Fatal("Closed unread missing closed notice")
	}
}
