package wall

import (
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestTagQueryExactScopedResults(t *testing.T) {
	s, _ := newStore(t)
	alpha, _ := agent(t, s, "alpha", "project:a")
	for _, v := range []Put{
		{Title: "A", Tags: []string{"project:a", "ready"}, Labels: []string{"review", "AND"}},
		{Title: "B", Tags: []string{"project:a", "archived"}, Labels: []string{"ready"}},
		{Title: "C", Tags: []string{"project:b"}, Labels: []string{"project:a", "review"}},
		{Title: "D", Tags: []string{"project:alpha"}, Labels: []string{"ready"}},
	} {
		if _, e := s.Put(owner, v); e != nil {
			t.Fatal(e)
		}
	}
	for _, tc := range []struct {
		p            Principal
		tags, labels string
		want         []string
	}{
		{owner, "project:a AND NOT archived", "", []string{"A"}},
		{owner, "(project:a OR project:b) AND NOT archived", "", []string{"A", "C"}},
		{owner, "project:a OR project:b AND archived", "", []string{"A", "B"}},
		{owner, "NOT (project:a OR project:b)", "", []string{"D"}},
		{owner, "", "review AND \"AND\"", []string{"A"}},
		{owner, "project:a", "ready", []string{"B"}},
		{alpha, "NOT project:b", "", []string{"A", "B"}},
		{alpha, "", "project:a OR review", []string{"A"}},
		{alpha, "project:b OR project:alpha", "", []string{}},
		{alpha, "", "", []string{"A", "B"}},
	} {
		page, e := s.List(tc.p, Filter{Status: "all", TagQuery: tc.tags, LabelQuery: tc.labels})
		if e != nil {
			t.Fatal(tc, e)
		}
		got := []string{}
		for _, c := range page.Cards {
			got = append(got, c.Title)
		}
		sort.Strings(got)
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatal(tc, got)
		}
	}
	for _, malformed := range []string{"a b", "a AND", "(a OR b", "NOT", "a OR )", "\"unterminated", "a;DROP", strings.Repeat("NOT ", 17) + "a", strings.Repeat("a", 513)} {
		if _, e := s.List(alpha, Filter{Status: "all", TagQuery: malformed}); !errors.Is(e, ErrInvalid) {
			t.Fatal("malformed query accepted", malformed, e)
		}
	}
}
