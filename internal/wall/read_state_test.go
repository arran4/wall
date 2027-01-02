package wall

import (
	"database/sql"
	wallDB "github.com/arran4/wall/internal/db"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestReadStateProjectionAndDates(t *testing.T) {
	s, clock := newStore(t)
	a, _ := agent(t, s, "A", "project:read")
	b, _ := agent(t, s, "B", "project:read")
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	c, e := s.Put(owner, Put{Title: "Read states", Tags: []string{"project:read"}})
	must(e)
	stamp := func() int64 { return clock.UnixMilli() }
	get := func(p Principal) Card { t.Helper(); v, e := s.Get(p, c.ID, 0, 20); must(e); return v.Card }
	state := func(p Principal, want string, when int64) {
		t.Helper()
		v := get(p)
		if v.ReadState != want || when != 0 && (v.ReadStateSince == nil || *v.ReadStateSince != when) {
			t.Fatalf("%+v want %s %d", v, want, when)
		}
		page, e := s.List(p, Filter{Status: "all", Search: "=ReadState(" + want + ")"})
		must(e)
		if len(page.Cards) != 1 || page.Cards[0].ID != c.ID {
			t.Fatal(page)
		}
	}
	*clock = clock.Add(time.Second)
	post, e := s.Append(a, c.ID, "Initial", false, nil)
	must(e)
	first := post.Created
	state(owner, "new", first)
	state(b, "new", first)
	*clock = clock.Add(time.Second)
	must(s.MarkOpened(owner, c.ID, post.ID, nil))
	opened := stamp()
	state(owner, "read", opened)
	if v := get(owner); v.FirstRecordedOpen == nil || *v.FirstRecordedOpen != opened {
		t.Fatal(v)
	}
	state(b, "new", first)
	*clock = clock.Add(time.Second)
	must(s.MarkOpened(owner, c.ID, post.ID, nil))
	state(owner, "read", opened) // repeated observation does not change cursor date
	*clock = clock.Add(time.Second)
	post2, e := s.Append(a, c.ID, "Later", false, nil)
	must(e)
	state(owner, "unread", post2.Created)
	*clock = clock.Add(time.Second)
	must(s.MarkUnread(owner, c.ID))
	state(owner, "unread", stamp())
	*clock = clock.Add(time.Second)
	must(s.MarkReadThrough(owner, c.ID, post2.ID))
	state(owner, "read", stamp())
	state(b, "new", first)
	*clock = clock.Add(time.Second)
	status := "blocked"
	_, e = s.Update(owner, Update{ID: c.ID, Status: &status, StatusReason: "Fixture waiting reason"})
	must(e)
	if v := get(owner); v.StatusChanged == nil || *v.StatusChanged != stamp() {
		t.Fatal(v)
	}
}

func TestReadTimestampMigrationLeavesLegacyUnknown(t *testing.T) {
	files, e := wallDB.Migrations()
	if e != nil {
		t.Fatal(e)
	}
	entries, e := fs.ReadDir(files, ".")
	if e != nil {
		t.Fatal(e)
	}
	old := fstest.MapFS{}
	for _, f := range entries {
		if !strings.HasSuffix(f.Name(), ".sql") || f.Name() >= "00032_" {
			continue
		}
		b, e := fs.ReadFile(files, f.Name())
		if e != nil {
			t.Fatal(e)
		}
		old[f.Name()] = &fstest.MapFile{Data: b}
	}
	db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "wall.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	if e = migrateStoreWith(db, old); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO cards(id,title,status,namespace,external_id,created,updated,next_actor) VALUES('c','C','inbox','','',1,1,'owner'); INSERT INTO reads(card_id,actor,last_post) VALUES('c','owner',-1)"); e != nil {
		t.Fatal(e)
	}
	s, e := OpenStore(db)
	if e != nil {
		t.Fatal(e)
	}
	c, e := s.Get(owner, "c", 0, 20)
	if e != nil {
		t.Fatal(e)
	}
	if c.Card.ReadState != "unread" || c.Card.ReadStateSince != nil || c.Card.FirstRecordedOpen != nil || c.Card.StatusChanged != nil {
		t.Fatal(c.Card)
	}
	// Legacy mark-unread remains unread but not fabricated into a date range.
	for _, tc := range []struct {
		query string
		count int
	}{
		{`=Unread()`, 1},
		{`=Unread.before("2027-01-01T00:00:00Z")`, 0},
		{`=Unread.after("1970-01-01T00:00:00Z")`, 0},
		{`=NOT(Unread.before("2027-01-01T00:00:00Z"))`, 1},
	} {
		page, err := s.List(owner, Filter{Status: "all", Search: tc.query})
		if err != nil || len(page.Cards) != tc.count {
			t.Fatal(tc, page, err)
		}
	}
}
