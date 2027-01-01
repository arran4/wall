package wall

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCommentKindsMCPAndRenderedProvenance(t *testing.T) {
	s, now := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	ownerToken, _, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	_, token, e := s.AddAgent("OAuth: Generic Client", []string{"project:sample", "agent:chatgpt"})
	if e != nil {
		t.Fatal(e)
	}
	card := relationPut(t, s, "Workstream", "inbox", "project:sample")
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, e := mcp.NewClient(&mcp.Implementation{Name: "synthetic", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	call := func(name string, args map[string]any, wantError bool) *mcp.CallToolResult {
		r, e := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if wantError {
			if e == nil && (r == nil || !r.IsError) {
				t.Fatal("expected MCP refusal", name, r)
			}
			return r
		}
		if e != nil || r.IsError {
			t.Fatal(name, r, e)
		}
		return r
	}
	appendPost := func(args map[string]any) Post {
		args["id"] = card.ID
		r := call("wall_append_post", args, false)
		b, e := json.Marshal(r.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		var post Post
		if e = json.Unmarshal(b, &post); e != nil {
			t.Fatal(e)
		}
		return post
	}
	task := appendPost(map[string]any{"kind": "action", "body": "Merge PR", "event_id": "task"})
	*now = now.Add(time.Minute)
	call("wall_set_post_done", map[string]any{"id": card.ID, "post_id": task.ID, "done": true}, true)
	call("wall_set_post_done", map[string]any{"id": card.ID, "post_id": task.ID, "done": true, "evidence": "Actual merged state verified on provider"}, false)
	summary := appendPost(map[string]any{"kind": "summary", "body": "User confirmed the reviewed changes", "source_refs": []string{"source:chat-1"}, "event_id": "summary"})
	if summary.Done || summary.DisplayAuthor != "agent:OAuth: Generic Client" || !strings.HasPrefix(summary.Author, "OAuth:") {
		t.Fatal(summary)
	}
	old := appendPost(map[string]any{"kind": "action", "body": "Attempt failed", "event_id": "old-attempt"})
	replacement := appendPost(map[string]any{"kind": "action", "body": "Corrected action", "event_id": "replacement"})
	res := call("wall_set_post_done", map[string]any{"id": card.ID, "post_id": old.ID, "done": true, "outcome": "superseded", "follow_up_post_id": replacement.ID, "evidence": "Failed attempt replaced with equivalent corrected action"}, false)
	raw, e := json.Marshal(res.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	var receipt PostResolution
	if e = json.Unmarshal(raw, &receipt); e != nil || receipt.Outcome != "superseded" || receipt.FollowUpPostURL != base+postURL(card.ID, replacement.ID) {
		t.Fatal(receipt, e)
	}
	atomicArgs := map[string]any{"kind": "action", "body": "Atomic replacement", "event_id": "atomic-replacement", "supersedes_post_ids": []int64{replacement.ID}, "supersede_reason": "Corrected procedure"}
	atomic := appendPost(atomicArgs)
	if atomic.Done || len(atomic.SupersededPostIDs) != 1 || atomic.SupersededPostIDs[0] != replacement.ID {
		t.Fatal(atomic)
	}
	if replay := appendPost(atomicArgs); replay.ID != atomic.ID {
		t.Fatal(replay)
	}
	call("wall_append_post", map[string]any{"id": card.ID, "kind": "action", "body": "Bad supersession", "event_id": "bad-atomic", "supersedes_post_ids": []int64{atomic.ID, summary.ID}, "supersede_reason": "Invalid target"}, true)
	thread, e := s.Get(owner, card.ID, 0, 100)
	if e != nil || thread.Card.OpenActions != 1 {
		t.Fatal(thread, e)
	}
	for _, p := range thread.Posts {
		if p.ID == replacement.ID && (p.ResolutionOutcome != "superseded" || p.FollowUpPostID != atomic.ID) {
			t.Fatal(p)
		}
	}
	req := httptest.NewRequest(http.MethodGet, card.URL, nil)
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: ownerToken})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	body := w.Body.String()
	for _, phrase := range []string{"User summary by ", "OAuth: Generic Client", "Actual merged state verified on provider", "Resolved 2030-01-02 00:01 UTC", "Created 2030-01-02 00:00 UTC", "source:chat-1", "Superseded by", "not completed", "Corrected action"} {
		if w.Code != 200 || !strings.Contains(body, phrase) {
			t.Fatal(w.Code, "missing", phrase)
		}
	}
}
