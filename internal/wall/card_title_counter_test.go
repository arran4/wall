package wall

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBrowserTitleOtherPostCountWholeCard(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "Owner", "pilot:title-count")
	b, _ := agent(t, s, "Other", "pilot:title-count")
	c, e := s.Put(owner, Put{Title: "Count fixture", Tags: []string{"pilot:title-count"}})
	if e != nil {
		t.Fatal(e)
	}
	first, e := s.Append(a, c.ID, "First remote", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	for _, item := range []struct {
		p       Principal
		private bool
	}{{owner, false}, {b, true}, {a, false}, {owner, false}} {
		if _, e = s.Append(item.p, c.ID, "Fixture comment", item.private, nil); e != nil {
			t.Fatal(e)
		}
	}
	for _, after := range []int64{0, first.ID, first.ID + 10_000} {
		v, e := s.Get(owner, c.ID, after, 1)
		if e != nil || v.OtherPostCount != 3 {
			t.Fatalf("after=%d count=%d err=%v", after, v.OtherPostCount, e)
		}
		raw, e := json.Marshal(v)
		if e != nil || strings.Contains(string(raw), "OtherPostCount") {
			t.Fatal("browser-only count exposed in API", e)
		}
	}
	// No count is added to scoped MCP responses; the private note is visible
	// only to its author and the owner.
	v, e := s.Get(a, c.ID, 0, 100)
	if e != nil || v.OtherPostCount != 0 || len(v.Posts) != 4 {
		t.Fatal(v, e)
	}
}
