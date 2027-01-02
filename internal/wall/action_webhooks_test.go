package wall

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	wallDB "github.com/arran4/wall/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const webhookFixtureRule = `when
 - Webhook()
if
 - Target: Status(blocked)
then
 - Target.SetStatus(inbox)
 - Target.SetNextActor(owner)
invalidate
 - AppliedCount() >= 1`

func TestActionWebhookMigrationPreservesLegacyState(t *testing.T) {
	all, e := wallDB.Migrations()
	if e != nil {
		t.Fatal(e)
	}
	entries, e := fs.ReadDir(all, ".")
	if e != nil {
		t.Fatal(e)
	}
	old := fstest.MapFS{}
	for _, ent := range entries {
		if strings.HasSuffix(ent.Name(), ".sql") && ent.Name() < "00054_" {
			b, e := fs.ReadFile(all, ent.Name())
			if e != nil {
				t.Fatal(e)
			}
			old[ent.Name()] = &fstest.MapFile{Data: b}
		}
	}
	db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "old.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if e = migrateStoreWith(db, old); e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`INSERT INTO cards(id,title,status,namespace,external_id,created,updated,revision,next_actor) VALUES
 ('a','A','done','','',1,2,3,'none'),('b','B','blocked','','',1,2,2,'owner'),('c','C','inbox','','',1,2,4,'owner'),('t','T','scheduled','','',1,2,2,'owner'),('g','G','blocked','','',1,2,2,'owner');
 INSERT INTO relation_groups(id,target_id,action_json) VALUES('group','g','{"status":"inbox"}');
 INSERT INTO card_relations(id,source_id,target_id,condition_json,target_condition_json,action_json,enabled,group_id,invalidation_json,invalidated_at,invalidated_reason,invalidated_card_id,invalidated_revision) VALUES
 (19,'a','b','{"status":"done"}','{"status":"blocked"}','{"status":"inbox"}',0,NULL,'{"applied_limit":1}',3,'applied_count_reached','b',2),
 (20,'c','g','{"status":"done"}','{"status":"blocked"}','{"status":"inbox"}',1,'group','{}',NULL,NULL,NULL,NULL),
 (21,'a','b','{"status":"done"}','{"status":"blocked"}','{"status":"inbox"}',1,NULL,'{}',NULL,NULL,NULL,NULL);
 INSERT INTO relation_runs(rule_id,source_revision,target_revision,outcome,created) VALUES(19,3,2,'applied',2),(21,3,2,'target_condition_not_met',2);
 INSERT INTO timed_actions(id,card_id,actor,due_ms,action_json,state,outcome,created,finished) VALUES('pending','t','owner',999999,'{"status":"inbox"}','pending','',2,0),('used','c','owner',2,'{"status":"inbox"}','applied','applied',1,2);
 INSERT INTO resource_links(id,card_id,provider,origin,repository,kind,identifier,parent_id,expected_commit,expected_branch,check_minutes,next_due_ms) VALUES('res','b','github','https://github.com','demo/repo','issue','1','','','',15,100000);
 INSERT INTO resource_observations(id,resource_id,revision,actor,state,blocker,evidence_url,checked_ms,provider_updated_ms,commit_sha,branch) VALUES('ob','res',1,'owner','closed','','https://github.com/demo/repo/issues/1',2,2,'','');
 INSERT INTO resource_confirmations VALUES('ob',3,1,2,'applied');
 INSERT INTO resource_mappings VALUES('res','closed','{"status":"blocked"}','{"status":"inbox"}');`)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO cli_device_logins(verifier_hash,code_hash,expires_ms) VALUES('fixture-verifier','fixture-code',1000010)"); e != nil {
		t.Fatal(e)
	}
	// Also preserve pending request metadata if the independently reviewed
	// migration 53 is present in the release train.
	if _, present := old["00053_cli_device_requests.sql"]; present {
		if _, e = db.Exec("UPDATE cli_device_logins SET requested_json='{}',review_session_hash='fixture-session',approved_minutes=30 WHERE verifier_hash='fixture-verifier'"); e != nil {
			t.Fatal(e)
		}
	}
	snapshot := func() map[string][][]any {
		m := map[string][][]any{}
		for _, table := range []string{"cards", "card_relations", "relation_groups", "relation_runs", "timed_actions", "resource_links", "resource_observations", "resource_confirmations", "resource_mappings", "cli_device_logins"} {
			rows, e := db.Query("SELECT * FROM " + table + " ORDER BY rowid")
			if e != nil {
				t.Fatal(e)
			}
			cols, e := rows.Columns()
			if e != nil {
				t.Fatal(e)
			}
			for rows.Next() {
				vs := make([]any, len(cols))
				ptr := make([]any, len(cols))
				for i := range vs {
					ptr[i] = &vs[i]
				}
				if e = rows.Scan(ptr...); e != nil {
					t.Fatal(e)
				}
				m[table] = append(m[table], vs)
			}
			rows.Close()
		}
		return m
	}
	before := snapshot()
	if e = migrateStoreWith(db, all); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(before, snapshot()) {
		t.Fatal("migration changed legacy state")
	}
	if e = db.QueryRow("SELECT count(*) FROM rule_triggers WHERE kind='source_becomes_matching'").Scan(new(int)); e != nil {
		t.Fatal(e)
	}
	var n int
	if e = db.QueryRow("SELECT count(*) FROM rule_triggers WHERE kind='source_becomes_matching'").Scan(&n); e != nil || n != 3 {
		t.Fatal(n, e)
	}
	if e = migrateStoreWith(db, all); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(before, snapshot()) {
		t.Fatal("repeat migration changed state")
	}
	if _, e = db.Exec("INSERT INTO card_relations(source_id,target_id,condition_json,target_condition_json,action_json) VALUES('a','c','{}','{}','{}')"); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow("SELECT count(*) FROM rule_triggers WHERE kind='source_becomes_matching'").Scan(&n); e != nil || n != 4 {
		t.Fatal(n, e)
	}
	// Resume actual store processing from the migrated database, without replaying
	// the already-matching source or any consumed timer/observation.
	s, e := OpenStore(db, func() time.Time { return time.UnixMilli(1000000) })
	if e != nil {
		t.Fatal(e)
	}
	labels := []string{"edited"}
	relationUpdate(t, s, owner, Update{ID: "b", Labels: &labels})
	if c := relationGet(t, s, "b"); c.Status != "blocked" {
		t.Fatal("historical source replayed", c)
	}
	done := "done"
	relationUpdate(t, s, owner, Update{ID: "c", Status: &done})
	if c := relationGet(t, s, "g"); c.Status != "inbox" {
		t.Fatal("group failed to release", c)
	}
	if changed, e := s.ProcessDueTimers(10); e != nil || !reflect.DeepEqual(changed, []string{"t"}) {
		t.Fatal("pending timer did not resume exactly once", changed, e)
	}
	if changed, e := s.ProcessDueTimers(10); e != nil || len(changed) != 0 {
		t.Fatal("consumed timer replayed", changed, e)
	}
	var applied int
	if e = db.QueryRow("SELECT count(*) FROM resource_confirmations WHERE observation_id='ob' AND outcome='applied'").Scan(&applied); e != nil || applied != 1 {
		t.Fatal("observation receipt changed", applied, e)
	}
}
func TestActionWebhookHTTPAndMCP(t *testing.T) {
	s, now := newStore(t)
	p, tok := agent(t, s, "alpha", "project:alpha")
	peer, _ := agent(t, s, "peer", "project:peer")
	card, e := s.Put(p, Put{Title: "Webhook", Namespace: "project:alpha", ExternalID: "callback-1", NextActor: NextAssignedAgent, Tags: []string{"project:alpha"}, Status: "blocked", StatusReason: "Fixture waiting reason"})
	if e != nil {
		t.Fatal(e)
	}
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	a, e := NewApp(s, Config{BaseURL: base, BootstrapToken: "synthetic-bootstrap-value-12345"})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = a.Handler()
	server.Start()
	defer server.Close()
	ctx := context.Background()
	mc, e := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{tok}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer mc.Close()
	call := func(name string, args any) []byte {
		t.Helper()
		res, e := mc.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || res.IsError {
			b, _ := json.Marshal(res)
			t.Fatalf("%s rejected: %v %s", name, e, b)
		}
		b, e := json.Marshal(res.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	call("wall_validate_action_webhook", map[string]string{"rule_text": webhookFixtureRule})
	var n int
	if e = s.db.QueryRow("SELECT count(*) FROM action_webhook_rules").Scan(&n); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	input := ActionWebhookInput{CardID: card.ID, ExpectedRevision: card.Revision, EventID: "create", RuleText: webhookFixtureRule, ExpiresMS: now.Add(time.Hour).UnixMilli()}
	var created ActionWebhookCreation
	if e = json.Unmarshal(call("wall_create_action_webhook", input), &created); e != nil || created.SigningSecret == "" || created.HookID == "" {
		t.Fatal("missing creation receipt", e)
	}
	var retry ActionWebhookCreation
	if e = json.Unmarshal(call("wall_create_action_webhook", input), &retry); e != nil || retry.HookID != created.HookID || retry.SigningSecret != "" {
		t.Fatal("unsafe retry", e)
	}
	if strings.Contains(string(call("wall_list_action_webhooks", map[string]string{"id": card.ID})), created.SigningSecret) {
		t.Fatal("secret leaked from list")
	}
	if _, e = s.ListActionWebhooks(peer, card.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal("peer visibility", e)
	}
	if e = s.RevokeActionWebhook(peer, card.ID, created.HookID); e == nil {
		t.Fatal("peer revoked callback")
	}
	key, _ := hex.DecodeString(created.SigningSecret)
	path := webhookPath + created.HookID
	stamp := strconv.FormatInt(now.Unix(), 10)
	send := func(event, st, body, signBody string) (int, ActionWebhookRun) {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.Header.Set("X-Wall-Timestamp", st)
		r.Header.Set("X-Wall-Delivery", event)
		r.Header.Set("X-Wall-Signature", hex.EncodeToString(webhookSignature(key, path, st, event, []byte(signBody))))
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		var run ActionWebhookRun
		_ = json.Unmarshal(w.Body.Bytes(), &run)
		return w.Code, run
	}
	if status, _ := send("tamper", stamp, `{}`, `{"expected_revision":1}`); status != 401 {
		t.Fatal("tamper", status)
	}
	if status, _ := send("old", strconv.FormatInt(now.Add(-6*time.Minute).Unix(), 10), `{}`, `{}`); status != 401 {
		t.Fatal("old timestamp", status)
	}
	if status, _ := send("arbitrary", stamp, `{"action":"done"}`, `{"action":"done"}`); status != 400 {
		t.Fatal("caller action", status)
	}
	stale := `{"expected_revision":999}`
	if code, r := send("stale", stamp, stale, stale); code != 200 || r.Outcome != "stale_revision" || r.AppliedCount != 0 {
		t.Fatal(code, r)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if code, r := send("apply", stamp, `{}`, `{}`); code != 200 || r.Outcome != "applied" || r.AppliedCount != 1 {
				t.Errorf("duplicate result: %d %+v", code, r)
			}
		}()
	}
	wg.Wait()
	if c := relationGet(t, s, card.ID); c.Status != "inbox" || c.Revision != card.Revision+1 || c.NextActor != NextOwner {
		t.Fatal(c)
	}
	if code, _ := send("apply", stamp, stale, stale); code != 409 {
		t.Fatal("changed duplicate", code)
	}
	if code, _ := send("fresh", stamp, `{}`, `{}`); code != 401 {
		t.Fatal("one-shot replay", code)
	}
	if e = s.db.QueryRow("SELECT count(*) FROM action_webhook_runs WHERE outcome='applied'").Scan(&n); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	if e = s.RevokeActionWebhook(p, card.ID, created.HookID); e != nil {
		t.Fatal(e)
	}
	if code, _ := send("apply", stamp, `{}`, `{}`); code != 401 {
		t.Fatal("revoked credential still usable", code)
	}
}
func TestActionWebhookBrowserOwnerOneTimeSecret(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	cookie, session, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	card := relationPut(t, s, "Owner card", "blocked")
	app, e := NewApp(s, Config{BaseURL: "https://wall.example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	req := httptest.NewRequest("GET", "/cards/"+card.ID+"?tab=rules", nil)
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	page := httptest.NewRecorder()
	app.Handler().ServeHTTP(page, req)
	token := regexp.MustCompile(`name="event_id" value="([a-f0-9]{32})"`).FindStringSubmatch(page.Body.String())
	if page.Code != 200 || len(token) < 2 || !strings.Contains(page.Body.String(), "Create signed action webhook") {
		t.Fatal("fixture browser form missing", page.Code)
	}
	form := url.Values{"csrf": {session.CSRF}, "revision": {strconv.FormatInt(card.Revision, 10)}, "event_id": {token[1]}, "label": {"fixture"}, "rule_text": {webhookFixtureRule}, "expires_hours": {"24"}, "issued_ms": {strconv.FormatInt(s.stamp(), 10)}}
	post := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/cards/"+card.ID+"/action-webhooks", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://wall.example.test")
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	first := post()
	if first.Code != 200 || !strings.Contains(first.Body.String(), "shown once") || first.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("creation page", first.Code, first.Body.String())
	}
	second := post()
	if second.Code != 200 || !strings.Contains(second.Body.String(), "not repeated") {
		t.Fatal("creation retry", second.Code, second.Body.String())
	}
	list, e := s.ListActionWebhooks(owner, card.ID)
	if e != nil || len(list) != 1 {
		t.Fatal(e, len(list))
	}
	page = httptest.NewRecorder()
	app.Handler().ServeHTTP(page, req)
	if page.Code != 200 || !strings.Contains(page.Body.String(), list[0].HookID) || strings.Contains(page.Body.String(), "signing secret (shown once") {
		t.Fatal("hook visibility", page.Code)
	}
}

func TestActionWebhookCurrentACLAndSharedLifetime(t *testing.T) {
	s, now := newStore(t)
	p, _ := agent(t, s, "author", "project:alpha")
	c := relationPut(t, s, "Guarded target", "blocked", "project:alpha")
	// A label-only action does not require routing authority but still requires current write scope.
	rule := `when
 - Webhook()
if
 - Target: Status(blocked)
then
 - Target.AddLabel("received")
invalidate
 - AppliedCount() >= 2`
	in := ActionWebhookInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: "first", RuleText: rule, ExpiresMS: now.Add(time.Hour).UnixMilli()}
	first, e := s.CreateActionWebhook(p, in)
	if e != nil {
		t.Fatal(e)
	}
	in.RuleID = first.RuleID
	in.EventID = "second"
	second, e := s.CreateActionWebhook(p, in)
	if e != nil || second.RuleID != first.RuleID || second.HookID == first.HookID {
		t.Fatal(e)
	}
	send := func(x ActionWebhookCreation, id string) (ActionWebhookRun, error) {
		key, _ := hex.DecodeString(x.SigningSecret)
		path := webhookPath + x.HookID
		stamp := strconv.FormatInt(now.Unix(), 10)
		body := []byte(`{}`)
		return s.deliverActionWebhook(x.HookID, path, stamp, id, hex.EncodeToString(webhookSignature(key, path, stamp, id, body)), body, ActionWebhookDelivery{})
	}
	if r, e := send(first, "event"); e != nil || r.AppliedCount != 1 || r.Outcome != "applied" {
		t.Fatal(r, e)
	}
	if r, e := send(second, "event"); e != nil || r.AppliedCount != 1 || r.Outcome != "unchanged" {
		t.Fatal(r, e)
	}
	empty := []string{}
	c = relationUpdate(t, s, owner, Update{ID: c.ID, Labels: &empty})
	if r, e := send(second, "event2"); e != nil || r.AppliedCount != 2 || r.Outcome != "applied" {
		t.Fatal(r, e)
	}
	if _, e = send(first, "new"); !errors.Is(e, ErrScope) {
		t.Fatal("shared rule not invalidated", e)
	}
	if r, e := send(first, "event"); e != nil || r.AppliedCount != 1 {
		t.Fatal("historical receipt changed", r, e)
	}
	in.RuleID = ""
	in.EventID = "new-rule"
	in.ExpectedRevision = relationGet(t, s, c.ID).Revision
	in.RuleText = strings.Replace(rule, "AppliedCount() >= 2", "Target.NoLongerMatches()", 1)
	other, e := s.CreateActionWebhook(p, in)
	if e != nil {
		t.Fatal(e)
	}
	inbox := "inbox"
	relationUpdate(t, s, owner, Update{ID: c.ID, Status: &inbox})
	if _, e = send(other, "new"); !errors.Is(e, ErrScope) {
		t.Fatal("guard-loss lifetime did not invalidate", e)
	}
	blocked := "blocked"
	relationUpdate(t, s, owner, Update{ID: c.ID, Status: &blocked, StatusReason: "Fixture waiting reason"})
	in.ExpectedRevision = relationGet(t, s, c.ID).Revision
	in.EventID = "acl"
	acl, e := s.CreateActionWebhook(p, in)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Revoke(p.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = send(acl, "new"); !errors.Is(e, ErrScope) {
		t.Fatal("revoked creator allowed", e)
	}
}

func TestActionWebhookMetadataExpiryAndBlockingAction(t *testing.T) {
	s, now := newStore(t)
	p, _ := agent(t, s, "writer", "project:alpha")
	peer, _ := agent(t, s, "peer", "project:alpha")
	c, e := s.Put(p, Put{Title: "Agent route", Namespace: "project:alpha", ExternalID: "route", Tags: []string{"project:alpha"}, NextActor: NextAssignedAgent, Status: "blocked", StatusReason: "Fixture waiting reason"})
	if e != nil {
		t.Fatal(e)
	}
	rule := strings.Replace(webhookFixtureRule, "Target.SetNextActor(owner)", "Target.SetNextActor(assigned_agent)", 1)
	in := ActionWebhookInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: "first", RuleText: rule, ExpiresMS: now.Add(time.Hour).UnixMilli()}
	x, e := s.CreateActionWebhook(p, in)
	if e != nil {
		t.Fatal(e)
	}
	label := "Renamed callback"
	expiry := now.Add(20 * time.Minute).UnixMilli()
	edit := ActionWebhookMetadataInput{CardID: c.ID, HookID: x.HookID, ExpectedRevision: x.MetadataRevision, Label: &label, ExpiresMS: &expiry}
	if _, err := s.db.Exec("UPDATE action_webhook_rules SET action_json='{}' WHERE id=?", x.RuleID); err == nil {
		t.Fatal("database allowed issued action rewrite")
	}
	if _, err := s.db.Exec("UPDATE rule_triggers SET signing_key=zeroblob(32) WHERE id=?", x.HookID); err == nil {
		t.Fatal("database allowed issued signing binding rewrite")
	}
	if _, e = s.UpdateActionWebhookMetadata(peer, edit); !errors.Is(e, ErrNotFound) {
		t.Fatal("peer edited callback", e)
	}
	updated, e := s.UpdateActionWebhookMetadata(p, edit)
	if e != nil || updated.MetadataRevision != x.MetadataRevision+1 || updated.RuleText != x.RuleText || updated.RuleRevision != x.RuleRevision || updated.ExpiresMS != expiry || updated.Label != label {
		t.Fatal(updated, e)
	}
	if _, e = s.UpdateActionWebhookMetadata(p, edit); !errors.Is(e, ErrConflict) {
		t.Fatal("stale metadata overwrote", e)
	}
	send := func(x ActionWebhookCreation, id string) (ActionWebhookRun, error) {
		key, _ := hex.DecodeString(x.SigningSecret)
		path := webhookPath + x.HookID
		stamp := strconv.FormatInt(now.Unix(), 10)
		body := []byte(`{}`)
		return s.deliverActionWebhook(x.HookID, path, stamp, id, hex.EncodeToString(webhookSignature(key, path, stamp, id, body)), body, ActionWebhookDelivery{})
	}
	if r, e := send(x, "route"); e != nil || r.Outcome != "applied" || r.CardStatus != "inbox" {
		t.Fatal(r, e)
	}
	if c = relationGet(t, s, c.ID); c.NextActor != NextAssignedAgent || c.Assignment == nil || c.Assignment.AgentID != p.ID {
		t.Fatal(c)
	}
	// A second rule must still respect unresolved required actions when closing.
	if _, e = s.AppendEventWithMetadata(p, c.ID, "Unresolved work", false, nil, "open-action", PostMetadata{Kind: CommentAction}); e != nil {
		t.Fatal(e)
	}
	c = relationGet(t, s, c.ID)
	in.ExpectedRevision = c.Revision
	in.EventID = "close"
	in.RuleText = "when\n - Webhook()\nif\n - Target: Status(inbox)\nthen\n - Target.SetStatus(done)"
	closeRule, e := s.CreateActionWebhook(p, in)
	if e != nil {
		t.Fatal(e)
	}
	if r, e := send(closeRule, "close"); e != nil || r.Outcome != "open_actions" || r.AppliedCount != 0 || r.CardRevision != c.Revision {
		t.Fatal(r, e)
	}
	if got := relationGet(t, s, c.ID); got.Status != "inbox" || got.Revision != c.Revision {
		t.Fatal("rejected action mutated card", got)
	}
	*now = now.Add(2 * time.Hour)
	if _, e = send(closeRule, "expired"); !errors.Is(e, ErrScope) {
		t.Fatal("expired callback accepted", e)
	}
	future := now.Add(time.Hour).UnixMilli()
	if _, e = s.UpdateActionWebhookMetadata(owner, ActionWebhookMetadataInput{CardID: c.ID, HookID: closeRule.HookID, ExpectedRevision: closeRule.MetadataRevision, ExpiresMS: &future}); !errors.Is(e, ErrConflict) {
		t.Fatal("expired callback revived", e)
	}
}
