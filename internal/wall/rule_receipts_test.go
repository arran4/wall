package wall

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	wallDB "github.com/arran4/wall/internal/db"
)

func TestOwnerRuleCreateLostReceipt(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Bootstrap("synthetic-test-password"); err != nil {
		t.Fatal(err)
	}
	cookie, session, err := s.Login("synthetic-test-password")
	if err != nil {
		t.Fatal(err)
	}
	source := relationPut(t, s, "Receipt source", "inbox", "project:alpha")
	target := relationPut(t, s, "Receipt target", "blocked", "project:alpha")
	app, err := NewApp(s, Config{BaseURL: "https://wall.example.test", CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	path := "/cards/" + source.ID + "/relations"
	// Confirm the actual rendered form has a canonical token even without JS.
	req := httptest.NewRequest(http.MethodGet, "/cards/"+source.ID+"?tab=rules", nil)
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	page := httptest.NewRecorder()
	app.Handler().ServeHTTP(page, req)
	token := regexp.MustCompile(`<input type="hidden" name="rule_event" value="([a-f0-9]{32})">`).FindStringSubmatch(page.Body.String())
	if page.Code != 200 || len(token) != 2 {
		t.Fatal("native rule token missing", page.Code)
	}
	form := url.Values{"csrf": {session.CSRF}, "direction": {"outgoing"}, "other": {target.ID},
		"rule_event": {token[1]}, "rule_text": {"if\n - Source: Status(done)\n - Target: Status(blocked)\nthen\n - Target.SetStatus(inbox)"}}
	request := func(values url.Values, origin, token string, enhanced bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		if enhanced {
			r.Header.Set("X-Wall-Rule", "1")
		}
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	first := request(form, "https://wall.example.test", cookie, true)
	firstID := first.Header().Get("X-Wall-Rule-ID")
	if first.Code != 204 || firstID == "" || first.Header().Get("X-Wall-Rule-Event") != form.Get("rule_event") {
		t.Fatal(first.Code, first.Header(), first.Body.String())
	}
	// A rule created before invalidation existed hashed the same typed
	// request without the optional field. Preserve that receipt identity.
	c, targetCondition, action, err := parseRuleDSL(form.Get("rule_text"))
	if err != nil {
		t.Fatal(err)
	}
	legacy := Relation{SourceID: source.ID, TargetID: target.ID, Condition: c, TargetCondition: targetCondition, Action: action}
	legacyDigest, err := mutationDigest(form.Get("rule_event"), legacy)
	if err != nil {
		t.Fatal(err)
	}
	var savedDigest string
	if err := s.db.QueryRow("SELECT digest FROM mutation_receipts WHERE actor=? AND card_id=? AND operation='relation_create' AND event_id=?", owner.ID, source.ID, form.Get("rule_event")).Scan(&savedDigest); err != nil || savedDigest != legacyDigest {
		t.Fatalf("plain rule no longer retains legacy receipt digest: %v", err)
	}
	// The server committed but the response was lost. The exact same request
	// is safe to replay even though a fresh transport connection is used.
	replay := request(form, "https://wall.example.test", cookie, true)
	if replay.Code != 204 || replay.Header().Get("X-Wall-Rule-ID") != firstID || replay.Header().Get("X-Wall-Rule-Event") != form.Get("rule_event") {
		t.Fatalf("lost receipt created another rule: first %s, replay %s (%d)", firstID, replay.Header().Get("X-Wall-Rule-ID"), replay.Code)
	}
	original := form.Get("rule_text")
	form.Set("rule_text", strings.Replace(original, "Status(done)", "Status(failed)", 1))
	if w := request(form, "https://wall.example.test", cookie, true); w.Code != 409 {
		t.Fatal("changed same event", w.Code)
	}
	form.Set("rule_text", original)
	if w := request(form, "https://wrong.example.test", cookie, true); w.Code != 403 {
		t.Fatal("origin bypass", w.Code)
	}
	if w := request(form, "https://wall.example.test", "", true); w.Code != 401 {
		t.Fatal("session bypass", w.Code)
	}
	form.Set("csrf", "bad")
	if w := request(form, "https://wall.example.test", cookie, true); w.Code != 403 {
		t.Fatal("csrf bypass", w.Code)
	}
	form.Set("csrf", session.CSRF)
	event := form.Get("rule_event")
	form.Add("rule_event", event)
	if w := request(form, "https://wall.example.test", cookie, true); w.Code != 400 {
		t.Fatal("ambiguous token", w.Code)
	}
	form.Del("rule_event")
	if w := request(form, "https://wall.example.test", cookie, true); w.Code != 400 {
		t.Fatal("no token", w.Code)
	}
	form.Set("rule_event", event)
	// Native fallback may resubmit the same POST after a lost redirect.
	if w := request(form, "https://wall.example.test", cookie, false); w.Code != 303 {
		t.Fatal("native replay", w.Code)
	}
	rules, err := s.ListRelations(owner, source.ID)
	if err != nil || len(rules.Relations) != 1 || strconv.FormatInt(rules.Relations[0].ID, 10) != firstID {
		t.Fatal("duplicate rule", rules, err)
	}
	// A validation error never consumes the attempt. Correcting it before
	// first successful commit is allowed; a fresh event permits a genuinely
	// new rule, even if the normalized rule happens to match another.
	form.Set("rule_event", strings.Repeat("c", 32))
	form.Set("rule_text", "invalid")
	if w := request(form, "https://wall.example.test", cookie, true); w.Code != 400 {
		t.Fatal("invalid rule", w.Code)
	}
	form.Set("rule_text", original)
	if w := request(form, "https://wall.example.test", cookie, true); w.Code != 204 || w.Header().Get("X-Wall-Rule-ID") == firstID {
		t.Fatal("fresh rule", w.Code, w.Header())
	}
	rules, err = s.ListRelations(owner, source.ID)
	if err != nil || len(rules.Relations) != 2 {
		t.Fatal(rules, err)
	}
}

// The durable receipt and linked rule are one transaction. An injected failure
// between them must not leave an enabled rule, and restart must replay the
// exact committed receipt (not insert another).
func TestOwnerRuleReceiptAtomicAndPersistent(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "rule.sqlite")
	open := func() *Store {
		db, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatal(err)
		}
		s, err := OpenStore(db)
		if err != nil {
			db.Close()
			t.Fatal(err)
		}
		return s
	}
	s := open()
	source := relationPut(t, s, "Source", "inbox", "project:alpha")
	target := relationPut(t, s, "Target", "blocked", "project:alpha")
	input := Relation{SourceID: source.ID, TargetID: target.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "inbox"}}
	event := strings.Repeat("d", 32)
	if _, err := s.db.Exec(`CREATE TRIGGER fail_rule_receipt BEFORE INSERT ON mutation_receipts WHEN NEW.operation='relation_create' BEGIN SELECT RAISE(ABORT,'synthetic receipt failure'); END;`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.createRelationWithReceipt(owner, source.ID, event, input); err == nil {
		t.Fatal("injected failure unexpectedly committed")
	}
	rules, err := s.ListRelations(owner, source.ID)
	if err != nil || len(rules.Relations) != 0 {
		t.Fatal("stranded rule", rules, err)
	}
	if _, err = s.db.Exec("DROP TRIGGER fail_rule_receipt"); err != nil {
		t.Fatal(err)
	}
	committed, err := s.createRelationWithReceipt(owner, source.ID, event, input)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer s.Close()
	replay, err := s.createRelationWithReceipt(owner, source.ID, event, input)
	originalBytes, firstErr := json.Marshal(committed)
	replayBytes, secondErr := json.Marshal(replay)
	if err != nil || firstErr != nil || secondErr != nil || !bytes.Equal(originalBytes, replayBytes) {
		t.Fatal("persistent exact receipt", string(originalBytes), string(replayBytes), err, firstErr, secondErr)
	}
	rules, err = s.ListRelations(owner, source.ID)
	if err != nil || len(rules.Relations) != 1 {
		t.Fatal("duplicate after reopen", rules, err)
	}
	agent, _ := agent(t, s, "Limited", "project:alpha")
	if _, err = s.createRelationWithReceipt(agent, source.ID, event, input); err != ErrScope {
		t.Fatal("agent used owner receipt", err)
	}
}

func TestOwnerRuleReceiptMigrationPreservesV38(t *testing.T) {
	files, err := wallDB.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		t.Fatal(err)
	}
	old := fstest.MapFS{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() >= "00039" {
			continue
		}
		data, err := fs.ReadFile(files, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		old[entry.Name()] = &fstest.MapFile{Data: data}
	}
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "v38.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err = migrateStoreWith(db, old); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO cards(id,title,status,namespace,external_id,created,updated) VALUES('c','Original','inbox','','',1,1)"); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"update", "append", "schedule", "cancel_schedule", "card_reference", "card_evidence", "post_labels"} {
		if _, err = db.Exec("INSERT INTO mutation_receipts(actor,card_id,operation,event_id,digest,response) VALUES('owner','c',?,?,?,?)", op, "exact-event", "stable-"+op, []byte{1, 0, 2, 255}); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := func() [][]string {
		rows, err := db.Query("SELECT actor,card_id,operation,event_id,digest,hex(response) FROM mutation_receipts ORDER BY operation")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := [][]string{}
		for rows.Next() {
			record := make([]string, 6)
			if err = rows.Scan(&record[0], &record[1], &record[2], &record[3], &record[4], &record[5]); err != nil {
				t.Fatal(err)
			}
			out = append(out, record)
		}
		if err = rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := snapshot()
	if err = migrateStoreWith(db, files); err != nil {
		t.Fatal(err)
	}
	if after := snapshot(); !reflect.DeepEqual(before, after) {
		t.Fatal("altered existing receipts", before, after)
	}
	if _, err = db.Exec("INSERT INTO mutation_receipts(actor,card_id,operation,event_id,digest,response) VALUES('owner','c','relation_create','new','digest',x'1122')"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO mutation_receipts(actor,card_id,operation,event_id,digest,response) VALUES('owner','c','arbitrary_operation','new','digest',x'1122')"); err == nil {
		t.Fatal("operation check removed")
	}
	var count int
	if err = db.QueryRow("SELECT count(*) FROM pragma_foreign_key_check").Scan(&count); err != nil || count != 0 {
		t.Fatal("foreign key check", count, err)
	}
}
