package wall

import (
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestLinkQueryScopedResults(t *testing.T) {
	s, _ := newStore(t)
	alpha, _ := agent(t, s, "alpha", "project:a")
	for _, input := range []Put{
		{Title: "Direct", Link: "https://GitHub.COM.:8443/example/repo/issues/1?foo=bar#details", Tags: []string{"project:a"}},
		{Title: "Resource", Tags: []string{"project:a"}},
		{Title: "Lookalike", Link: "https://github.com.example.org/github.com", Tags: []string{"project:a"}},
		{Title: "No link", Tags: []string{"project:a"}},
		{Title: "Hidden", Link: "https://github.com/example/repo/issues/1", Tags: []string{"project:b"}},
		{Title: "HTTP", Link: "http://github.com/example/repo/issues/2", Tags: []string{"project:a"}},
		{Title: "IPv6", Link: "https://[2001:db8::1]:443/example/repo/issues/1", Tags: []string{"project:a"}},
	} {
		c, e := s.Put(owner, input)
		if e != nil {
			t.Fatal(e)
		}
		if input.Title == "Resource" {
			if _, e = s.CreateResource(owner, Resource{CardID: c.ID, Provider: "github", Repository: "example/repo", Kind: "pull", Identifier: "23"}); e != nil {
				t.Fatal(e)
			}
		}
	}

	for _, tc := range []struct {
		p       Principal
		q, link string
		want    []string
	}{
		{alpha, "Link.Host(github.com)", "", []string{"Direct", "HTTP", "Resource"}},
		{alpha, "Link.Host(GITHUB.COM.) AND Link.Scheme(https)", "", []string{"Direct", "Resource"}},
		{alpha, "NOT Link.Host(github.com)", "", []string{"IPv6", "Lookalike", "No link"}},
		{alpha, "(Link.Host(github.com) OR Link.Host(2001:0db8::1)) AND Link.Path(/example/repo/issues/1)", "", []string{"Direct", "IPv6"}},
		{alpha, "https://github.com/example/repo/pull/23", "", []string{"Resource"}},
		{alpha, "GitHub.COM.:8443/example/repo/issues/1?foo=bar#details", "", []string{"Direct"}},
		{alpha, "repo", "Link.Host(github.com) AND NOT Link.Path(/example/repo/issues/2)", []string{"Direct", "Resource"}},
		{alpha, "Link.Host(github.com.example.org)", "", []string{"Lookalike"}},
		{owner, "Link.Host(github.com)", "", []string{"Direct", "HTTP", "Hidden", "Resource"}},
		{alpha, "Link.Path(/Example/repo/issues/1)", "", []string{}},
		{alpha, "Link.Path(/nonexistent)", "", []string{}},
	} {
		page, e := s.List(tc.p, Filter{Status: "all", Search: tc.q, LinkQuery: tc.link})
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
	for _, invalid := range []string{
		"Link.Host(github.com", "Link.Host(github.com:443)", "Link.Host(https://github.com)",
		"Link.Host(github.com) OR 1=1", "Link.Host(*)", "Link.Unknown(github.com)",
		"Link.Host(github.com) AND", "Link.Path(abc)", "Link.Scheme(ftp)",
		strings.Repeat("NOT ", 17) + "Link.Host(github.com)", strings.Repeat(" ", 513),
	} {
		if _, e := s.List(alpha, Filter{Status: "all", LinkQuery: invalid}); !errors.Is(e, ErrInvalid) {
			t.Fatal("accepted invalid expression", invalid, e)
		}
	}
}

func TestSavedLinkQuery(t *testing.T) {
	s, _ := newStore(t)
	const query = "Link.Host(github.com) AND NOT Link.Path(/example/closed)"
	shortcut := QueueShortcut{Name: "GitHub", View: "all", Search: query}
	if e := s.saveQueueShortcuts(owner, []QueueShortcut{shortcut}); e != nil {
		t.Fatal(e)
	}
	saved, e := s.queueShortcuts(owner)
	if e != nil || !reflect.DeepEqual(saved, []QueueShortcut{shortcut}) {
		t.Fatal(saved, e)
	}
	shortcut.Search = "Link.Host("
	if e = s.saveQueueShortcuts(owner, []QueueShortcut{shortcut}); !errors.Is(e, ErrInvalid) {
		t.Fatal("invalid saved link query accepted", e)
	}
}
