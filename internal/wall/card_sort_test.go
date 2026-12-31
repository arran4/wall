package wall

import (
	"errors"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestStructuredCardSort(t *testing.T) {
	s, now := newStore(t)
	p, _ := agent(t, s, "reader", "project:a")
	create := func(title, tag string) Card {
		t.Helper()
		*now = now.Add(time.Second)
		c, e := s.Put(owner, Put{Title: title, Tags: []string{tag}, Labels: []string{"review"}})
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	z := create("Zulu", "project:a")
	a := create("alpha", "project:a")
	b := create("Beta", "project:a")
	create("A secret", "project:b")
	*now = now.Add(time.Second)
	name := "Zulu"
	if _, e := s.Update(owner, Update{ID: z.ID, Title: &name, DeferUntil: func() *int64 { v := now.Add(time.Hour).UnixMilli(); return &v }()}); e != nil {
		t.Fatal(e)
	}
	ids := func(q string, offset, limit int) []string {
		t.Helper()
		page, e := s.List(p, Filter{Status: "all", Search: q, Offset: offset, Limit: limit})
		if e != nil {
			t.Fatal(q, e)
		}
		result := []string{}
		for _, c := range page.Cards {
			result = append(result, c.ID)
		}
		return result
	}
	for _, tt := range []struct {
		q    string
		want []string
	}{
		{"=OrderBy(Title, asc)", []string{a.ID, b.ID, z.ID}},
		{"=OrderBy(Title,desc)", []string{z.ID, b.ID, a.ID}},
		{"=Label(review) OrderBy(Created asc)", []string{z.ID, a.ID, b.ID}},
		{"=AND(Label(review), NOT(New())) OrderBy(Updated, desc)", []string{z.ID, b.ID, a.ID}},
		{"=AND(Label(review),NOT(New())) OrderBy(updated,asc)", []string{a.ID, b.ID, z.ID}},
		{"=OrderBy(Deferred,desc)", append([]string{z.ID}, reverseSortedIDs(a.ID, b.ID)...)},
		{"=Label(review)", []string{z.ID, b.ID, a.ID}},
	} {
		if got := ids(tt.q, 0, 100); !reflect.DeepEqual(got, tt.want) {
			t.Fatal(tt.q, got, tt.want)
		}
		if got := ids(tt.q, 1, 1); !reflect.DeepEqual(got, tt.want[1:2]) {
			t.Fatal("pagination", tt.q, got)
		}
	}
	if _, e := s.Append(owner, a.ID, "new post", false, nil); e != nil {
		t.Fatal(e)
	}
	if got := ids("=New() OrderBy(Updated,desc)", 0, 100); !reflect.DeepEqual(got, ids("=Unread() OrderBy(Updated,desc)", 0, 100)) || !reflect.DeepEqual(got, []string{a.ID}) {
		t.Fatal("new alias", got)
	}
	q, e := addCardSearchTerm("=OrderBy(Title,desc)", "Label", "review", false)
	if e != nil || !strings.HasSuffix(q, "OrderBy(title,desc)") || !reflect.DeepEqual(ids(q, 0, 100), []string{z.ID, b.ID, a.ID}) {
		t.Fatal(q, e)
	}
	q, e = combineLegacySearch("=OrderBy(Title,desc)", "project:a", "review")
	if e != nil || !strings.HasSuffix(q, "OrderBy(title,desc)") || !reflect.DeepEqual(ids(q, 0, 100), []string{z.ID, b.ID, a.ID}) {
		t.Fatal(q, e)
	}
	if e = s.saveQueueShortcuts(owner, []QueueShortcut{{Name: "By title", View: "all", Search: q}}); e != nil {
		t.Fatal(e)
	}
	shortcuts, e := s.queueShortcuts(owner)
	if e != nil || len(shortcuts) != 1 {
		t.Fatal(shortcuts, e)
	}
	buttons := queueButtons(shortcuts, "all", "", "", "")
	u, e := url.Parse(buttons[0].URL)
	if e != nil || u.Query().Get("q") != q {
		t.Fatal(buttons, e)
	}
	for _, bad := range []string{
		"=OrderBy(Unknown,asc)", "=OrderBy(Updated,random)", "=OrderBy(Title,asc) OrderBy(Updated,desc)",
		"=OrderBy(Title,asc) Label(review)", "=AND(Label(review),OrderBy(Title,asc))",
		"=NOT(OrderBy(Title,asc))", "=Label(review) OrderBy(Title,asc,desc)", "=OrderBy(Title;DROP,asc)",
		"=OrderBy(Title,asc) OR Label(review)", "=AND(Label(review),)", "=AND(Label(review),,NOT(New()))",
	} {
		if _, e = s.List(p, Filter{Status: "all", Search: bad}); !errors.Is(e, ErrInvalid) {
			t.Fatal("accepted invalid", bad, e)
		}
	}
}
func reverseSortedIDs(ids ...string) []string {
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	return ids
}

func TestAssignmentFormulaParity(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "alpha", "agent:shared")
	b, _ := agent(t, s, "beta", "agent:shared")
	card, e := s.Capture(Put{}, "Assignment", &CardAssignment{AgentID: a.ID, Tag: "agent:shared"})
	if e != nil {
		t.Fatal(e)
	}
	for _, p := range []Principal{owner, a, b} {
		for _, pending := range []bool{false, true} {
			query := "=Assigned()"
			if pending {
				query = "=TriagePending()"
			}
			legacy, e := s.List(p, Filter{Status: "all", Assigned: !pending, TriagePending: pending})
			if e != nil {
				t.Fatal(e)
			}
			formula, e := s.List(p, Filter{Status: "all", Search: query + " OrderBy(Updated,desc)"})
			if e != nil || !reflect.DeepEqual(formula, legacy) {
				t.Fatal(p, query, formula, legacy, e)
			}
		}
	}
	if _, e = s.SetAssignment(a, card.ID, card.Revision, nil, true); e != nil {
		t.Fatal(e)
	}
	page, e := s.List(a, Filter{Status: "all", Search: "=AND(Assigned(),NOT(TriagePending()))"})
	if e != nil || len(page.Cards) != 1 || page.Cards[0].ID != card.ID {
		t.Fatal(page, e)
	}
}
