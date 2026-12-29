package wall

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRelationshipCountDistinctScopedFragments(t *testing.T) {
	s, _ := newStore(t)
	source := relationPut(t, s, "Source", "inbox", "project:alpha")
	peer, _ := agent(t, s, "scoped", "project:alpha")
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	_, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	req := httptest.NewRequest(http.MethodGet, "https://example.test/ws", nil)
	sub := fragmentSubscription{Path: "/cards/" + source.ID + "?tab=relationships", Generation: 7}
	check := func(related, rules string) {
		t.Helper()
		msg := app.renderWallFragment(req, session, sub)
		if msg.Type != "fragment" || msg.Generation != 7 || !strings.Contains(msg.HTML, ">Relationships ("+related+")</a>") || !strings.Contains(msg.HTML, ">Rules ("+rules+")</a>") {
			t.Fatal(msg.Type, msg.HTML)
		}
	}
	check("0", "0")
	child, e := s.Fork(owner, Fork{ID: source.ID, Title: "Visible child", RequestID: "count-fork"})
	if e != nil {
		t.Fatal(e)
	}
	check("1", "0")
	relationAdd(t, s, Relation{SourceID: source.ID, TargetID: child.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Add: []string{"outcome:first"}}})
	relationAdd(t, s, Relation{SourceID: source.ID, TargetID: child.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Add: []string{"outcome:second"}}})
	check("1", "2")
	hidden := relationPut(t, s, "Hidden", "blocked", "project:beta")
	relationAdd(t, s, Relation{SourceID: source.ID, TargetID: hidden.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "inbox"}})
	check("2", "3")
	visible, e := s.Get(peer, source.ID, 0, 20)
	if e != nil {
		t.Fatal(e)
	}
	rel, e := s.ListRelations(peer, source.ID)
	if e != nil {
		t.Fatal(e)
	}
	view := pageData{Card: visible.Card, Parent: visible.Parent, Children: visible.Children, Prerequisites: visible.Prerequisites, Relations: rel.Relations}
	if view.RelationshipsCount() != 1 || len(rel.Relations) != 2 {
		t.Fatal("scoped projection count wrong", view.RelationshipsCount(), len(rel.Relations))
	}
}
func TestRelationshipCountPrerequisitesDeduplicated(t *testing.T) {
	view := pageData{Card: Card{ID: "self"}, Parent: &ForkLink{ID: "a"}, Children: []ForkLink{{ID: "a"}, {ID: ""}}, Relations: []RelationView{{Relation: Relation{SourceID: "a", TargetID: "self"}}}, Prerequisites: []PrerequisiteGroup{{TargetID: "self", Members: []PrerequisiteMember{{Relation: Relation{SourceID: "a"}}, {Relation: Relation{SourceID: "b"}}}}}}
	if got := view.RelationshipsCount(); got != 2 {
		t.Fatal(got)
	}
}
