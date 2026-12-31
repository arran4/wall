package wall

import (
	"net/url"
	"testing"
	"time"
)

func TestNavigationReadDoesNotChangeUpdatedAndCapturedAnchorSurvivesMutation(t *testing.T) {
	s, clock := newStore(t)
	a, _ := agent(t, s, "Reader fixture", "agent:cursor")
	var cards []Card
	for _, title := range []string{"A", "B", "C", "D"} {
		*clock = clock.Add(time.Second)
		c, e := s.Put(owner, Put{Title: title, Tags: []string{"agent:cursor"}})
		if e != nil {
			t.Fatal(e)
		}
		post, e := s.Append(a, c.ID, "Unread fixture", false, nil)
		if e != nil {
			t.Fatal(e)
		}
		d, e := s.Get(owner, c.ID, 0, 10)
		if e != nil {
			t.Fatal(e)
		}
		if d.Card.ReadState != "new" {
			t.Fatal(d.Card)
		}
		cards = append(cards, d.Card)
		*clock = clock.Add(time.Second)
		if e = s.MarkOpened(owner, c.ID, post.ID, nil); e != nil {
			t.Fatal(e)
		}
		d, e = s.Get(owner, c.ID, 0, 10)
		if e != nil || d.Card.ReadState != "read" || d.Card.Updated != cards[len(cards)-1].Updated {
			t.Fatal("Read changed shared Updated", d.Card, e)
		}
	}
	for _, direction := range []string{"asc", "desc"} {
		search := "=Status(inbox) OrderBy(updated," + direction + ")"
		list, e := s.List(owner, Filter{Status: "all", Search: search})
		if e != nil {
			t.Fatal(e)
		}
		o := queueOrigin{Search: search, Name: "Fixture", Path: "/"}.forCard(list.Cards[1])
		// A genuine modification changes the current row's actual position.
		*clock = clock.Add(time.Second)
		title := "Updated " + direction
		if _, e = s.Update(owner, Update{ID: o.ID, Title: &title}); e != nil {
			t.Fatal(e)
		}
		next, e := s.adjacentQueueCard(owner, o, false)
		if e != nil || next.ID != list.Cards[2].ID {
			t.Fatal(direction, "next jumped with current row", next, e)
		}
		prev, e := s.adjacentQueueCard(owner, o, true)
		if e != nil || prev.ID != list.Cards[0].ID {
			t.Fatal(direction, "previous jumped with current row", prev, e)
		}
	}
}

func TestLiveQueueExtremesUseCurrentScopedOrder(t *testing.T) {
	s, clock := newStore(t)
	p, _ := agent(t, s, "Scoped", "agent:cursor")
	var cards []Card
	for _, title := range []string{"a", "B", "b", "C"} {
		*clock = clock.Add(time.Second)
		c, e := s.Put(owner, Put{Title: title, Tags: []string{"agent:cursor"}, Labels: []string{"fixture:cursor"}})
		if e != nil {
			t.Fatal(e)
		}
		cards = append(cards, c)
	}
	*clock = clock.Add(time.Second)
	if _, e := s.Put(owner, Put{Title: "Z", Labels: []string{"fixture:cursor"}}); e != nil {
		t.Fatal(e)
	}
	for _, field := range []string{"updated", "created", "title", "status", "deferred"} {
		for _, direction := range []string{"asc", "desc"} {
			q := "=AND(Label(fixture:cursor) Status(inbox)) OrderBy(" + field + "," + direction + ")"
			page, e := s.List(p, Filter{Status: "all", Search: q})
			if e != nil || len(page.Cards) != 4 {
				t.Fatal(page, e)
			}
			o := queueOrigin{Search: q, Name: "Test", Path: "/"}.forCard(page.Cards[1])
			for _, last := range []bool{false, true} {
				want := page.Cards[0]
				if last {
					want = page.Cards[len(page.Cards)-1]
				}
				c, e := s.extremeQueueCard(p, o, last)
				if e != nil || c.ID != want.ID {
					t.Fatal(field, direction, last, c, e)
				}
				// Current extreme must stay selected, never skip to the next one.
				c, e = s.extremeQueueCard(p, o.forCard(want), last)
				if e != nil || c.ID != want.ID {
					t.Fatal("extreme oscillates", c, e)
				}
			}
		}
	}
	// Scope and live membership are checked even when the cursor is stale.
	o := queueOrigin{Search: "=AND(Label(fixture:cursor) Status(inbox)) OrderBy(updated,desc)", Name: "Test", Path: "/"}.forCard(cards[0])
	*clock = clock.Add(time.Second)
	title := "Now newest"
	if _, e := s.Update(owner, Update{ID: cards[1].ID, Title: &title}); e != nil {
		t.Fatal(e)
	}
	c, e := s.extremeQueueCard(p, o, false)
	if e != nil || c.ID != cards[1].ID {
		t.Fatal("not live", c, e)
	}
	done := "done"
	for _, card := range cards {
		if _, e = s.Update(owner, Update{ID: card.ID, Status: &done}); e != nil {
			t.Fatal(e)
		}
	}
	c, e = s.extremeQueueCard(p, o, false)
	if e != nil || c.ID != "" {
		t.Fatal("leaked outside scope", c, e)
	}
}

func TestPostCommitLiveExtremeStaysOrReturnsSameSearch(t *testing.T) {
	s, _ := newStore(t)
	a, e := s.Put(owner, Put{Title: "A", Labels: []string{"fixture:extreme"}})
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.Put(owner, Put{Title: "B", Labels: []string{"fixture:extreme"}})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Bootstrap("synthetic-navigation-password"); e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	o := queueOrigin{Search: "=AND(Label(fixture:extreme) Status(inbox)) OrderBy(title,asc)", Name: "Fixture", Path: "/"}.forCard(a)
	dest, nav := app.postCommitDestination(a.ID, o.token(), navTop, a.URL+"#reply")
	u, e := url.Parse(dest)
	if e != nil || u.Path != a.URL || u.Fragment != "reply" || nav != navStay {
		t.Fatal(dest, nav, e)
	}
	dest, nav = app.postCommitDestination(a.ID, o.token(), navBottom, a.URL)
	u, e = url.Parse(dest)
	if e != nil || u.Path != b.URL || nav != navBottom {
		t.Fatal(dest, nav, e)
	}
	done := "done"
	if _, e = s.Update(owner, Update{ID: a.ID, Status: &done}); e != nil {
		t.Fatal(e)
	}
	dest, nav = app.postCommitDestination(a.ID, o.token(), navTop, a.URL)
	u, e = url.Parse(dest)
	if e != nil || u.Path != b.URL || nav != navTop {
		t.Fatal(dest, nav, e)
	}
	if _, e = s.Update(owner, Update{ID: b.ID, Status: &done}); e != nil {
		t.Fatal(e)
	}
	dest, nav = app.postCommitDestination(a.ID, o.token(), navTop, a.URL)
	if dest != o.BackURL() || nav != navBack {
		t.Fatal(dest, nav)
	}
}
