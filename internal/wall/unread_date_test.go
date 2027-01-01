package wall

import (
	"fmt"
	"testing"
	"time"
)

func TestUnreadDateQueriesCurrentViewer(t *testing.T) {
	s, now := newStore(t)
	*now = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	a, _ := agent(t, s, "A", "project:unread")
	b, _ := agent(t, s, "B", "project:unread")
	c := relationPut(t, s, "Discussion", "inbox", "project:unread")
	own := relationPut(t, s, "Own comment", "inbox", "project:unread")
	empty := relationPut(t, s, "Empty", "inbox", "project:unread")
	hidden := relationPut(t, s, "Hidden", "inbox", "project:other")
	tick := func() { *now = now.Add(time.Second) }
	appendPost := func(p Principal, id, body string, private bool) Post {
		t.Helper()
		no := false
		post, err := s.appendEventMetadataFiles(p, id, body, private, nil, nil, "", nil, DefaultAttachmentLimits(), PostMetadata{
			Kind:            CommentInformation,
			Acknowledgement: AppendAcknowledgement{AcknowledgePriorPosts: &no},
		})
		if err != nil {
			t.Fatal(err)
		}
		return post
	}
	tick()
	private := appendPost(b, c.ID, "Private B note", true)
	appendPost(owner, hidden.ID, "Outside the scope", false)
	tick()
	first := appendPost(b, c.ID, "Incoming first", false)
	tick()
	ownPost := appendPost(a, own.ID, "My own post", false)
	tick()
	later := appendPost(b, c.ID, "Incoming later", false)
	tick()
	title := "Renamed later"
	relationUpdate(t, s, owner, Update{ID: c.ID, Title: &title})
	instant := func(ms int64) string { return time.UnixMilli(ms).UTC().Format(time.RFC3339Nano) }
	expr := func(kind string, ms int64) string { return fmt.Sprintf("Unread.%s(%q)", kind, instant(ms)) }
	check := func(p Principal, formula string, wantIDs ...string) {
		t.Helper()
		page, err := s.List(p, Filter{Status: "all", Search: "=" + formula})
		if err != nil || len(page.Cards) != len(wantIDs) {
			t.Fatalf("%s %q: got %+v (%v), want %v", p.ID, formula, page, err, wantIDs)
		}
		for _, id := range wantIDs {
			found := false
			for _, card := range page.Cards {
				if card.ID == id {
					found = true
				}
			}
			if !found {
				t.Fatal(formula, id, page.Cards)
			}
		}
	}
	since := func(p Principal, id string, want string, ms int64) {
		t.Helper()
		t1, err := s.Get(p, id, 0, 20)
		if err != nil || t1.Card.ReadState != want || t1.Card.ReadStateSince == nil || *t1.Card.ReadStateSince != ms {
			t.Fatal(t1.Card, err, want, ms)
		}
	}

	// A's first visible incoming post is t2, not B's private note t1, A's
	// own post t3, the later incoming t4, or the title update t5.
	since(a, c.ID, "new", first.Created)
	check(a, expr("before", first.Created))
	check(a, expr("after", first.Created))
	check(a, expr("before", first.Created+1), c.ID)
	check(a, expr("after", first.Created-1), c.ID)
	check(a, `Unread.before("2027-01-01T11:00:02.001+11:00")`, c.ID)
	check(a, "AND(ReadState(new),"+expr("before", later.Created)+")", c.ID)
	check(a, "NOT("+expr("before", later.Created)+")", own.ID, empty.ID)
	// B's own incoming-to-A posts are ignored; B sees A's public post.
	since(b, own.ID, "new", ownPost.Created)
	check(b, expr("before", ownPost.Created+1), own.ID)
	check(b, expr("after", ownPost.Created))
	// Owner sees private notes as incoming, unlike scoped peer agents.
	since(owner, c.ID, "new", private.Created)
	check(owner, "AND(Text(Renamed),"+expr("before", first.Created)+")", c.ID)
	// The existing Updated predicate continues to follow metadata updates.
	check(a, "AND(Updated.after("+fmt.Sprintf("%q", instant(later.Created))+"),"+expr("before", later.Created)+")", c.ID)

	// A acknowledges only the first post; the remaining unread date advances
	// to t4, not the acknowledgment instant t5.
	if err := s.MarkReadThrough(a, c.ID, first.ID); err != nil {
		t.Fatal(err)
	}
	since(a, c.ID, "unread", later.Created)
	check(a, expr("before", later.Created))
	check(a, "AND(ReadState(unread),"+expr("after", later.Created-1)+")", c.ID)
	if err := s.MarkReadThrough(a, c.ID, later.ID); err != nil {
		t.Fatal(err)
	}
	check(a, expr("before", now.UnixMilli()+1))
	check(a, expr("after", first.Created-1))

	// Explicit unread wins even with old unread posts or no incoming posts.
	tick()
	if err := s.MarkUnread(a, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkUnread(a, empty.ID); err != nil {
		t.Fatal(err)
	}
	manual := now.UnixMilli()
	since(a, c.ID, "unread", manual)
	since(a, empty.ID, "unread", manual)
	check(a, expr("before", manual))
	check(a, expr("after", manual-1), c.ID, empty.ID)
	check(a, expr("before", manual+1), c.ID, empty.ID)
	tick()
	appendPost(b, c.ID, "Another incoming", false)
	since(a, c.ID, "unread", manual)
	check(a, expr("before", manual+1), c.ID, empty.ID)
	check(a, expr("after", manual))
}
