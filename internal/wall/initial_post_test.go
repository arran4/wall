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

func TestMCPRequireInitialPostAtomic(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	p, tok := agent(t, s, "example", "project:test")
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
	sess, e := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{tok}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer sess.Close()
	gr, e := sess.CallTool(ctx, &mcp.CallToolParams{Name: "wall_get_guidance", Arguments: map[string]any{}})
	if e != nil || gr.IsError {
		t.Fatal(gr, e)
	}
	var guidance Guidance
	raw, _ := json.Marshal(gr.StructuredContent)
	if e = json.Unmarshal(raw, &guidance); e != nil {
		t.Fatal(e)
	}
	if guidance.DefaultVersion != "wall-basics-v10" {
		t.Fatal(guidance)
	}
	for _, text := range []string{"nonblank initial_post", "current verified state", "blockers", "who needs to act next only when", "durable context for another agent", "not be mistaken for owner tasks"} {
		if !strings.Contains(guidance.Defaults, text) {
			t.Fatalf("guidance missing %q", text)
		}
	}
	call := func(name string, args map[string]any, wantErr bool) Card {
		t.Helper()
		r, e := sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if wantErr {
			if e == nil && (r == nil || !r.IsError) {
				t.Fatal("accepted invalid", name, args, r)
			}
			return Card{}
		}
		if e != nil || r == nil || r.IsError {
			t.Fatal(name, r, e)
		}
		var c Card
		raw, _ := json.Marshal(r.StructuredContent)
		if e = json.Unmarshal(raw, &c); e != nil {
			t.Fatal(e)
		}
		return c
	}
	rows := func(table string) int {
		t.Helper()
		var n int
		if e := s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); e != nil {
			t.Fatal(e)
		}
		return n
	}
	baseline := rows("cards")
	args := map[string]any{"title": "Review", "namespace": "project:test", "external_id": "stable", "next_actor": "owner", "tags": []string{"project:test"}}
	call("wall_upsert_card", args, true)
	for _, bad := range []any{"", " \n\t ", "\u200b\u200d", 3, strings.Repeat("x", DefaultPostMaxBytes+1)} {
		args["initial_post"] = bad
		call("wall_upsert_card", args, true)
	}
	args["initial_post"] = "Check exact result"
	args["status"] = "done"
	call("wall_upsert_card", args, true)
	delete(args, "status")
	if rows("cards") != baseline || rows("posts") != 0 {
		t.Fatal("invalid request created rows")
	}
	// Inject failure after card allocation: both card and all write side
	// effects must roll back, not leave title-only cards.
	if _, e = s.db.Exec("CREATE TRIGGER fail_initial_post BEFORE INSERT ON posts WHEN NEW.body='fail synthetic' BEGIN SELECT RAISE(ABORT,'forced failure'); END;"); e != nil {
		t.Fatal(e)
	}
	args["initial_post"] = "fail synthetic"
	call("wall_upsert_card", args, true)
	if rows("cards") != baseline || rows("posts") != 0 {
		t.Fatal("partial upsert survived rollback")
	}
	args["initial_kind"] = "action"
	args["initial_post"] = "  Action for owner: Review the exact diff  "
	first := call("wall_upsert_card", args, false)
	if first.ID == "" || first.URL != base+"/cards/"+first.ID || first.Status != "inbox" || first.OpenActions != 1 {
		t.Fatal(first)
	}
	retry := call("wall_upsert_card", args, false)
	if retry.ID != first.ID || retry.Revision != first.Revision {
		t.Fatal(retry)
	}
	args["initial_post"] = "Another supplied body"
	retry = call("wall_upsert_card", args, false)
	if retry.ID != first.ID {
		t.Fatal(retry)
	}
	x, e := s.Get(p, first.ID, 0, 10)
	if e != nil || len(x.Posts) != 1 || x.Posts[0].Body != "Action for owner: Review the exact diff" || x.Posts[0].Done || x.Posts[0].Kind != CommentAction || x.Posts[0].Actor != p.ID || x.Posts[0].Private {
		t.Fatal(x, e)
	}
	// Updating metadata does not require a new initial post.
	call("wall_update_card", map[string]any{"id": first.ID, "title": "Retitled", "expected_revision": first.Revision}, false)
	x, e = s.Get(p, first.ID, 0, 10)
	if e != nil || x.Card.Title != "Retitled" || len(x.Posts) != 1 {
		t.Fatal(x, e)
	}
	fork := map[string]any{"id": first.ID, "title": "New discussion", "request_id": "stable-fork", "next_actor": "assigned_agent"}
	call("wall_fork_card", fork, true)
	fork["initial_post"] = " \n"
	call("wall_fork_card", fork, true)
	fork["initial_post"] = "fail synthetic"
	call("wall_fork_card", fork, true)
	if rows("cards") != baseline+1 || rows("posts") != 1 || rows("card_forks") != 0 {
		t.Fatal("partial fork survived rollback")
	}
	fork["initial_kind"] = "information"
	fork["initial_post"] = "Investigate the separate step."
	child := call("wall_fork_card", fork, false)
	if child.ID == first.ID || child.URL != base+"/cards/"+child.ID {
		t.Fatal(child)
	}
	retry = call("wall_fork_card", fork, false)
	if retry.ID != child.ID {
		t.Fatal(retry)
	}
	x, e = s.Get(p, child.ID, 0, 10)
	if e != nil || len(x.Posts) != 1 || x.Posts[0].Body != "Investigate the separate step." || x.Posts[0].Done || x.Posts[0].Kind != CommentInformation || x.Parent == nil || x.Parent.ID != first.ID {
		t.Fatal(x, e)
	}
	if rows("cards") != baseline+2 || rows("posts") != 2 || rows("card_forks") != 1 {
		t.Fatal("duplicates")
	}
}
