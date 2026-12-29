package wall

import (
	"errors"
	"reflect"
	"sort"
	"testing"
	"time"
)

func TestUnifiedSearchParityAndScope(t *testing.T) {
	s, now := newStore(t)
	p, _ := agent(t, s, "reader", "project:a")
	a, e := s.Put(owner, Put{Title: "Alpha fox", Status: "inbox", Link: "https://github.com/a/x", Tags: []string{"project:a"}, Labels: []string{"review"}})
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.Put(owner, Put{Title: "Beta fox", Status: "done", Link: "https://example.test/a", Tags: []string{"project:a"}, Labels: []string{"archived"}, DeferUntil: now.Add(time.Hour).UnixMilli()})
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.Put(owner, Put{Title: "Secret fox", Status: "inbox", Link: "https://github.com/a/x", Tags: []string{"project:b"}, Labels: []string{"review"}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Append(p, a.ID, "one reply", false, nil); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Append(owner, b.ID, "owner message", false, nil); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Append(p, a.ID, "private sentinel", true, nil); e != nil {
		t.Fatal(e)
	}
	p2, _ := agent(t, s, "other", "project:a")
	names := func(p Principal, f Filter) []string {
		t.Helper()
		f.Status = "all"
		page, e := s.List(p, f)
		if e != nil {
			t.Fatal(f, e)
		}
		out := []string{}
		for _, c := range page.Cards {
			out = append(out, c.Title)
		}
		sort.Strings(out)
		return out
	}
	for _, tt := range []struct {
		p          Principal
		legacy     Filter
		expression string
	}{
		{owner, Filter{Search: "fox", TagQuery: "project:a AND NOT project:b", LabelQuery: "review OR archived"}, "=AND(Text(fox) Tag(project:a) NOT(Tag(project:b)) OR(Label(review) Label(archived)))"},
		{p, Filter{Search: "Link.Host(github.com)", TagQuery: "project:a", LabelQuery: "review"}, "Tag(project:a) AND Label(review) AND Link.Host(github.com)"},
		{owner, Filter{Unread: true}, "=Unread()"},
		{owner, Filter{Deferred: true}, "=Deferred()"},
		{p2, Filter{Search: "private sentinel"}, "=Text(\"private sentinel\")"},
		{p, Filter{TagQuery: "project:b"}, "=Tag(project:b)"},
	} {
		want := names(tt.p, tt.legacy)
		got := names(tt.p, Filter{Search: tt.expression})
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %v want %v", tt.expression, got, want)
		}
		canonical, e := combineLegacySearch(tt.legacy.Search, tt.legacy.TagQuery, tt.legacy.LabelQuery)
		if e != nil {
			t.Fatal(e)
		}
		if !tt.legacy.Unread && !tt.legacy.Deferred && !reflect.DeepEqual(names(tt.p, Filter{Search: canonical}), want) {
			t.Fatal("legacy canonical", canonical, want)
		}
	}
	for _, tt := range []struct {
		query string
		want  []string
	}{
		{"=AND(Status(inbox) Read())", []string{"Secret fox"}},
		{"Status(done) OR Tag(project:b)", []string{"Beta fox", "Secret fox"}},
		{"=NOT(OR(Tag(project:b) Status(done)))", []string{"Alpha fox"}},
		{"=Text(fox)", []string{"Alpha fox", "Beta fox", "Secret fox"}},
		{"=Tag(project:a) Label(review)", []string{"Alpha fox"}},
	} {
		if got := names(owner, Filter{Search: tt.query}); !reflect.DeepEqual(got, tt.want) {
			t.Fatal(tt.query, got, tt.want)
		}
	}
	for _, bad := range []string{"=AND()", "=NOT(Tag(a) Tag(b))", "=Tag()", "=Status(unread)", "=Label(defer:2030-01-01)", "=Link.Host(https://bad.test)", "=Unread(x)", "=Unknown(x)", "Tag(a) AND", "=AND(Tag(a)"} {
		if _, e = s.List(owner, Filter{Status: "all", Search: bad}); !errors.Is(e, ErrInvalid) {
			t.Fatal("accepted invalid", bad, e)
		}
	}
	combined, e := addCardSearchTerm("fox", "tag", "project:a", false)
	if e != nil || !reflect.DeepEqual(names(owner, Filter{Search: combined}), []string{"Alpha fox", "Beta fox"}) {
		t.Fatal(combined, e)
	}
	combined, e = addCardSearchTerm(combined, "label", "archived", true)
	if e != nil || !reflect.DeepEqual(names(owner, Filter{Search: combined}), []string{"Alpha fox"}) {
		t.Fatal(combined, e)
	}
}
