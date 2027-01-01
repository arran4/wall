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

func TestRoutingValidationMCP(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Bootstrap("synthetic-password"); err != nil {
		t.Fatal(err)
	}
	_, token := agent(t, s, "creator", "project:routing")
	_, peerToken := agent(t, s, "peer", "project:routing")
	_, hiddenToken := agent(t, s, "hidden", "project:other")
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	app, err := NewApp(s, Config{BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	connect := func(token string) *mcp.ClientSession {
		t.Helper()
		sess, err := mcp.NewClient(&mcp.Implementation{Name: "routing test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { sess.Close() })
		return sess
	}
	creator, peer, hidden := connect(token), connect(peerToken), connect(hiddenToken)
	call := func(sess *mcp.ClientSession, name string, args map[string]any, dst any, want string) {
		t.Helper()
		r, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if want != "" {
			if err != nil {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("%s: wanted %q, got %v", name, want, err)
				}
				return
			}
			if r == nil || !r.IsError {
				t.Fatalf("%s accepted invalid request", name)
			}
			var msg string
			for _, c := range r.Content {
				if txt, ok := c.(*mcp.TextContent); ok {
					msg += txt.Text
				}
			}
			if !strings.Contains(msg, want) {
				t.Fatalf("%s: wanted %q, got %q", name, want, msg)
			}
			return
		}
		if err != nil || r == nil || r.IsError {
			t.Fatal(name, r, err)
		}
		if dst != nil {
			b, err := json.Marshal(r.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(b, dst); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tool := range []string{"wall_update_card", "wall_append_post"} {
		var c Card
		call(creator, "wall_upsert_card", map[string]any{"title": tool, "initial_post": "Context", "initial_kind": "information", "namespace": "project:routing", "tags": []string{"project:routing"}, "external_id": tool, "next_actor": "assigned_agent"}, &c, "")
		makeArgs := func() map[string]any {
			v := map[string]any{"id": c.ID, "expected_revision": c.Revision, "event_id": "handoff", "next_actor": "owner"}
			if tool == "wall_append_post" {
				v["body"] = "Please verify the result."
				v["kind"] = "action"
			}
			return v
		}
		v := makeArgs()
		delete(v, "event_id")
		call(creator, tool, v, nil, "event_id")
		v = makeArgs()
		delete(v, "expected_revision")
		call(creator, tool, v, nil, "expected_revision")
		v = makeArgs()
		v["expected_revision"] = c.Revision + 1
		call(creator, tool, v, nil, "card revision changed")
		v = makeArgs()
		v["next_actor"] = "creator"
		call(creator, tool, v, nil, "next_actor must be")
		if tool == "wall_append_post" {
			v = makeArgs()
			delete(v, "next_actor")
			call(creator, tool, v, nil, "expected_revision on append requires next_actor")
			v = makeArgs()
			v["agent_note"] = true
			v["kind"] = "information"
			call(creator, tool, v, nil, "agent_note cannot be combined with next_actor")
		}
		v = makeArgs()
		call(peer, tool, v, nil, ErrScope.Error())
		call(hidden, tool, v, nil, ErrNotFound.Error())
		call(creator, tool, v, nil, "")
		call(creator, tool, v, nil, "") // Exact replay despite advanced revision.
		var got Thread
		call(creator, "wall_get_card", map[string]any{"id": c.ID}, &got, "")
		if got.Card.NextActor != NextOwner || got.Card.Revision <= c.Revision {
			t.Fatal(got.Card)
		}
		count := 1
		if tool == "wall_append_post" {
			count = 2
		}
		if len(got.Posts) != count {
			t.Fatalf("%s created duplicate posts: %d", tool, len(got.Posts))
		}
		v["next_actor"] = "none"
		call(creator, tool, v, nil, "event ID already used")
		v = makeArgs()
		v["event_id"] = "different-event"
		v["next_actor"] = "assigned_agent"
		call(creator, tool, v, nil, "card revision changed")

		// Two different valid handoffs race on the same revision. Only one
		// may commit; the second must not silently overwrite or add a post.
		results := make(chan *mcp.CallToolResult, 2)
		for _, dest := range []string{"assigned_agent", "none"} {
			v := makeArgs()
			v["event_id"] = "race-" + dest
			v["next_actor"] = dest
			v["expected_revision"] = got.Card.Revision
			if tool == "wall_append_post" {
				v["body"] = "Concurrent action " + dest
			}
			go func() {
				r, err := creator.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: v})
				if err != nil {
					results <- nil
					return
				}
				results <- r
			}()
		}
		var successful, conflicts int
		for range 2 {
			r := <-results
			if r == nil {
				t.Fatal("unexpected MCP transport failure")
			}
			if !r.IsError {
				successful++
				continue
			}
			for _, c := range r.Content {
				if txt, ok := c.(*mcp.TextContent); ok && strings.Contains(txt.Text, "card revision changed") {
					conflicts++
				}
			}
		}
		if successful != 1 || conflicts != 1 {
			t.Fatalf("%s simultaneous route: %d successes, %d conflicts", tool, successful, conflicts)
		}
		call(creator, "wall_get_card", map[string]any{"id": c.ID}, &got, "")
		if tool == "wall_append_post" {
			count++
		}
		if len(got.Posts) != count {
			t.Fatal("duplicate concurrent mutation", got.Posts)
		}
	}
	list, err := creator.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name != "wall_update_card" && tool.Name != "wall_append_post" {
			continue
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		for _, phrase := range []string{"human account owner", "expected_revision", "event_id", "required"} {
			if !strings.Contains(string(raw), phrase) {
				t.Errorf("%s schema missing %q: %s", tool.Name, phrase, raw)
			}
		}
	}
}
