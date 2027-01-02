package wall

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/net/html"
	"golang.org/x/net/websocket"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func newStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	now := time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)
	s, e := OpenStore(db, func() time.Time { return now })
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s, &now
}
func agent(t *testing.T, s *Store, name, tag string) (Principal, string) {
	t.Helper()
	_, tok, e := s.AddAgent(name, []string{tag})
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.Authenticate(tok)
	if e != nil {
		t.Fatal(e)
	}
	return p, tok
}
func TestScopeAndWorkflow(t *testing.T) {
	s, now := newStore(t)
	alpha, token := agent(t, s, "alpha", "project:alpha")
	beta, _ := agent(t, s, "beta", "project:beta")
	c, e := s.Put(alpha, Put{Title: "Example", Namespace: "project:alpha", ExternalID: "issue:1", Tags: []string{"project:alpha"}})
	if e != nil {
		t.Fatal(e)
	}
	same, e := s.Put(alpha, Put{Title: "Changed", Namespace: "project:alpha", ExternalID: "issue:1", Tags: []string{"project:alpha"}})
	if e != nil || same.ID != c.ID || same.Title != "Example" {
		t.Fatalf("idempotence: %+v %v", same, e)
	}
	if _, e = s.Get(beta, c.ID, 0, 20); !errors.Is(e, ErrNotFound) {
		t.Fatal("unscoped get", e)
	}
	tags := []string{"project:alpha", "project:beta"}
	if _, e = s.Update(alpha, Update{ID: c.ID, Tags: &tags}); !errors.Is(e, ErrScope) {
		t.Fatal("scope expansion", e)
	}
	if _, e = s.Update(owner, Update{ID: c.ID, Tags: &tags}); e != nil {
		t.Fatal(e)
	}
	var img bytes.Buffer
	if e = png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 2, 2))); e != nil {
		t.Fatal(e)
	}
	private, e := s.Append(alpha, c.ID, "Private draft", true, []ImageInput{{"test.png", img.Bytes()}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Append(owner, c.ID, "Owner reply", false, nil); e != nil {
		t.Fatal(e)
	}
	x, e := s.Get(beta, c.ID, 0, 20)
	if e != nil || len(x.Posts) != 1 || x.Posts[0].Body != "Owner reply" {
		t.Fatalf("private post leaked: %+v %v", x, e)
	}
	p, e := s.List(beta, Filter{Status: "all", Search: "Private draft"})
	if e != nil || len(p.Cards) != 0 {
		t.Fatal("private search leaked", e)
	}
	if _, _, e = s.Image(beta, private.Images[0].ID); !errors.Is(e, ErrNotFound) {
		t.Fatal("private image leaked", e)
	}
	_, b, e := s.Image(owner, private.Images[0].ID)
	if e != nil || !bytes.Equal(b, img.Bytes()) {
		t.Fatal("image roundtrip", e)
	}
	if e = s.MarkRead(alpha, c.ID, 0); e != nil {
		t.Fatal(e)
	}
	x, e = s.Get(alpha, c.ID, 0, 20)
	if e != nil || x.Card.Unread {
		t.Fatal("mark read", e)
	}
	due := now.Add(time.Hour).UnixMilli()
	c = relationGet(t, s, c.ID)
	if _, e = s.SetAssignment(owner, c.ID, c.Revision, &CardAssignment{AgentID: alpha.ID, Tag: "project:alpha"}, false); e != nil {
		t.Fatal(e)
	}
	c = relationGet(t, s, c.ID)
	if _, e = s.Update(alpha, Update{ID: c.ID, DeferUntil: &due}); !errors.Is(e, ErrInvalid) {
		t.Fatal("legacy timer requires current revision and stable event", e)
	}
	if _, e = s.Update(alpha, Update{ID: c.ID, DeferUntil: &due, ExpectedRevision: &c.Revision, EventID: "legacy-timer"}); e != nil {
		t.Fatal(e)
	}
	p, e = s.List(alpha, Filter{})
	if e != nil || len(p.Cards) != 0 {
		t.Fatal("deferred inbox", e)
	}
	p, e = s.List(alpha, Filter{Status: "scheduled"})
	if e != nil || len(p.Cards) != 1 {
		t.Fatal("deferred view", e)
	}
	*now = now.Add(2 * time.Hour)
	if _, e = s.ProcessDueTimers(10); e != nil {
		t.Fatal(e)
	}
	p, e = s.List(alpha, Filter{})
	if e != nil || len(p.Cards) != 1 {
		t.Fatal("due", e)
	}
	if e = s.Revoke(alpha.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Authenticate(token); !errors.Is(e, ErrScope) {
		t.Fatal("revoked token", e)
	}
	if _, e = s.Get(alpha, c.ID, 0, 20); !errors.Is(e, ErrNotFound) {
		t.Fatal("revoked scope", e)
	}
}

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}
func TestHTTPMCPWebsocket(t *testing.T) {
	s, _ := newStore(t)
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base, BootstrapToken: "synthetic-bootstrap-value-12345", Version: "test"})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	defer server.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	post := func(route string, v url.Values, origin string) *http.Response {
		t.Helper()
		req, e := http.NewRequest("POST", base+route, strings.NewReader(v.Encode()))
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		r, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	login, e := client.Get(base + "/login")
	if e != nil {
		t.Fatal(e)
	}
	login.Body.Close()
	if login.Header.Get("Referrer-Policy") != "same-origin" {
		t.Fatal("native same-origin forms must preserve Origin")
	}
	for _, origin := range []string{"null", "", "https://example.com"} {
		r := post("/bootstrap", url.Values{"token": {"synthetic-bootstrap-value-12345"}, "password": {"synthetic-test-password"}, "confirm": {"synthetic-test-password"}, "username": {"fixture"}}, origin)
		r.Body.Close()
		if r.StatusCode != 403 {
			t.Fatalf("bootstrap accepted origin %q: %d", origin, r.StatusCode)
		}
	}
	r := post("/bootstrap", url.Values{"token": {"synthetic-bootstrap-value-12345"}, "password": {"synthetic-test-password"}, "confirm": {"synthetic-test-password"}, "username": {"fixture"}}, base)
	if r.StatusCode != 200 {
		b, _ := io.ReadAll(r.Body)
		t.Fatalf("bootstrap %d %s", r.StatusCode, b)
	}
	r.Body.Close()
	u, _ := url.Parse(base)
	cookies := jar.Cookies(u)
	if len(cookies) != 1 {
		t.Fatal("missing cookie")
	}
	session, e := s.Session(cookies[0].Value)
	if e != nil {
		t.Fatal(e)
	}
	for _, origin := range []string{"https://example.com", "null", ""} {
		r = post("/cards", url.Values{"title": {"Wrong"}, "csrf": {session.CSRF}}, origin)
		r.Body.Close()
		if r.StatusCode != 403 {
			t.Fatalf("mutation accepted origin %q: %d", origin, r.StatusCode)
		}
	}
	r = post("/cards", url.Values{"title": {"Wrong"}, "csrf": {"bad"}}, base)
	r.Body.Close()
	if r.StatusCode != 403 {
		t.Fatal("csrf accepted")
	}
	cfg, e := websocket.NewConfig("ws"+strings.TrimPrefix(base, "http")+"/ws", base)
	if e != nil {
		t.Fatal(e)
	}
	cfg.Header.Set("Cookie", cookies[0].String())
	ws, e := websocket.DialConfig(cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer ws.Close()
	ws.SetDeadline(time.Now().Add(5 * time.Second))
	if e = websocket.JSON.Send(ws, fragmentSubscription{Type: "subscribe", Path: "/", Generation: 1}); e != nil {
		t.Fatal(e)
	}
	var event fragmentEvent
	if e = websocket.JSON.Receive(ws, &event); e != nil || event.Type != "fragment" || event.Generation != 1 || !strings.Contains(event.HTML, "wall-list") {
		t.Fatal(event, e)
	}
	r = post("/cards", url.Values{"title": {"Review example"}, "csrf": {session.CSRF}, "tags": {"project:alpha"}, "body": {"Owner note"}}, base)
	if r.StatusCode != 200 {
		b, _ := io.ReadAll(r.Body)
		t.Fatalf("create %d %s", r.StatusCode, b)
	}
	r.Body.Close()
	if e = websocket.JSON.Receive(ws, &event); e != nil || event.Type != "fragment" || event.Path != "/" || event.Generation != 1 || !strings.Contains(event.HTML, "Review example") {
		t.Fatal(event, e)
	}

	_, token := agent(t, s, "alpha", "project:alpha")
	mc := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	sess, e := mc.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer sess.Close()
	list, e := sess.ListTools(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	// Assert the additive agent bootstrap tool separately, preserving the
	// exact legacy registry expectation (also independently extended by
	// the action-webhook PR).
	workQueues := 0
	list.Tools = slices.DeleteFunc(list.Tools, func(tool *mcp.Tool) bool {
		if tool.Name != "wall_get_work_queue" {
			return false
		}
		workQueues++
		return true
	})
	if workQueues != 1 {
		t.Fatal("agent bootstrap tool count", workQueues)
	}
	var names []string
	for _, v := range list.Tools {
		names = append(names, v.Name)
	}
	want := []string{"wall_abort_attachment", "wall_accept_card", "wall_add_card_evidence", "wall_append_post", "wall_apply_card_batch", "wall_attachment_upload_status", "wall_begin_attachment", "wall_cancel_schedule", "wall_card_activity", "wall_claim_card", "wall_complete_triage", "wall_create_action_webhook", "wall_create_relation_rule", "wall_disable_own_relation", "wall_fork_card", "wall_get_attachment", "wall_get_card", "wall_get_collection_note", "wall_get_group", "wall_get_guidance", "wall_get_image", "wall_identity", "wall_issue_agent_cli_token", "wall_issue_job_upload", "wall_list_action_webhooks", "wall_list_agent_cli_tokens", "wall_list_card_evidence", "wall_list_card_reference_revisions", "wall_list_cards", "wall_list_changes", "wall_list_collections", "wall_list_due_resource_checks", "wall_list_groups", "wall_list_job_uploads", "wall_list_relations", "wall_list_resources", "wall_list_timed_actions", "wall_mark_read", "wall_observe_resource", "wall_propose_guidance", "wall_remove_card_link", "wall_revoke_action_webhook", "wall_revoke_agent_cli_token", "wall_revoke_job_upload", "wall_schedule_card", "wall_set_card_link", "wall_set_post_done", "wall_set_post_labels", "wall_update_action_webhook", "wall_update_card", "wall_update_card_reference", "wall_update_collection_note", "wall_upload_attachment_chunk", "wall_upsert_card", "wall_validate_action_webhook", "wall_validate_relation_rule"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("tool list %v", names)
	}
	result, e := sess.CallTool(ctx, &mcp.CallToolParams{Name: "wall_list_cards", Arguments: map[string]any{}})
	if e != nil || result.IsError {
		t.Fatalf("MCP list: %+v %v", result, e)
	}
	b, e := json.Marshal(result.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	var page Page
	if e = json.Unmarshal(b, &page); e != nil || len(page.Cards) != 1 || page.Cards[0].Title != "Review example" {
		t.Fatalf("MCP result: %s %v", b, e)
	}
	args := map[string]any{"id": page.Cards[0].ID, "expected_revision": page.Cards[0].Revision, "title": "Updated by agent", "event_id": "sync:card:1"}
	for range 2 {
		result, e = sess.CallTool(ctx, &mcp.CallToolParams{Name: "wall_update_card", Arguments: args})
		if e != nil || result.IsError {
			t.Fatalf("MCP guarded update: %+v %v", result, e)
		}
	}
	args["title"] = "Collision"
	result, e = sess.CallTool(ctx, &mcp.CallToolParams{Name: "wall_update_card", Arguments: args})
	if e == nil && !result.IsError {
		t.Fatal("MCP accepted event collision")
	}
	for range 2 {
		result, e = sess.CallTool(ctx, &mcp.CallToolParams{Name: "wall_append_post", Arguments: map[string]any{"id": page.Cards[0].ID, "body": "Agent reply", "event_id": "sync:post:1", "done": true}})
		if e != nil || result.IsError {
			t.Fatalf("MCP post: %+v %v", result, e)
		}
	}
	r = post("/cards/"+page.Cards[0].ID+"/done", url.Values{"csrf": {session.CSRF}, "expected_revision": {fmt.Sprint(page.Cards[0].Revision)}}, base)
	r.Body.Close()
	if r.StatusCode != 409 {
		t.Fatal("stale browser form accepted", r.StatusCode)
	}
	thread, e := s.Get(owner, page.Cards[0].ID, 0, 20)
	if e != nil || thread.Card.Revision != 2 || thread.Card.Title != "Updated by agent" || len(thread.Posts) != 2 || thread.Posts[1].Body != "Agent reply" || !thread.Posts[1].Done {
		t.Fatal("MCP append verification", e)
	}

	r = post("/cards/"+thread.Card.ID+"/done", url.Values{"csrf": {session.CSRF}, "expected_revision": {fmt.Sprint(thread.Card.Revision)}}, base)
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatal("fresh browser form failed", r.StatusCode)
	}
	thread, e = s.Get(owner, thread.Card.ID, 0, 20)
	if e != nil || thread.Card.Status != "done" || thread.Card.Revision != 3 {
		t.Fatal("fresh browser update", thread.Card, e)
	}

	result, e = sess.CallTool(ctx, &mcp.CallToolParams{Name: "wall_set_post_done", Arguments: map[string]any{"id": thread.Card.ID, "post_id": thread.Posts[0].ID, "done": true}})
	if e != nil || result.IsError {
		t.Fatalf("MCP done: %+v %v", result, e)
	}
	thread, e = s.Get(owner, thread.Card.ID, 0, 20)
	if e != nil || !thread.Posts[0].Done {
		t.Fatal("MCP did not mark comment done", e)
	}
	result, e = sess.CallTool(ctx, &mcp.CallToolParams{Name: "wall_fork_card", Arguments: map[string]any{"id": thread.Card.ID, "title": "Follow-up", "post_id": thread.Posts[0].ID, "request_id": "test-fork", "initial_post": "Investigate follow-up", "next_actor": "owner"}})
	if e != nil || result.IsError {
		t.Fatalf("MCP fork: %+v %v", result, e)
	}
	b, e = json.Marshal(result.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	var child Card
	if e = json.Unmarshal(b, &child); e != nil || child.Title != "Follow-up" {
		t.Fatal("fork result", child, e)
	}
	result, e = sess.CallTool(ctx, &mcp.CallToolParams{Name: "wall_get_card", Arguments: map[string]any{"id": child.ID}})
	if e != nil || result.IsError {
		t.Fatalf("MCP backlink: %+v %v", result, e)
	}
	b, e = json.Marshal(result.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	var childThread Thread
	if e = json.Unmarshal(b, &childThread); e != nil || childThread.Parent == nil || childThread.Parent.URL != base+postURL(thread.Card.ID, thread.Posts[0].ID) || len(childThread.Posts) != 1 || childThread.Posts[0].Body != "Investigate follow-up" || childThread.Posts[0].Done {
		t.Fatal("MCP source link", childThread, e)
	}
	var feed ChangePage
	cursor := ""
	var changes []Change
	for range 10 {
		params := map[string]any{"limit": 2}
		if cursor != "" {
			params["cursor"] = cursor
		}
		result, e = sess.CallTool(ctx, &mcp.CallToolParams{Name: "wall_list_changes", Arguments: params})
		if e != nil || result.IsError {
			t.Fatal("MCP change feed", result, e)
		}
		b, e = json.Marshal(result.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(b, &feed); e != nil || feed.ResyncRequired || feed.NextCursor == "" {
			t.Fatal("MCP change page", feed, e)
		}
		changes = append(changes, feed.Changes...)
		cursor = feed.NextCursor
		if !feed.HasMore {
			break
		}
	}
	var kinds []string
	ids := map[string]bool{}
	for _, v := range changes {
		if v.ID == "" || ids[v.ID] {
			t.Fatal("duplicate/missing event ID", v)
		}
		ids[v.ID] = true
		kinds = append(kinds, v.Kind)
	}
	wantKinds := []string{"card_created", "post_appended", "card_updated", "post_appended", "post_resolved", "card_updated", "post_resolved", "card_created", "post_appended", "fork_linked"}
	if feed.HasMore || !reflect.DeepEqual(kinds, wantKinds) {
		t.Fatal("MCP change ordering", kinds)
	}

	if e = s.MarkPresented(owner, thread.Card.ID, []int64{thread.Posts[0].ID}); e != nil {
		t.Fatal(e)
	}

	r, e = client.Get(base + thread.Card.URL)
	if e != nil {
		t.Fatal(e)
	}
	doc, e := html.Parse(r.Body)
	r.Body.Close()
	if e != nil || r.StatusCode != 200 {
		t.Fatal("card render", r.StatusCode, e)
	}
	var folded, backlink bool
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			attrs := map[string]string{}
			for _, a := range n.Attr {
				attrs[a.Key] = a.Val
			}
			if n.Data == "details" && attrs["id"] == fmt.Sprintf("post-%d", thread.Posts[0].ID) && slices.Contains(strings.Fields(attrs["class"]), "resolved-post") {
				_, open := attrs["open"]
				folded = !open
			}
			if n.Data == "a" && attrs["href"] == "/cards/"+child.ID && attrs["data-wall-origin"] != "" {
				for ancestor := n.Parent; ancestor != nil; ancestor = ancestor.Parent {
					for _, attr := range ancestor.Attr {
						if attr.Key == "data-wall-frame" && attr.Val == "relationships" {
							backlink = true
						}
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if backlink {
		t.Fatal("discussion renders link panel unexpectedly")
	}
	linkResp, e := client.Get(base + "/cards/" + thread.Card.ID + "?tab=relationships")
	if e != nil {
		t.Fatal(e)
	}
	linkDoc, e := html.Parse(linkResp.Body)
	linkResp.Body.Close()
	if e != nil {
		t.Fatal(e)
	}
	walk(linkDoc)
	if !folded || !backlink {
		t.Fatal("card HTML lacks collapsed post or child backlink", folded, backlink)
	}
	r = post(fmt.Sprintf("/cards/%s/posts/%d/done", thread.Card.ID, thread.Posts[0].ID), url.Values{"csrf": {session.CSRF}, "done": {"0"}}, base)
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatal("HTTP reopen", r.StatusCode)
	}
	thread, e = s.Get(owner, thread.Card.ID, 0, 20)
	if e != nil || thread.Posts[0].Done {
		t.Fatal("HTTP reopen verification", e)
	}
	r = post("/cards/"+thread.Card.ID+"/fork", url.Values{"csrf": {session.CSRF}, "title": {"Another fork"}}, base)
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatal("HTTP fork", r.StatusCode)
	}
	thread, e = s.Get(owner, thread.Card.ID, 0, 20)
	if e != nil || len(thread.Children) != 2 {
		t.Fatal("HTTP fork verification", thread, e)
	}
	req, _ := http.NewRequest("POST", base+"/mcp", strings.NewReader("{}"))
	r, e = http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	r.Body.Close()
	if r.StatusCode != 401 {
		t.Fatal("unauthenticated MCP")
	}
}
