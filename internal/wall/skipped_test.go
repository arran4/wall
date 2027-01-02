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
	"strings"
	"testing"
	"testing/fstest"
	"time"

	wallDB "github.com/arran4/wall/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSkippedDispositionSDKAndOwnerHTTP(t *testing.T) {
	s, now := newStore(t)
	const password = "synthetic-skip-test"
	if e := s.Bootstrap(password); e != nil {
		t.Fatal(e)
	}
	cookie, ownerSession, e := s.Login(password)
	if e != nil {
		t.Fatal(e)
	}
	p, token := agent(t, s, "pilot", "access:skip")
	_, outside := agent(t, s, "outside", "access:outside")
	srv := httptest.NewUnstartedServer(nil)
	base := "http://" + srv.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	srv.Config.Handler = app.Handler()
	srv.Start()
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	connect := func(token string) *mcp.ClientSession {
		t.Helper()
		client, err := mcp.NewClient(&mcp.Implementation{Name: "synthetic waiver", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { client.Close() })
		return client
	}
	inside, outsider := connect(token), connect(outside)
	call := func(client *mcp.ClientSession, name string, args map[string]any, out any) {
		t.Helper()
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || result == nil || result.IsError {
			t.Fatal(name, result, err)
		}
		raw, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, out); err != nil {
			t.Fatal(name, err)
		}
	}
	deny := func(client *mcp.ClientSession, name string, args map[string]any) {
		t.Helper()
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err == nil && (result == nil || !result.IsError) {
			t.Fatal("unexpected write", name, result)
		}
	}
	create := func(title, status string) Card {
		t.Helper()
		var c Card
		call(inside, "wall_upsert_card", map[string]any{"title": title, "status": status, "status_reason": fixtureWaitingReason(status), "next_actor": "assigned_agent", "namespace": "access:skip", "external_id": title, "tags": []string{"access:skip"}, "initial_kind": "action", "initial_post": "Unresolved required or optional work"}, &c)
		return c
	}
	fetch := func(c Card) Thread {
		t.Helper()
		var th Thread
		call(inside, "wall_get_card", map[string]any{"id": c.ID}, &th)
		return th
	}
	source := create("Optional rehearsal", "inbox")
	success := create("Success only review", "blocked")
	alternative := create("Evaluate after waiver", "blocked")
	post := fetch(source).Posts[0]
	for _, x := range []struct {
		target Card
		state  string
	}{{success, "done"}, {alternative, "skipped"}} {
		text := fmt.Sprintf("if\n - Source: Status(%s)\n - Target: Status(blocked)\nthen\n - Target.SetStatus(inbox)\n - Target.SetNextActor(assigned_agent)", x.state)
		var r Relation
		call(inside, "wall_create_relation_rule", map[string]any{"source_id": source.ID, "target_id": x.target.ID, "source_revision": source.Revision, "target_revision": x.target.Revision, "event_id": "edge:" + x.state, "rule_text": text}, &r)
	}
	argument := map[string]any{"id": source.ID, "post_id": post.ID, "done": true, "outcome": "skipped", "evidence": "Not worth the cost"}
	deny(inside, "wall_set_post_done", argument)
	deny(outsider, "wall_get_card", map[string]any{"id": source.ID})
	deny(inside, "wall_update_card", map[string]any{"id": source.ID, "status": "skipped", "status_reason": "Agent cannot waive", "expected_revision": source.Revision, "event_id": "unauthorized"})
	deny(inside, "wall_create_relation_rule", map[string]any{"source_id": source.ID, "target_id": success.ID, "source_revision": source.Revision, "target_revision": success.Revision, "event_id": "unauthorized-rule", "rule_text": "if\n - Source: Status(done)\nthen\n - Target.SetStatus(skipped)\n - Target.StatusReason(\"Agent cannot waive\")"})
	browser := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		req.Header.Set("Origin", base)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, req)
		return w
	}
	ownerBefore, e := s.Get(owner, source.ID, 0, 10)
	if e != nil || !ownerBefore.Card.Unread {
		t.Fatal(ownerBefore, e)
	}
	path := fmt.Sprintf("/cards/%s/posts/%d/done", source.ID, post.ID)
	waive := url.Values{"csrf": {ownerSession.CSRF}, "done": {"1"}, "resolution_outcome": {"skipped"}, "resolution_evidence": {"Not worth the cost"}}
	if w := browser(http.MethodPost, path, waive); w.Code != 303 {
		t.Fatal("owner waiver", w.Code, w.Body.String())
	}
	after := fetch(source)
	if after.Card.Status != "inbox" || after.Card.SkippedActions != 1 || after.Card.OpenActions != 0 || after.Posts[0].ResolutionOutcome != "skipped" || after.Posts[0].ResolvedBy != owner.ID || after.Posts[0].ResolvedEvidence != "Not worth the cost" {
		t.Fatal("waiver was treated as successful execution", after)
	}
	if got, err := s.Get(owner, source.ID, 0, 10); err != nil || !got.Card.Unread {
		t.Fatal("skip changed read state", got, err)
	}
	if w := browser(http.MethodPost, path, waive); w.Code != 303 {
		t.Fatal("identical waiver retry", w.Code, w.Body.String())
	}
	var n int
	if e = s.db.QueryRow("SELECT count(*) FROM post_resolution_history WHERE post_id=?", post.ID).Scan(&n); e != nil || n != 1 {
		t.Fatal("waiver retry duplicated history", n, e)
	}
	deny(inside, "wall_set_post_done", map[string]any{"id": source.ID, "post_id": post.ID, "done": false})
	deny(inside, "wall_update_card", map[string]any{"id": source.ID, "status": "done", "expected_revision": after.Card.Revision, "event_id": "false-success"})
	if fetch(success).Card.Status != "blocked" || fetch(alternative).Card.Status != "blocked" {
		t.Fatal("individual waiver falsely triggered card status condition")
	}
	var page Page
	call(inside, "wall_list_cards", map[string]any{"status": "all", "search": "PostOutcome(skipped)"}, &page)
	if len(page.Cards) != 1 || page.Cards[0].ID != source.ID {
		t.Fatal(page)
	}
	page = Page{}
	call(outsider, "wall_list_cards", map[string]any{"status": "all", "search": "PostOutcome(skipped)"}, &page)
	if len(page.Cards) != 0 {
		t.Fatal("waiver leaked across scopes", page)
	}
	// Preserve an actual open action and cancel the current timer when the
	// owner waives the whole discussion. Neither is successful completion.
	var open Post
	call(inside, "wall_append_post", map[string]any{"id": source.ID, "body": "Further unresolved rehearsal work", "kind": "action", "event_id": "other-work"}, &open)
	current := fetch(source).Card
	sched, e := s.ScheduleCard(p, ScheduleInput{CardID: source.ID, ExpectedRevision: current.Revision, EventID: "pending-rehearsal", DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: "assigned_agent"}})
	if e != nil {
		t.Fatal(e)
	}
	updatePath := "/cards/" + source.ID + "/update"
	skip := url.Values{"csrf": {ownerSession.CSRF}, "status": {"skipped"}, "status_reason": {"Owner waived the rehearsal"}, "expected_revision": {fmt.Sprint(sched.Card.Revision)}}
	if w := browser(http.MethodPost, updatePath, skip); w.Code != 303 {
		t.Fatal("owner skipped card", w.Code, w.Body.String())
	}
	current = fetch(source).Card
	if current.Status != "skipped" || current.NextActor != NextNone || current.Schedule != nil || current.OpenActions != 1 || current.StatusReason != "Owner waived the rehearsal" {
		t.Fatal(current)
	}
	if fetch(success).Card.Status != "blocked" || fetch(alternative).Card.Status != "inbox" || fetch(alternative).Card.NextActor != NextAssignedAgent {
		t.Fatal("wrong skipped route")
	}
	*now = now.Add(2 * time.Hour)
	if due, err := s.ProcessDueTimers(100); err != nil || len(due) != 0 {
		t.Fatal("waived card reactivated", due, err)
	}
	if audit, err := s.StatusHistory(owner, source.ID, 20); err != nil || len(audit) == 0 || audit[0].To != "skipped" || audit[0].Reason != "Owner waived the rehearsal" {
		t.Fatal(audit, err)
	}
	w := browser(http.MethodGet, "/cards/"+source.ID, nil)
	for _, needle := range []string{"state-pill skipped", "Skipped actions: 1", "Skipped by owner (not completed)", "Owner waived the rehearsal"} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), needle) {
			t.Fatal("missing visible waiver", needle, w.Code)
		}
	}
	if strings.Contains(w.Body.String(), `data-wall-frame="schedule"`) || strings.Contains(w.Body.String(), `data-wall-frame="next-actor"`) {
		t.Fatal("terminal action menu offered")
	}
	page = Page{}
	call(inside, "wall_list_cards", map[string]any{"status": "all", "search": "Status(skipped)"}, &page)
	if len(page.Cards) != 1 || page.Cards[0].ID != source.ID {
		t.Fatal(page)
	}
	deny(inside, "wall_update_card", map[string]any{"id": source.ID, "status": "inbox", "expected_revision": current.Revision, "event_id": "unauthorized-reopen"})
	if w = browser(http.MethodPost, updatePath, url.Values{"csrf": {ownerSession.CSRF}, "status": {"inbox"}, "expected_revision": {fmt.Sprint(current.Revision)}}); w.Code != 303 {
		t.Fatal("owner reopen", w.Code, w.Body.String())
	}
	if w = browser(http.MethodPost, path, url.Values{"csrf": {ownerSession.CSRF}, "done": {"0"}}); w.Code != 303 {
		t.Fatal("owner reopens waived step", w.Code, w.Body.String())
	}
	after = fetch(source)
	if after.Card.Status != "inbox" || after.Card.OpenActions != 2 || after.Card.SkippedActions != 0 || after.Posts[0].Done {
		t.Fatal(after)
	}
	if e = s.db.QueryRow("SELECT count(*) FROM post_resolution_history WHERE post_id=? AND outcome='skipped'", post.ID).Scan(&n); e != nil || n != 1 {
		t.Fatal("reopen discarded waiver evidence", n, e)
	}
}

func TestWaivedStepDoesNotAutomaticallyCompleteOverallWork(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "builder", "project:waiver")
	c := relationPut(t, s, "Overall work", "inbox", "project:waiver")
	a, e := s.AppendEventWithMetadata(p, c.ID, "Required operation", false, nil, "required", PostMetadata{Kind: CommentAction})
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.AppendEventWithMetadata(p, c.ID, "Optional rehearsal", false, nil, "optional", PostMetadata{Kind: CommentAction})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.SetPostResolution(owner, c.ID, b.ID, ResolutionInput{Done: true, Outcome: "skipped"}); !errors.Is(e, ErrInvalid) {
		t.Fatal("reason required", e)
	}
	if _, e = s.SetPostResolution(owner, c.ID, b.ID, ResolutionInput{Done: true, Outcome: "skipped", Evidence: "Owner waived optional rehearsal"}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.SetPostResolution(p, c.ID, a.ID, ResolutionInput{Done: true, Outcome: "completed", Evidence: "Verified required operation"}); e != nil {
		t.Fatal(e)
	}
	c = relationGet(t, s, c.ID)
	if c.Status != "inbox" || c.OpenActions != 0 || c.SkippedActions != 1 {
		t.Fatal(c)
	}
	done := "done"
	if _, e = s.Update(p, Update{ID: c.ID, Status: &done, ExpectedRevision: &c.Revision, StatusReason: "Cannot decide owner waiver"}); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if _, e = s.Update(owner, Update{ID: c.ID, Status: &done, ExpectedRevision: &c.Revision}); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	c, e = s.Update(owner, Update{ID: c.ID, Status: &done, ExpectedRevision: &c.Revision, StatusReason: "The actual required operation succeeded; optional rehearsal was waived"})
	if e != nil || c.Status != "done" || c.SkippedActions != 1 {
		t.Fatal(c, e)
	}
	// Reopen to an active state before a separate whole-card waiver; exact
	// receipt replays cannot re-run actions or create duplicate history.
	inbox, skipped := "inbox", "skipped"
	c, e = s.Update(owner, Update{ID: c.ID, Status: &inbox, ExpectedRevision: &c.Revision})
	if e != nil {
		t.Fatal(e)
	}
	in := Update{ID: c.ID, Status: &skipped, ExpectedRevision: &c.Revision, StatusReason: "New owner waiver", EventID: "owner-waiver"}
	waived, e := s.Update(owner, in)
	if e != nil {
		t.Fatal(e)
	}
	retry, e := s.Update(owner, in)
	if e != nil || retry.Revision != waived.Revision || retry.Status != "skipped" {
		t.Fatal(retry, e)
	}
	in.StatusReason = "different waiver"
	if _, e = s.Update(owner, in); !errors.Is(e, ErrConflict) {
		t.Fatal("changed receipt", e)
	}

	// The new query must not reveal private resolution state to a same-scope peer.
	peer, _ := agent(t, s, "peer", "project:waiver")
	privateCard := relationPut(t, s, "Private note", "inbox", "project:waiver")
	note, e := s.Append(p, privateCard.ID, "Private agent note", true, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.SetPostResolution(owner, privateCard.ID, note.ID, ResolutionInput{Done: true, Outcome: "skipped", Evidence: "private is not a public optional step"}); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	if _, e = s.SetPostResolution(p, privateCard.ID, note.ID, ResolutionInput{Done: true, Outcome: "completed", Evidence: "Verified internal work"}); e != nil {
		t.Fatal(e)
	}
	for _, who := range []Principal{p, peer} {
		page, e := s.List(who, Filter{Status: "all", Search: "PostOutcome(completed)"})
		if e != nil {
			t.Fatal(e)
		}
		found := false
		for _, item := range page.Cards {
			found = found || item.ID == privateCard.ID
		}
		if found != (who.ID == p.ID) {
			t.Fatal("private resolution query visibility", who, found)
		}
	}
}

func TestSkippedMigrationRetainsExactV24EvidenceAndIntegrity(t *testing.T) {
	files, e := wallDB.Migrations()
	if e != nil {
		t.Fatal(e)
	}
	entries, e := fs.ReadDir(files, ".")
	if e != nil {
		t.Fatal(e)
	}
	previous := fstest.MapFS{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") || name >= "00025_" {
			continue
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			t.Fatal(err)
		}
		previous[name] = &fstest.MapFile{Data: data}
	}
	migration, e := fs.ReadFile(files, "00025_skipped_disposition.sql")
	if e != nil {
		t.Fatal(e)
	}
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "wall.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			if err = migrateStoreWith(db, previous); err != nil {
				t.Fatal(err)
			}
			_, err = db.Exec(`
INSERT INTO cards(id,title,status,namespace,external_id,created,updated,revision,next_actor) VALUES('a','A','done','','',1,2,3,'none'),('b','B','blocked','','',1,2,1,'owner');
INSERT INTO posts(id,card_id,actor,author,body,private,created,kind) VALUES(1,'a','owner','Owner','completed',0,1,'action'),(2,'a','owner','Owner','replaced',0,1,'action'),(3,'a','owner','Owner','legacy resolution',0,1,'legacy');
INSERT INTO post_done(post_id,resolved_ms,resolved_by,resolved_author,evidence,outcome,follow_up_post_id) VALUES(1,2,'owner','Owner','verified','completed',NULL),(2,2,'owner','Owner','replaced','superseded',1),(3,0,'','','','',NULL);
INSERT INTO post_resolution_history(id,post_id,actor,author,done,evidence,outcome,follow_up_post_id,created) VALUES(7,1,'owner','Owner',1,'verified','completed',NULL,2),(8,2,'owner','Owner',1,'replaced','superseded',1,2);
INSERT INTO card_status_history(card_id,from_status,to_status,revision,actor,source,reason,created) VALUES('a','inbox','done',3,'owner','manual','verified',2);
INSERT INTO attachments(id,post_id,name,mime,size) VALUES('attachment',1,'file','text/plain',3); INSERT INTO attachment_chunks VALUES('attachment',0,x'010203');
INSERT INTO card_relations(source_id,target_id,condition_json,target_condition_json,action_json) VALUES('a','b','{"status":"done"}','{"status":"blocked"}','{"status":"inbox"}');
`)
			if err != nil {
				t.Fatal(err)
			}
			text := string(migration)
			if fail {
				text = strings.Replace(text, "INSERT INTO wall_v25_count SELECT NOT EXISTS", "DELETE FROM cards WHERE id='a';\nINSERT INTO wall_v25_count SELECT NOT EXISTS", 1)
			}
			candidate := fstest.MapFS{}
			for k, v := range previous {
				candidate[k] = v
			}
			candidate["00025_skipped_disposition.sql"] = &fstest.MapFile{Data: []byte(text)}
			err = migrateStoreWith(db, candidate)
			if (err != nil) != fail {
				t.Fatal(err)
			}
			var status, outcomes, history, contents string
			if err = db.QueryRow("SELECT status FROM cards WHERE id='a'").Scan(&status); err != nil || status != "done" {
				t.Fatal(status, err)
			}
			if err = db.QueryRow("SELECT group_concat(outcome,'|') FROM (SELECT outcome FROM post_done ORDER BY post_id)").Scan(&outcomes); err != nil || outcomes != "completed|superseded|" {
				t.Fatal(outcomes, err)
			}
			if err = db.QueryRow("SELECT group_concat(id||':'||outcome,'|') FROM (SELECT id,outcome FROM post_resolution_history ORDER BY id)").Scan(&history); err != nil || history != "7:completed|8:superseded" {
				t.Fatal(history, err)
			}
			if err = db.QueryRow("SELECT hex(data) FROM attachment_chunks WHERE attachment_id='attachment'").Scan(&contents); err != nil || contents != "010203" {
				t.Fatal(contents, err)
			}
			var fk, recorded, cards, relations int
			if err = db.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
				t.Fatal(fk, err)
			}
			if err = db.QueryRow("SELECT count(*) FROM goose_db_version WHERE version_id=25").Scan(&recorded); err != nil || recorded != map[bool]int{false: 1, true: 0}[fail] {
				t.Fatal(recorded, err)
			}
			if err = db.QueryRow("SELECT count(*) FROM cards").Scan(&cards); err != nil || cards != 2 {
				t.Fatal(cards, err)
			}
			if err = db.QueryRow("SELECT count(*) FROM card_relations").Scan(&relations); err != nil || relations != 1 {
				t.Fatal(relations, err)
			}
			if !fail {
				if _, err = db.Exec("UPDATE cards SET status='skipped' WHERE id='b'; UPDATE post_done SET outcome='skipped' WHERE post_id=3"); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
