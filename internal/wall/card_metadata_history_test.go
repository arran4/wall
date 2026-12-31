package wall

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	wallDB "github.com/arran4/wall/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func metadataHas(v MetadataEvent, kind, operation, value string) bool {
	return slices.Contains(v.Deltas, MetadataDelta{Kind: kind, Operation: operation, Value: value})
}
func metadataCount(t *testing.T, s *Store, id string) int {
	t.Helper()
	var n int
	if e := s.db.QueryRow("SELECT count(*) FROM card_metadata_events WHERE card_id=?", id).Scan(&n); e != nil {
		t.Fatal(e)
	}
	return n
}

func TestCardMetadataHistoryAtomicAndScoped(t *testing.T) {
	s, now := newStore(t)
	writer, _ := agent(t, s, "Writer", "project:a")
	peer, _ := agent(t, s, "Peer", "project:a")
	unscoped, _ := agent(t, s, "Other", "project:b")
	card, e := s.CaptureWithMetadata(Put{Title: "History", Tags: []string{"project:a", "private:old"}, Labels: []string{"initial"}}, "Opening comment", nil, PostMetadata{Kind: CommentInformation, Labels: []string{"descriptive"}})
	if e != nil {
		t.Fatal(e)
	}
	get := func(p Principal) Thread {
		t.Helper()
		v, e := s.Get(p, card.ID, 0, 100)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	first := get(owner)
	if len(first.Posts) != 1 || len(first.Posts[0].MetadataEvents) != 1 || len(first.MetadataHistory.Events) != 0 {
		t.Fatal(first)
	}
	ev := first.Posts[0].MetadataEvents[0]
	if ev.PostID != first.Posts[0].ID || ev.Revision != 1 || ev.Created != now.UnixMilli() ||
		!metadataHas(ev, "access_tag", "add", "private:old") || !metadataHas(ev, "label", "add", "initial") ||
		!reflect.DeepEqual(first.Posts[0].Labels, []string{"descriptive"}) {
		t.Fatal(first)
	}
	for _, d := range get(writer).Posts[0].MetadataEvents[0].Deltas {
		if d.Kind != "label" {
			t.Fatal("historical access tag leaked", d)
		}
	}
	if _, e = s.Get(unscoped, card.ID, 0, 100); !errors.Is(e, ErrNotFound) {
		t.Fatal("unscoped read", e)
	}
	*now = now.Add(time.Minute)
	// Independent owner edit must not be attributed to the opening comment.
	tags := []string{"project:a"}
	labels := []string{"updated"}
	originalRevision := card.Revision
	u := Update{ID: card.ID, Tags: &tags, Labels: &labels, ExpectedRevision: &originalRevision, EventID: "owner-update"}
	card, e = s.Update(owner, u)
	if e != nil {
		t.Fatal(e)
	}
	ownerView := get(owner)
	if len(ownerView.MetadataHistory.Events) != 1 || !reflect.DeepEqual(ownerView.Posts[0].MetadataEvents, first.Posts[0].MetadataEvents) {
		t.Fatal(ownerView)
	}
	ev = ownerView.MetadataHistory.Events[0]
	if ev.PostID != 0 || ev.Created != now.UnixMilli() || !metadataHas(ev, "access_tag", "remove", "private:old") || !metadataHas(ev, "label", "remove", "initial") || !metadataHas(ev, "label", "add", "updated") {
		t.Fatal(ev)
	}
	peerView := get(peer)
	if len(peerView.MetadataHistory.Events) != 1 || len(peerView.MetadataHistory.Events[0].Deltas) != 2 {
		t.Fatal(peerView)
	}
	if _, e = s.Update(owner, u); e != nil || metadataCount(t, s, card.ID) != 2 {
		t.Fatal("retry duplicate", e)
	}
	unchanged := Update{ID: card.ID, Labels: &labels, ExpectedRevision: &card.Revision, EventID: "no-change"}
	if _, e = s.Update(owner, unchanged); e != nil || metadataCount(t, s, card.ID) != 2 {
		t.Fatal("no-op recorded", e)
	}
	*now = now.Add(time.Minute)
	labels = []string{"review"}
	batch := CardBatch{Items: []CardBatchItem{{CardID: card.ID, EventID: "atomic", Update: &BatchUpdate{ExpectedRevision: card.Revision, Labels: &labels}, Posts: []BatchPost{{Body: "Changing labels", Kind: CommentInformation, Labels: []string{"report"}}}}}}
	r, e := s.ApplyCardBatch(writer, batch)
	if e != nil || r.Items[0].Status != "applied" {
		t.Fatal(r, e)
	}
	ownerView = get(owner)
	second := ownerView.Posts[1]
	if len(second.MetadataEvents) != 1 || second.MetadataEvents[0].PostID != second.ID || second.MetadataEvents[0].Actor != writer.ID ||
		second.MetadataEvents[0].Created != now.UnixMilli() || !metadataHas(second.MetadataEvents[0], "label", "add", "review") ||
		!reflect.DeepEqual(second.Labels, []string{"report"}) || len(ownerView.MetadataHistory.Events) != 1 {
		t.Fatal(ownerView)
	}
	if r, e = s.ApplyCardBatch(writer, batch); e != nil || r.Items[0].Status != "replayed" || metadataCount(t, s, card.ID) != 3 {
		t.Fatal(r, e)
	}
	card = ownerView.Card
	// Private single-post update never projects through another agent's read.
	labels = []string{"private-change"}
	privateBatch := CardBatch{Items: []CardBatchItem{{CardID: card.ID, EventID: "private", Update: &BatchUpdate{ExpectedRevision: card.Revision, Labels: &labels}, Posts: []BatchPost{{Body: "Private note", AgentNote: true, Kind: CommentInformation}}}}}
	if r, e = s.ApplyCardBatch(writer, privateBatch); e != nil || r.Items[0].Status != "applied" {
		t.Fatal(r, e)
	}
	ownerView = get(owner)
	if len(ownerView.Posts) != 3 || len(ownerView.Posts[2].MetadataEvents) != 1 || len(get(writer).Posts[2].MetadataEvents) != 1 {
		t.Fatal(ownerView)
	}
	peerView = get(peer)
	if len(peerView.Posts) != 2 || len(peerView.MetadataHistory.Events) != 1 {
		t.Fatal("private association leaked", peerView)
	}
	card = ownerView.Card
	// A mixed batch with two posts provides no unique comment attribution.
	labels = []string{"multi-post"}
	multi := CardBatch{Items: []CardBatchItem{{CardID: card.ID, EventID: "multi", Update: &BatchUpdate{ExpectedRevision: card.Revision, Labels: &labels}, Posts: []BatchPost{{Body: "One", Kind: CommentInformation}, {Body: "Two", Kind: CommentInformation}}}}}
	if r, e = s.ApplyCardBatch(writer, multi); e != nil || r.Items[0].Status != "applied" {
		t.Fatal(r, e)
	}
	ownerView = get(owner)
	if len(ownerView.Posts[3].MetadataEvents) != 0 || len(ownerView.Posts[4].MetadataEvents) != 0 || len(ownerView.MetadataHistory.Events) != 2 || !metadataHas(ownerView.MetadataHistory.Events[0], "label", "add", "multi-post") {
		t.Fatal(ownerView)
	}
	card = ownerView.Card
	// A failed post in an otherwise valid batch must roll back the metadata.
	if _, e = s.db.Exec(`CREATE TRIGGER metadata_force_post_failure BEFORE INSERT ON posts WHEN NEW.body='forced failure' BEGIN SELECT RAISE(ABORT,'test'); END`); e != nil {
		t.Fatal(e)
	}
	n := metadataCount(t, s, card.ID)
	labels = []string{"failure"}
	fail := CardBatch{Items: []CardBatchItem{{CardID: card.ID, EventID: "failure", Update: &BatchUpdate{ExpectedRevision: card.Revision, Labels: &labels}, Posts: []BatchPost{{Body: "forced failure", Kind: CommentInformation}}}}}
	if r, e = s.ApplyCardBatch(writer, fail); e != nil || r.Items[0].Status != "error" || metadataCount(t, s, card.ID) != n || get(owner).Card.Revision != card.Revision {
		t.Fatal(r, e)
	}
}

func TestCardMetadataHistoryRelationAssignmentAndRename(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "Assignee", "project:a")
	source := relationPut(t, s, "Source", "inbox", "project:a")
	target := relationPut(t, s, "Target", "blocked", "project:b", "pending")
	relationAdd(t, s, Relation{SourceID: source.ID, TargetID: target.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "inbox", Add: []string{"released"}, Remove: []string{"pending"}}})
	state := "done"
	relationUpdate(t, s, owner, Update{ID: source.ID, Status: &state})
	thread, e := s.Get(owner, target.ID, 0, 100)
	if e != nil || len(thread.MetadataHistory.Events) != 2 {
		t.Fatal(thread, e)
	}
	ev := thread.MetadataHistory.Events[0]
	if ev.Source != "rule" || ev.PostID != 0 || !metadataHas(ev, "label", "add", "released") || !metadataHas(ev, "label", "remove", "pending") {
		t.Fatal(ev)
	}
	target, e = s.SetAssignment(owner, target.ID, thread.Card.Revision, &CardAssignment{AgentID: p.ID, Tag: "project:a"}, false)
	if e != nil {
		t.Fatal(e)
	}
	thread, e = s.Get(owner, target.ID, 0, 100)
	if e != nil || len(thread.MetadataHistory.Events) != 3 || !metadataHas(thread.MetadataHistory.Events[0], "access_tag", "add", "project:a") {
		t.Fatal(thread, e)
	}
	preview, e := s.PreviewAccessTagRename(owner, "project:b", "project:c")
	if e != nil || len(preview.Blockers) > 0 {
		t.Fatal(preview, e)
	}
	if e = s.RenameAccessTag(owner, "project:b", "project:c", preview.Snapshot); e != nil {
		t.Fatal(e)
	}
	thread, e = s.Get(owner, target.ID, 0, 100)
	if e != nil || len(thread.MetadataHistory.Events) != 4 || !metadataHas(thread.MetadataHistory.Events[0], "access_tag", "remove", "project:b") || !metadataHas(thread.MetadataHistory.Events[0], "access_tag", "add", "project:c") {
		t.Fatal(thread, e)
	}
	if e = s.RenameAccessTag(owner, "project:b", "project:c", preview.Snapshot); e != nil || metadataCount(t, s, target.ID) != 4 {
		t.Fatal("rename replay", e)
	}
	projectView, e := s.Get(p, target.ID, 0, 100)
	if e != nil || len(projectView.MetadataHistory.Events) != 2 {
		t.Fatal("tag-only events should not leak", projectView, e)
	}
}

func TestCardMetadataHistoryBrowserAndMCP(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("metadata-test-password"); e != nil {
		t.Fatal(e)
	}
	token, sess, e := s.Login("metadata-test-password")
	if e != nil {
		t.Fatal(e)
	}
	p, agentToken := agent(t, s, "Writer", "project:a")
	c, e := s.Capture(Put{Title: "History", Tags: []string{"project:a"}, Labels: []string{"initial"}}, "Opening", nil)
	if e != nil {
		t.Fatal(e)
	}
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	defer server.Close()
	browser := func(method, path string, values url.Values) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
		req.Header.Set("Origin", base)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, req)
		return w
	}
	path := "/cards/" + c.ID
	w := browser("POST", path+"/update", url.Values{"csrf": {sess.CSRF}, "expected_revision": {strconv.FormatInt(c.Revision, 10)}, "labels": {"changed"}})
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	live, e := s.Get(owner, c.ID, 0, 100)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client, e := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{agentToken}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	labels := []string{"mcp-review"}
	res, e := client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_apply_card_batch", Arguments: CardBatch{Items: []CardBatchItem{{CardID: c.ID, EventID: "mcp-history", Update: &BatchUpdate{ExpectedRevision: live.Card.Revision, Labels: &labels}, Posts: []BatchPost{{Body: "MCP update", Kind: CommentInformation}}}}}})
	if e != nil || res.IsError {
		t.Fatal(res, e)
	}
	res, e = client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_get_card", Arguments: map[string]any{"id": c.ID}})
	if e != nil || res.IsError {
		t.Fatal(res, e)
	}
	b, e := json.Marshal(res.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	var thread Thread
	if e = json.Unmarshal(b, &thread); e != nil || len(thread.Posts) != 2 || len(thread.Posts[1].MetadataEvents) != 1 || thread.Posts[1].MetadataEvents[0].Actor != p.ID || !metadataHas(thread.Posts[1].MetadataEvents[0], "label", "add", "mcp-review") {
		t.Fatal(string(b), e)
	}
	w = browser("GET", path, nil)
	html := w.Body.String()
	for _, want := range []string{"comment-metadata-history", "Card metadata changes without a linked comment", "id=\"metadata-1\"", "id=\"metadata-2\"", "id=\"metadata-3\"", "Workflow label removed", "mcp-review", "Access tag added"} {
		if w.Code != 200 || !strings.Contains(html, want) {
			t.Fatalf("missing %q: status=%d, body=%s", want, w.Code, html)
		}
	}
	for _, id := range []string{"metadata-1", "metadata-2", "metadata-3"} {
		if strings.Count(html, fmt.Sprintf("id=%q", id)) != 1 {
			t.Fatal("metadata event rendered more than once", id)
		}
	}
}

func TestCardMetadataHistoryMigrationAndPagination(t *testing.T) {
	migrations, e := wallDB.Migrations()
	if e != nil {
		t.Fatal(e)
	}
	entries, e := fs.ReadDir(migrations, ".")
	if e != nil {
		t.Fatal(e)
	}
	old := fstest.MapFS{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() >= "00041" {
			continue
		}
		data, e := fs.ReadFile(migrations, entry.Name())
		if e != nil {
			t.Fatal(e)
		}
		old[entry.Name()] = &fstest.MapFile{Data: data}
	}
	dbPath := filepath.Join(t.TempDir(), "history.sqlite")
	db, e := sql.Open("sqlite", dbPath)
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	if e = migrateStoreWith(db, old); e != nil {
		t.Fatal(e)
	}
	for _, statement := range []string{
		"INSERT INTO cards(id,title,status,namespace,external_id,created,updated) VALUES('legacy','Original','inbox','','',1,1)",
		"INSERT INTO card_labels VALUES('legacy','old')",
		"INSERT INTO card_changes(card_id,kind) VALUES('legacy','card_updated')",
	} {
		if _, e = db.Exec(statement); e != nil {
			t.Fatal(e)
		}
	}
	s, e := OpenStore(db)
	if e != nil {
		t.Fatal(e)
	}
	legacy, e := s.Get(owner, "legacy", 0, 100)
	if e != nil || len(legacy.MetadataHistory.Events) != 0 || !reflect.DeepEqual(legacy.Card.Labels, []string{"old"}) {
		t.Fatal(legacy, e)
	}
	p, _ := agent(t, s, "Reader", "project:a")
	tags := []string{"project:a"}
	legacy.Card, e = s.Update(owner, Update{ID: "legacy", Tags: &tags})
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < metadataHistoryLimit+3; i++ {
		val := []string{fmt.Sprintf("label-%02d", i)}
		legacy.Card, e = s.Update(owner, Update{ID: "legacy", Labels: &val})
		if e != nil {
			t.Fatal(e)
		}
	}
	page1, e := s.Get(p, "legacy", 0, 100)
	if e != nil || len(page1.MetadataHistory.Events) != metadataHistoryLimit || page1.MetadataHistory.NextBefore == 0 {
		t.Fatal(page1, e)
	}
	page2, e := s.Get(p, "legacy", 0, 100, page1.MetadataHistory.NextBefore)
	if e != nil || len(page2.MetadataHistory.Events) != 3 || page2.MetadataHistory.NextBefore != 0 || page1.MetadataHistory.Events[len(page1.MetadataHistory.Events)-1].Revision <= page2.MetadataHistory.Events[0].Revision {
		t.Fatal(page2, e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	db, e = sql.Open("sqlite", dbPath)
	if e != nil {
		t.Fatal(e)
	}
	s, e = OpenStore(db)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	reopened, e := s.Get(p, "legacy", 0, 100)
	if e != nil || !reflect.DeepEqual(reopened.MetadataHistory, page1.MetadataHistory) {
		t.Fatal(reopened, e)
	}
}
