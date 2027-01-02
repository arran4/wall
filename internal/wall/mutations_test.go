package wall

import (
	"bytes"
	"database/sql"
	"errors"
	"image"
	"image/png"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestConditionalUpdateAndEventReplay(t *testing.T) {
	s, _ := newStore(t)
	alpha, _ := agent(t, s, "alpha", "project:alpha")
	beta, _ := agent(t, s, "beta", "project:beta")
	c, err := s.Put(alpha, Put{Title: "Initial", Namespace: "project:alpha", ExternalID: "example-task", Tags: []string{"project:alpha"}})
	if err != nil || c.Revision != 1 {
		t.Fatal(c, err)
	}
	title := "Updated title"
	v := Update{ID: c.ID, Title: &title, ExpectedRevision: &c.Revision, EventID: "source:title:1"}
	first, err := s.Update(alpha, v)
	if err != nil || first.Revision != 2 || first.Title != title {
		t.Fatal(first, err)
	}
	state := "blocked"
	second, err := s.Update(owner, Update{ID: c.ID, Status: &state, StatusReason: "Fixture waiting reason", ExpectedRevision: &first.Revision})
	if err != nil || second.Revision != 3 || second.Title != title || second.Status != state {
		t.Fatal(second, err)
	}
	replay, err := s.Update(alpha, v)
	if err != nil || !reflect.DeepEqual(first, replay) {
		t.Fatal("lost-response replay", replay, err)
	}
	other := "Other title"
	changed := v
	changed.Title = &other
	if _, err = s.Update(alpha, changed); !errors.Is(err, ErrConflict) {
		t.Fatal("event collision accepted", err)
	}
	if _, err = s.Update(alpha, Update{ID: c.ID, Title: &other, ExpectedRevision: &c.Revision}); !errors.Is(err, ErrConflict) {
		t.Fatal("stale writer accepted", err)
	}
	if _, err = s.Update(beta, v); !errors.Is(err, ErrNotFound) {
		t.Fatal("unscoped replay", err)
	}
	_, err = s.Update(alpha, Update{ID: c.ID, Status: &state, EventID: "missing-revision"})
	if !errors.Is(err, ErrInvalid) {
		t.Fatal("unguarded event accepted", err)
	}
	noOp := Update{ID: c.ID, Title: &title, Status: &state, ExpectedRevision: &second.Revision, EventID: "source:no-op:1"}
	unchanged, err := s.Update(alpha, noOp)
	if err != nil || !reflect.DeepEqual(second, unchanged) {
		t.Fatal("no-op produced a revision", unchanged, err)
	}
	x, err := s.Get(owner, c.ID, 0, 20)
	if err != nil || !reflect.DeepEqual(x.Card, second) {
		t.Fatal("state overwritten on replay", x.Card, err)
	}
	if err = s.Revoke(alpha.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Update(alpha, v); !errors.Is(err, ErrNotFound) {
		t.Fatal("revoked replay", err)
	}
}

func TestConcurrentConditionalWriters(t *testing.T) {
	s, _ := newStore(t)
	c, err := s.Put(owner, Put{Title: "Concurrent"})
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, title := range []string{"First", "Second"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Update(owner, Update{ID: c.ID, Title: &title, ExpectedRevision: &c.Revision})
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	successes, conflicts := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrConflict):
			conflicts++
		default:
			t.Fatal(err)
		}
	}
	x, err := s.Get(owner, c.ID, 0, 20)
	if err != nil || successes != 1 || conflicts != 1 || x.Card.Revision != 2 {
		t.Fatal(successes, conflicts, x.Card, err)
	}
}

func TestAppendEventIsolationAndAtomicReceipt(t *testing.T) {
	s, now := newStore(t)
	alpha, _ := agent(t, s, "alpha", "project:shared")
	peer, _ := agent(t, s, "peer", "project:shared")
	c, err := s.Put(owner, Put{Title: "Thread", Tags: []string{"project:shared"}})
	if err != nil {
		t.Fatal(err)
	}
	var img bytes.Buffer
	if err = png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	images := []ImageInput{{"fixture.png", img.Bytes()}}
	*now = now.Add(time.Second)
	private, err := s.AppendEvent(alpha, c.ID, "Private", true, images, "external:post:1")
	if err != nil {
		t.Fatal(err)
	}
	replay, err := s.AppendEvent(alpha, c.ID, "Private", true, images, "external:post:1")
	if err != nil || !reflect.DeepEqual(private, replay) {
		t.Fatal(replay, err)
	}
	if _, err = s.AppendEvent(alpha, c.ID, "Changed", true, images, "external:post:1"); !errors.Is(err, ErrConflict) {
		t.Fatal("different payload accepted", err)
	}
	x, err := s.Get(peer, c.ID, 0, 20)
	if err != nil || len(x.Posts) != 0 || x.Card.Updated != c.Updated || x.Card.Revision != c.Revision || x.Card.Unread {
		t.Fatal("private note leaked through shared state", x, err)
	}
	page, err := s.List(peer, Filter{Status: "all", Since: now.UnixMilli()})
	if err != nil || len(page.Cards) != 0 {
		t.Fatal("private note leaked through updated filter", page, err)
	}
	if _, _, err = s.Image(peer, private.Images[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("private image leaked", err)
	}
	p, err := s.AppendEvent(peer, c.ID, "Shared", false, nil, "external:post:1")
	if err != nil || p.ID == private.ID {
		t.Fatal("actor key not isolated", p, err)
	}
	if _, err = s.db.Exec("CREATE TRIGGER fail_receipt BEFORE INSERT ON mutation_receipts BEGIN SELECT RAISE(ABORT,'fixture'); END"); err != nil {
		t.Fatal(err)
	}
	_, err = s.AppendEvent(alpha, c.ID, "Rolled back", false, images, "receipt:fail")
	if err == nil {
		t.Fatal("receipt failure accepted")
	}
	newTitle := "Rolled back title"
	_, err = s.Update(alpha, Update{ID: c.ID, Title: &newTitle, ExpectedRevision: &c.Revision, EventID: "receipt:fail"})
	if err == nil {
		t.Fatal("update receipt failure accepted")
	}
	x, err = s.Get(owner, c.ID, 0, 20)
	if err != nil || len(x.Posts) != 2 || x.Card.Title != c.Title || x.Card.Revision != c.Revision {
		t.Fatal("mutation survived aborted receipt", x, err)
	}
	var imageCount int
	if err = s.db.QueryRow("SELECT count(*) FROM attachments WHERE legacy_image=1").Scan(&imageCount); err != nil || imageCount != 1 {
		t.Fatal("image survived aborted receipt", imageCount, err)
	}
	if _, err = s.db.Exec("DROP TRIGGER fail_receipt"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AppendEvent(alpha, c.ID, "Rolled back", false, images, "receipt:fail"); err != nil {
		t.Fatal("safe retry failed", err)
	}
	if err = s.Revoke(alpha.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AppendEvent(alpha, c.ID, "Private", true, images, "external:post:1"); !errors.Is(err, ErrNotFound) {
		t.Fatal("revoked private replay", err)
	}
}

func TestV2MigrationAndPersistentReplay(t *testing.T) {
	file := filepath.Join(t.TempDir(), "upgrade.sqlite")
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{
		schema, schemaV2,
		"INSERT INTO cards VALUES('old','Old','inbox','','','',1,1,0)",
		"INSERT INTO cards VALUES('child','Child','inbox','','','',1,1,0)",
		"INSERT INTO posts VALUES(7,'old','owner','Owner','old body',0,1)",
		"INSERT INTO post_done VALUES(7)",
		"INSERT INTO card_forks VALUES('child','old',7,'owner','fork-request')",
	} {
		if _, err = db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	s, err := OpenStore(db)
	if err != nil {
		t.Fatal(err)
	}
	x, err := s.Get(owner, "old", 0, 20)
	if err != nil || x.Card.Revision != 1 || len(x.Posts) != 1 || !x.Posts[0].Done || len(x.Children) != 1 {
		t.Fatal("v2 migration", x, err)
	}
	title := "New"
	v := Update{ID: "old", Title: &title, ExpectedRevision: &x.Card.Revision, EventID: "persist:update"}
	first, err := s.Update(owner, v)
	if err != nil {
		t.Fatal(err)
	}
	post, err := s.AppendEvent(owner, "old", "persist", false, nil, "persist:post")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	s, err = OpenStore(db)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	replay, err := s.Update(owner, v)
	if err != nil || !reflect.DeepEqual(first, replay) {
		t.Fatal("update retry after restart", replay, err)
	}
	reposted, err := s.AppendEvent(owner, "old", "persist", false, nil, "persist:post")
	if err != nil || !reflect.DeepEqual(post, reposted) {
		t.Fatal("post retry after restart", reposted, err)
	}
	x, err = s.Get(owner, "old", 0, 20)
	if err != nil || len(x.Posts) != 2 || x.Card.Revision != 2 || len(x.Children) != 1 {
		t.Fatal("restart preservation", x, err)
	}
}
