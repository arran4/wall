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
	"sync"
	"testing"
	"testing/fstest"
	"time"

	wallDB "github.com/arran4/wall/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func choiceDefs() []CommentChoiceDefinition {
	return []CommentChoiceDefinition{
		{ID: "forward", Label: "Use forward merges", Response: "Use forward merges to preserve reviewed commits.", Then: CommentChoiceThen{Resolve: true, Route: NextAssignedAgent}},
		{ID: "rebase", Label: "Use true rebase", Response: "Rebase after verifying the previous patch.", Then: CommentChoiceThen{Route: choiceUnchanged}},
	}
}
func choiceCard(t *testing.T, s *Store, p Principal, name string) Card {
	t.Helper()
	c, e := s.PutWithInitialPostKind(p, Put{Title: name, Namespace: "project:choice", ExternalID: name, Tags: []string{"project:choice"}, NextActor: NextAssignedAgent}, "Context only", CommentInformation)
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func newChoice(t *testing.T, s *Store, p Principal, c Card, event string) Post {
	t.Helper()
	q, e := s.AppendEventWithMetadata(p, c.ID, "Choose how to proceed", false, nil, event, PostMetadata{Kind: CommentAction, NextActor: NextOwner, ExpectedRevision: &c.Revision, ResponseChoices: choiceDefs()})
	if e != nil {
		t.Fatal(e)
	}
	return q
}
func choiceThread(t *testing.T, s *Store, p Principal, id string) Thread {
	t.Helper()
	v, e := s.Get(p, id, 0, 100)
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func choiceSnapshot(t *testing.T, s *Store, id string, pid int64) commentChoiceInvocation {
	t.Helper()
	v := choiceThread(t, s, owner, id)
	for _, p := range v.Posts {
		if p.ID == pid && len(p.ResponseChoices) > 0 && p.ResponseChoices[0].CanExecute {
			c := p.ResponseChoices[0]
			return commentChoiceInvocation{Revision: c.Revision, LatestPublicPost: c.LatestPublicPost}
		}
	}
	t.Fatal("expected visible active choice", pid, v)
	return commentChoiceInvocation{}
}

func TestCommentChoiceExecutionAndImmutableReceipt(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "worker", "project:choice")
	peer, _ := agent(t, s, "peer", "project:choice")
	c := choiceCard(t, s, p, "choice")
	src := newChoice(t, s, p, c, "choice-1")
	original := choiceDefs()
	retry, e := s.AppendEventWithMetadata(p, c.ID, "Choose how to proceed", false, nil, "choice-1", PostMetadata{Kind: CommentAction, NextActor: NextOwner, ExpectedRevision: &c.Revision, ResponseChoices: original})
	if e != nil || retry.ID != src.ID || len(retry.ResponseChoices) != 2 {
		t.Fatal(retry, e)
	}
	altered := choiceDefs()
	altered[0].Label = "Different"
	if _, e = s.AppendEventWithMetadata(p, c.ID, "Choose how to proceed", false, nil, "choice-1", PostMetadata{Kind: CommentAction, NextActor: NextOwner, ExpectedRevision: &c.Revision, ResponseChoices: altered}); !errors.Is(e, ErrConflict) {
		t.Fatal("changed append retry", e)
	}
	for _, v := range choiceThread(t, s, p, c.ID).Posts {
		for _, ch := range v.ResponseChoices {
			if ch.CanExecute {
				t.Fatal("agent can execute choice")
			}
		}
	}
	in := choiceSnapshot(t, s, c.ID, src.ID)
	if _, e = s.executeCommentChoice(peer, c.ID, src.ID, "forward", in); !errors.Is(e, ErrScope) {
		t.Fatal("agent impersonation", e)
	}
	if _, e = s.executeCommentChoice(p, c.ID, src.ID, "forward", in); !errors.Is(e, ErrScope) {
		t.Fatal("agent impersonation", e)
	}
	in.Edit = true
	in.Response = "Use forward merges, but verify every affected PR."
	in.Then = CommentChoiceThen{Resolve: true, Route: NextAssignedAgent}
	receipt, e := s.executeCommentChoice(owner, c.ID, src.ID, "forward", in)
	if e != nil || receipt.Response != in.Response || !receipt.Edited || receipt.SourcePostID != src.ID || receipt.EventID != commentResponseEventID(src.ID, "forward") {
		t.Fatal(receipt, e)
	}
	final := choiceThread(t, s, owner, c.ID)
	if final.Card.Status != "inbox" || final.Card.NextActor != NextAssignedAgent || final.Card.OpenActions != 0 || len(final.Posts) != 3 {
		t.Fatal(final)
	}
	old, reply := final.Posts[1], final.Posts[2]
	if !old.Done || old.ResponseEvent == nil || old.ResponseChoices[0].Response != original[0].Response || old.ResponseChoices[0].CanExecute || reply.ID != receipt.ResponsePostID || reply.ResponseEvent == nil || reply.Actor != owner.ID || reply.Body != in.Response || reply.Kind != CommentInformation || reply.OwnerEditable {
		t.Fatal(old, reply)
	}
	if e = s.editOwnerComment(owner, c.ID, reply.ID, reply.BodyRevision, "attempt rewrite"); !errors.Is(e, ErrConflict) {
		t.Fatal("decision receipt comment edited", e)
	}
	again, e := s.executeCommentChoice(owner, c.ID, src.ID, "forward", in)
	if e != nil || again != receipt {
		t.Fatal(again, e)
	}
	in.Response = "Other reply"
	if _, e = s.executeCommentChoice(owner, c.ID, src.ID, "forward", in); !errors.Is(e, ErrConflict) {
		t.Fatal("changed replay", e)
	}
	if _, e = s.executeCommentChoice(owner, c.ID, src.ID, "rebase", in); !errors.Is(e, ErrConflict) {
		t.Fatal("second choice", e)
	}
	if len(choiceThread(t, s, owner, c.ID).Posts) != 3 {
		t.Fatal("duplicate response")
	}
}

func TestCommentChoiceGuardsAndAtomicRollback(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "worker", "project:choice")
	peer, _ := agent(t, s, "peer", "project:choice")
	c := choiceCard(t, s, p, "guard")
	valid := PostMetadata{Kind: CommentAction, NextActor: NextOwner, ExpectedRevision: &c.Revision, ResponseChoices: choiceDefs()}
	bad := valid
	bad.Kind = CommentInformation
	if _, e := s.AppendEventWithMetadata(p, c.ID, "invalid kind", false, nil, "bad", bad); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	if _, e := s.AppendEventWithMetadata(p, c.ID, "private", true, nil, "bad", valid); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	if _, e := s.AppendEventWithMetadata(owner, c.ID, "owner creates agent choice", false, nil, "bad", valid); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	if _, e := s.AppendEventWithMetadata(peer, c.ID, "peer", false, nil, "bad", valid); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	bad = valid
	bad.ResponseChoices = choiceDefs()
	bad.ResponseChoices[1].ID = bad.ResponseChoices[0].ID
	if _, e := s.AppendEventWithMetadata(p, c.ID, "duplicate choice", false, nil, "bad", bad); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	bad = valid
	bad.ResponseChoices = choiceDefs()
	bad.ResponseChoices[0].Then.Route = "complete"
	if _, e := s.AppendEventWithMetadata(p, c.ID, "destructive choice", false, nil, "bad", bad); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	if _, e := s.AppendEventWithMetadata(p, c.ID, "missing event", false, nil, "", valid); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	src := newChoice(t, s, p, c, "guard")
	in := choiceSnapshot(t, s, c.ID, src.ID)
	c2 := choiceCard(t, s, p, "other-card")
	if _, e := s.executeCommentChoice(owner, c2.ID, src.ID, "forward", in); !errors.Is(e, ErrNotFound) {
		t.Fatal("foreign source", e)
	}
	if e := s.revokeCommentChoices(peer, c.ID, src.ID); !errors.Is(e, ErrScope) {
		t.Fatal("peer revoke", e)
	}
	if _, e := s.AppendEventWithMetadata(p, c.ID, "New public observation", false, nil, "new", PostMetadata{Kind: CommentInformation}); e != nil {
		t.Fatal(e)
	}
	if _, e := s.executeCommentChoice(owner, c.ID, src.ID, "forward", in); !errors.Is(e, ErrConflict) {
		t.Fatal("new post stale", e)
	}
	in = choiceSnapshot(t, s, c.ID, src.ID)
	// A second owner task must not be silently stranded by the first choice.
	next := choiceThread(t, s, owner, c.ID).Card
	if _, e := s.AppendEventWithMetadata(p, c.ID, "Other independent owner decision", false, nil, "other-decision", PostMetadata{Kind: CommentAction, NextActor: NextOwner, ExpectedRevision: &next.Revision}); e != nil {
		t.Fatal(e)
	}
	in = choiceSnapshot(t, s, c.ID, src.ID)
	before := choiceThread(t, s, owner, c.ID)
	if _, e := s.executeCommentChoice(owner, c.ID, src.ID, "forward", in); !errors.Is(e, errChoiceOtherActions) {
		t.Fatal(e)
	}
	after := choiceThread(t, s, owner, c.ID)
	if len(after.Posts) != len(before.Posts) || after.Card.OpenActions != before.Card.OpenActions {
		t.Fatal("partial mutation", after)
	}
	if e := s.revokeCommentChoices(p, c.ID, src.ID); e != nil {
		t.Fatal(e)
	}
	if _, e := s.executeCommentChoice(owner, c.ID, src.ID, "forward", in); !errors.Is(e, ErrConflict) {
		t.Fatal("revoked choice executed", e)
	}
	if v := choiceThread(t, s, owner, c.ID); v.Posts[1].ResponseChoices[0].State != "revoked" {
		t.Fatal(v)
	}
}

func TestCommentChoiceConcurrentAndSuperseded(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "worker", "project:choice")
	c := choiceCard(t, s, p, "race")
	src := newChoice(t, s, p, c, "race")
	in := choiceSnapshot(t, s, c.ID, src.ID)
	var wg sync.WaitGroup
	outcomes := make(chan error, 2)
	for _, id := range []string{"forward", "rebase"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_, e := s.executeCommentChoice(owner, c.ID, src.ID, id, in)
			outcomes <- e
		}(id)
	}
	wg.Wait()
	close(outcomes)
	successes := 0
	for e := range outcomes {
		if e == nil {
			successes++
		} else if !errors.Is(e, ErrConflict) {
			t.Fatal(e)
		}
	}
	if successes != 1 || len(choiceThread(t, s, owner, c.ID).Posts) != 3 {
		t.Fatal("duplicate execution", successes)
	}
	c = choiceCard(t, s, p, "supersede")
	src = newChoice(t, s, p, c, "old")
	in = choiceSnapshot(t, s, c.ID, src.ID)
	snapshot := choiceThread(t, s, owner, c.ID).Card
	_, e := s.AppendEventWithMetadata(p, c.ID, "Replacement decision", false, nil, "replace", PostMetadata{Kind: CommentAction, NextActor: NextOwner, ExpectedRevision: &snapshot.Revision, SupersedesPostIDs: []int64{src.ID}, SupersedeReason: "New options"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.executeCommentChoice(owner, c.ID, src.ID, "forward", in); !errors.Is(e, ErrConflict) {
		t.Fatal("superseded executed", e)
	}
	if e = s.SetPostDone(owner, c.ID, src.ID, false); e != nil {
		t.Fatal(e)
	}
	thread := choiceThread(t, s, owner, c.ID)
	in.Revision = thread.Card.Revision
	in.LatestPublicPost = thread.Posts[len(thread.Posts)-1].ID
	if _, e = s.executeCommentChoice(owner, c.ID, src.ID, "forward", in); !errors.Is(e, ErrConflict) {
		t.Fatal("reopened old choice", e)
	}
}

func TestCommentChoiceMCPAndHTTP(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	p, agentToken := agent(t, s, "worker", "project:choice")
	c := choiceCard(t, s, p, "http")
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client, e := mcp.NewClient(&mcp.Implementation{Name: "synthetic", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{agentToken}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	call := func(name string, args any) *mcp.CallToolResult {
		t.Helper()
		r, e := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || r.IsError {
			t.Fatal(name, r, e)
		}
		return r
	}
	raw := call("wall_append_post", map[string]any{"id": c.ID, "event_id": "mcp-choice", "kind": "action", "next_actor": "owner", "expected_revision": c.Revision, "body": "Inspect the choice, or simply reply in Markdown.", "response_choices": choiceDefs()})
	b, e := json.Marshal(raw.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	var src Post
	if e = json.Unmarshal(b, &src); e != nil || len(src.ResponseChoices) != 2 {
		t.Fatal(src, e)
	}
	tools, e := client.ListTools(ctx, &mcp.ListToolsParams{})
	if e != nil {
		t.Fatal(e)
	}
	for _, tool := range tools.Tools {
		if strings.Contains(tool.Name, "execute_comment_choice") {
			t.Fatal("MCP exposes owner choice execution")
		}
	}
	path := "/cards/" + c.ID
	req := httptest.NewRequest(http.MethodGet, base+path, nil)
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	for _, phrase := range []string{"Use forward merges", "Then: Mark this decision answered", "Inspect / edit Use forward merges", "When Comment(", "this invocation only", "Revoke response choices"} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), phrase) {
			t.Fatal(w.Code, "missing", phrase)
		}
	}
	in := choiceSnapshot(t, s, c.ID, src.ID)
	fields := url.Values{"csrf": {session.CSRF}, "expected_revision": {fmt.Sprint(in.Revision)}, "latest_public_post": {fmt.Sprint(in.LatestPublicPost)}, "choice_mode": {"default"}}
	route := path + fmt.Sprintf("/posts/%d/choices/forward/execute", src.ID)
	submit := func(cookie bool, from string, v url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, base+route, strings.NewReader(v.Encode()))
		req.Header.Set("Origin", from)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie {
			req.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		} else {
			req.Header.Set("Authorization", "Bearer "+agentToken)
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, req)
		return w
	}
	if r := submit(false, base, fields); r.Code != 401 {
		t.Fatal("agent bearer browser execution", r.Code)
	}
	if r := submit(true, "https://other.example", fields); r.Code != 403 {
		t.Fatal("origin", r.Code)
	}
	bad := url.Values{}
	for k, v := range fields {
		bad[k] = v
	}
	bad.Set("response", "hidden tampering")
	if r := submit(true, base, bad); r.Code != 400 {
		t.Fatal("direct mode override", r.Code)
	}
	bad.Del("response")
	bad.Set("csrf", "bad")
	if r := submit(true, base, bad); r.Code != 403 {
		t.Fatal("csrf", r.Code)
	}
	if r := submit(true, base, fields); r.Code != 303 {
		t.Fatal(r.Code, r.Body.String())
	}
	if r := submit(true, base, fields); r.Code != 303 {
		t.Fatal("retry", r.Code)
	}
	thread := choiceThread(t, s, owner, c.ID)
	if len(thread.Posts) != 3 || thread.Posts[2].Actor != "owner" || thread.Posts[2].ResponseEvent == nil || thread.Posts[2].Body != choiceDefs()[0].Response {
		t.Fatal(thread)
	}
}

func TestCommentChoiceAssignmentAndMigration(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "worker", "project:choice")
	peer, _ := agent(t, s, "peer", "project:choice")
	c := choiceCard(t, s, p, "assignment")
	src := newChoice(t, s, p, c, "assignment")
	in := choiceSnapshot(t, s, c.ID, src.ID)
	if _, e := s.SetAssignment(owner, c.ID, in.Revision, &CardAssignment{AgentID: peer.ID, Tag: "project:choice"}, false); e != nil {
		t.Fatal(e)
	}
	snapshot := choiceThread(t, s, owner, c.ID)
	in.Revision = snapshot.Card.Revision // Even a fresh or forged revision cannot target the new assignee.
	if _, e := s.executeCommentChoice(owner, c.ID, src.ID, "forward", in); !errors.Is(e, ErrConflict) {
		t.Fatal("rerouted choice", e)
	}
	if len(snapshot.Posts) != 2 || snapshot.Posts[1].ResponseChoices[0].CanExecute {
		t.Fatal(snapshot)
	}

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
		if !strings.HasSuffix(name, ".sql") || name >= "00058_" {
			continue
		}
		data, e := fs.ReadFile(files, name)
		if e != nil {
			t.Fatal(e)
		}
		previous[name] = &fstest.MapFile{Data: data}
	}
	db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "wall.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if e = migrateStoreWith(db, previous); e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`INSERT INTO cards(id,title,status,namespace,external_id,created,updated) VALUES('a','A','inbox','','',1,1);
        INSERT INTO posts(id,card_id,actor,author,body,private,created,kind) VALUES(42,'a','owner','Owner','retained body',0,1,'action');
        INSERT INTO post_done(post_id,resolved_ms,resolved_by,resolved_author,evidence,outcome) VALUES(42,2,'owner','Owner','retained evidence','completed');
        INSERT INTO attachments(id,post_id,name,mime,size) VALUES('attachment',42,'file','text/plain',3);
        INSERT INTO attachment_chunks VALUES('attachment',0,x'010203')`)
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 2; i++ {
		if e = migrateStoreWith(db, files); e != nil {
			t.Fatal(e)
		}
	}
	var body, evidence, bytesHex string
	var choices, events, fks int
	if e = db.QueryRow(`SELECT p.body,d.evidence,hex(a.data) FROM posts p JOIN post_done d ON p.id=d.post_id JOIN attachments x ON x.post_id=p.id JOIN attachment_chunks a ON a.attachment_id=x.id WHERE p.id=42`).Scan(&body, &evidence, &bytesHex); e != nil {
		t.Fatal(e)
	}
	if body != "retained body" || evidence != "retained evidence" || bytesHex != "010203" {
		t.Fatal(body, evidence, bytesHex)
	}
	if e = db.QueryRow("SELECT (SELECT count(*) FROM post_response_choices),(SELECT count(*) FROM post_response_events),(SELECT count(*) FROM pragma_foreign_key_check)").Scan(&choices, &events, &fks); e != nil || choices != 0 || events != 0 || fks != 0 {
		t.Fatal(choices, events, fks, e)
	}
}
