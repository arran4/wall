package wall

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	wallDB "github.com/arran4/wall/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestWaitingKindMigrationPreservesLegacy(t *testing.T) {
	all, e := wallDB.Migrations()
	if e != nil {
		t.Fatal(e)
	}
	entries, e := fs.ReadDir(all, ".")
	if e != nil {
		t.Fatal(e)
	}
	old := fstest.MapFS{}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".sql") && entry.Name() < "00056_" {
			b, e := fs.ReadFile(all, entry.Name())
			if e != nil {
				t.Fatal(e)
			}
			old[entry.Name()] = &fstest.MapFile{Data: b}
		}
	}
	db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "legacy.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if e = migrateStoreWith(db, old); e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`INSERT INTO cards(id,title,status,namespace,external_id,created,updated,revision,next_actor) VALUES('legacy','Legacy blocked','blocked','','',1,3,3,'owner'),('blank','Blank blocked','blocked','','',1,2,2,'owner'),('timer','Scheduled','scheduled','','',1,3,3,'owner');
 INSERT INTO card_status_history(card_id,from_status,to_status,revision,actor,source,reason,created) VALUES('legacy','inbox','blocked',3,'owner','manual','Agent unavailable per old prose',3),('blank','inbox','blocked',2,'owner','manual','',2),('timer','blocked','scheduled',3,'owner','schedule','Old scheduled reason',3);
 INSERT INTO timed_actions(id,card_id,actor,due_ms,action_json,state,outcome,created,finished) VALUES('pending','timer','owner',10000,'{"status":"inbox"}','pending','',3,0);`)
	if e != nil {
		t.Fatal(e)
	}
	oldStatus := "blocked"
	oldRev := int64(2)
	legacy := Update{ID: "legacy", Status: &oldStatus, StatusReason: "Agent unavailable per old prose", ExpectedRevision: &oldRev, EventID: "legacy-event"}
	digest, e := mutationDigest(legacy.EventID, legacy)
	if e != nil {
		t.Fatal(e)
	}
	// Explicitly prove the old request JSON did not gain a nil classification.
	b, e := json.Marshal(legacy)
	if e != nil || strings.Contains(string(b), "waiting_kind") {
		t.Fatal("legacy digest changed", e)
	}
	saved := []byte(`{"id":"legacy","title":"Legacy blocked","status":"blocked","status_reason":"Agent unavailable per old prose","revision":3}`)
	if _, e = db.Exec("INSERT INTO mutation_receipts(actor,card_id,operation,event_id,digest,response) VALUES('owner','legacy','update',?,?,?)", legacy.EventID, digest, saved); e != nil {
		t.Fatal(e)
	}
	if e = migrateStoreWith(db, all); e != nil {
		t.Fatal(e)
	}
	if e = migrateStoreWith(db, all); e != nil {
		t.Fatal(e)
	}
	var n int
	var reason string
	var kind sql.NullString
	var raw []byte
	if e = db.QueryRow("SELECT count(*) FROM card_status_history").Scan(&n); e != nil || n != 3 {
		t.Fatal(n, e)
	}
	if e = db.QueryRow("SELECT reason,waiting_kind FROM card_status_history WHERE card_id='legacy'").Scan(&reason, &kind); e != nil || reason != "Agent unavailable per old prose" || kind.Valid {
		t.Fatal(reason, kind, e)
	}
	if e = db.QueryRow("SELECT response FROM mutation_receipts WHERE event_id='legacy-event'").Scan(&raw); e != nil || string(raw) != string(saved) {
		t.Fatal("legacy receipt changed", e)
	}
	s, e := OpenStore(db, func() time.Time { return time.UnixMilli(5000) })
	if e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{"legacy", "blank"} {
		c := relationGet(t, s, id)
		if c.WaitingKind != WaitingUnknown || c.Status != "blocked" {
			t.Fatal(c)
		}
	}
	if c := relationGet(t, s, "timer"); c.WaitingKind != "" || c.Schedule == nil || c.Schedule.DueMS != 10000 {
		t.Fatal(c)
	}
	if result, e := s.Update(owner, legacy); e != nil || result.Revision != 3 || result.StatusReason != reason {
		t.Fatal("old receipt replay failed", result, e)
	}
}

func TestWaitingKindActualMCPAndACL(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	p, token := agent(t, s, "writer", "project:alpha")
	peer, _ := agent(t, s, "peer", "project:alpha")
	outside, _ := agent(t, s, "outside", "project:outside")
	reader, _, e := s.AddAgent("read-only", []string{"project:alpha"}, false)
	if e != nil {
		t.Fatal(e)
	}
	c, e := s.Put(p, Put{Title: "Wait", Namespace: "project:alpha", ExternalID: "waiting-fixture", Tags: []string{"project:alpha"}, NextActor: NextAssignedAgent})
	if e != nil {
		t.Fatal(e)
	}
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	a, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = a.Handler()
	server.Start()
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client, e := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	call := func(name string, args any, out any) {
		t.Helper()
		r, e := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || r.IsError {
			if r != nil {
				b, _ := json.Marshal(r)
				t.Fatal(name, e, string(b))
			}
			t.Fatal(name, e)
		}
		b, e := json.Marshal(r.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(b, out); e != nil {
			t.Fatal(e)
		}
	}
	blocked, kind := "blocked", WaitingAgentUnavailable
	in := Update{ID: c.ID, ExpectedRevision: &c.Revision, EventID: "blocked-event", Status: &blocked, StatusReason: "Provider not available; check manually later", WaitingKind: &kind}
	var result Card
	call("wall_update_card", in, &result)
	if result.WaitingKind != kind || result.Status != "blocked" || result.NextActor != NextAssignedAgent || result.Revision != c.Revision+1 {
		t.Fatal(result)
	}
	var replay Card
	call("wall_update_card", in, &replay)
	if replay.Revision != result.Revision || replay.WaitingKind != kind {
		t.Fatal(replay)
	}
	var detail struct {
		Card Card `json:"card"`
	}
	call("wall_get_card", map[string]string{"id": c.ID}, &detail)
	if detail.Card.WaitingKind != kind {
		t.Fatal(detail)
	}
	var list Page
	call("wall_list_cards", Filter{Status: "blocked"}, &list)
	if len(list.Cards) != 1 || list.Cards[0].WaitingKind != kind {
		t.Fatal(list)
	}
	var created Card
	call("wall_upsert_card", map[string]any{"title": "Create classified", "namespace": "project:alpha", "external_id": "new-classified", "tags": []string{"project:alpha"}, "status": "blocked", "status_reason": "Waiting for permission", "waiting_kind": "access_or_capability", "next_actor": "owner", "initial_post": "Synthetic context", "initial_kind": "information"}, &created)
	if created.WaitingKind != WaitingAccessCapability || created.Status != "blocked" {
		t.Fatal(created)
	}
	batchKind := WaitingManualOther
	batch := CardBatch{Items: []CardBatchItem{{EventID: "create-batch", Namespace: "project:alpha", ExternalID: "batch-classified", Create: &BatchCreate{Title: "Batch classified", InitialPost: "Synthetic context", InitialKind: CommentInformation, Status: "blocked", StatusReason: "Manual wait", WaitingKind: &batchKind, NextActor: NextOwner, Tags: []string{"project:alpha"}}}}}
	var batchResult CardBatchReceipt
	call("wall_apply_card_batch", batch, &batchResult)
	if len(batchResult.Items) != 1 || batchResult.Items[0].CardID == "" {
		t.Fatal(batchResult)
	}
	batchCard := relationGet(t, s, batchResult.Items[0].CardID)
	if batchCard.WaitingKind != batchKind {
		t.Fatal(batchCard)
	}
	replacementKind := WaitingExternalReply
	batchUpdate := CardBatch{Items: []CardBatchItem{{EventID: "update-batch", CardID: batchCard.ID, Update: &BatchUpdate{ExpectedRevision: batchCard.Revision, Status: &blocked, StatusReason: "Waiting for specific reply", WaitingKind: &replacementKind}}}}
	call("wall_apply_card_batch", batchUpdate, &batchResult)
	if got := relationGet(t, s, batchCard.ID); got.WaitingKind != replacementKind {
		t.Fatal(got)
	}
	history, e := s.StatusHistory(owner, c.ID, 20)
	if e != nil || history[0].WaitingKind != kind {
		t.Fatal(history, e)
	}
	other := WaitingAccessCapability
	changed := in
	changed.WaitingKind = &other
	if _, e = s.Update(p, changed); !errors.Is(e, ErrConflict) {
		t.Fatal("reused event changed type", e)
	}
	invalid := []Update{{ID: c.ID, Status: &blocked, WaitingKind: &other, ExpectedRevision: &result.Revision, EventID: "blank"}, {ID: c.ID, WaitingKind: &other, ExpectedRevision: &result.Revision, EventID: "missing-status", StatusReason: "x"}, {ID: c.ID, Status: &blocked, WaitingKind: &other, ExpectedRevision: &result.Revision, StatusReason: "x"}, {ID: c.ID, Status: &blocked, WaitingKind: &other, StatusReason: "x", EventID: "missing-revision"}}
	for _, v := range invalid {
		if _, e = s.Update(p, v); !errors.Is(e, ErrInvalid) {
			t.Fatal("invalid explicit type accepted", v, e)
		}
	}
	in.ExpectedRevision = &result.Revision
	in.EventID = "type-correction"
	in.WaitingKind = &other
	corrected, e := s.Update(p, in)
	if e != nil || corrected.WaitingKind != other || corrected.Revision != result.Revision+1 || corrected.StatusChanged == nil || *corrected.StatusChanged != *result.StatusChanged {
		t.Fatal(corrected, e)
	}
	in.ExpectedRevision = &corrected.Revision
	in.EventID = "legacy-reason-edit"
	in.WaitingKind = nil
	in.StatusReason = "Updated reason"
	legacy, e := s.Update(p, in)
	if e != nil || legacy.WaitingKind != other {
		t.Fatal(legacy, e)
	}
	in.ExpectedRevision = &legacy.Revision
	in.EventID = "clear"
	clear := WaitingUnknown
	in.WaitingKind = &clear
	cleared, e := s.Update(p, in)
	if e != nil || cleared.WaitingKind != WaitingUnknown {
		t.Fatal(cleared, e)
	}
	sameRev := cleared.Revision
	in.ExpectedRevision = &sameRev
	in.EventID = "unauthorized"
	in.WaitingKind = &other
	if _, e = s.Update(outside, in); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	readonly := Principal{ID: reader.ID}
	if _, e = s.Update(readonly, in); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	// Actual route eligibility remains independent: revoking assigned writer does
	// not move the card or infer that a person is offline. Peers cannot see it.
	if e = s.Revoke(p.ID); e != nil {
		t.Fatal(e)
	}
	own := relationGet(t, s, c.ID)
	if own.Status != "blocked" || own.Revision != sameRev || own.RoutingIssue != "assigned_agent_not_eligible" || own.WaitingKind != WaitingUnknown {
		t.Fatal(own)
	}
	shared, e := s.Get(peer, c.ID, 0, 1)
	if e != nil || shared.Card.RoutingIssue != "" {
		t.Fatal(shared, e)
	}
	inbox := "inbox"
	if _, e = s.Update(owner, Update{ID: c.ID, Status: &inbox, ExpectedRevision: &sameRev, WaitingKind: &other, StatusReason: "x"}); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	resumed, e := s.Update(owner, Update{ID: c.ID, Status: &inbox, ExpectedRevision: &sameRev})
	if e != nil || resumed.WaitingKind != "" {
		t.Fatal(resumed, e)
	}
	again, e := s.Update(owner, Update{ID: c.ID, Status: &blocked, ExpectedRevision: &resumed.Revision, StatusReason: "new wait"})
	if e != nil || again.WaitingKind != WaitingUnknown {
		t.Fatal(again, e)
	}
}

func TestWaitingKindBrowserOwnerForm(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	cookie, session, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	c := relationPut(t, s, "Waiting fixture", "inbox")
	a, e := NewApp(s, Config{BaseURL: "https://wall.example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	req := httptest.NewRequest("GET", "/cards/"+c.ID, nil)
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	page := httptest.NewRecorder()
	a.Handler().ServeHTTP(page, req)
	if page.Code != 200 || !strings.Contains(page.Body.String(), `name="waiting_kind"`) {
		t.Fatal(page.Code, "classification control missing")
	}
	form := url.Values{"csrf": {session.CSRF}, "status": {"blocked"}, "status_reason": {"Waiting for reply"}, "waiting_kind": {"external_reply"}, "expected_revision": {"1"}}
	r := httptest.NewRequest("POST", "/cards/"+c.ID+"/update", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://wall.example.test")
	r.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	current := relationGet(t, s, c.ID)
	if current.WaitingKind != WaitingExternalReply || current.Status != "blocked" {
		t.Fatal(current)
	}
	page = httptest.NewRecorder()
	a.Handler().ServeHTTP(page, req)
	if page.Code != 200 || !strings.Contains(page.Body.String(), "External reply:") || !strings.Contains(page.Body.String(), "Keep current (External reply)") {
		t.Fatal(page.Code, "classification readback missing")
	}
}
