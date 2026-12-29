package wall

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCommentLabelsSDKAndVisibleSamePostQuery(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	a, ta := agent(t, s, "writer", "project:labels")
	b, tb := agent(t, s, "peer", "project:labels")
	other, _ := agent(t, s, "outside", "project:outside")
	card := relationPut(t, s, "Both on one post", "inbox", "project:labels")
	split := relationPut(t, s, "Separate posts", "inbox", "project:labels")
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
	connect := func(token string) *mcp.ClientSession {
		t.Helper()
		c, e := mcp.NewClient(&mcp.Implementation{Name: "label-fixture", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	ca, cb := connect(ta), connect(tb)
	call := func(c *mcp.ClientSession, name string, args map[string]any, out any, fail bool) {
		t.Helper()
		r, e := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if fail {
			if e == nil && (r == nil || !r.IsError) {
				t.Fatal(name, "expected refusal")
			}
			return
		}
		if e != nil || r.IsError {
			t.Fatal(name, r, e)
		}
		raw, e := json.Marshal(r.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(raw, out); e != nil {
			t.Fatal(e)
		}
	}
	appendPost := func(card Card, body string, labels []string, private bool) Post {
		t.Helper()
		var post Post
		call(ca, "wall_append_post", map[string]any{"id": card.ID, "kind": "information", "body": body, "labels": labels, "event_id": body, "agent_note": private}, &post, false)
		return post
	}
	both := appendPost(card, "Review question", []string{"review", "question", "review"}, false)
	if !slices.Equal(both.Labels, []string{"question", "review"}) || both.Done || both.PostURL == "" || both.CardURL == "" {
		t.Fatal(both)
	}
	appendPost(split, "Question", []string{"question"}, false)
	appendPost(split, "Review", []string{"review"}, false)
	private := appendPost(card, "Private note", []string{"private-label"}, true)
	check := func(p Principal, query string, ids ...string) {
		t.Helper()
		page, e := s.List(p, Filter{Status: "all", Search: query})
		if e != nil || len(page.Cards) != len(ids) {
			t.Fatal(p.ID, query, page, e)
		}
		for _, id := range ids {
			found := false
			for _, c := range page.Cards {
				found = found || c.ID == id
			}
			if !found {
				t.Fatal(query, id, page)
			}
		}
	}
	check(a, `Post.Labels("question AND review")`, card.ID)
	check(b, `Post.Labels("question AND review")`, card.ID)
	check(other, `Post.Labels("question AND review")`)
	check(owner, `Post.Label("private-label")`, card.ID)
	check(a, `Post.Label("private-label")`, card.ID)
	check(b, `Post.Label("private-label")`)
	check(owner, `Label("question")`)
	var receipt PostLabelReceipt
	edit := map[string]any{"id": card.ID, "post_id": both.ID, "expected_labels": []string{"question", "review"}, "labels": []string{"report", "task"}, "event_id": "edit"}
	call(ca, "wall_set_post_labels", edit, &receipt, false)
	if !slices.Equal(receipt.Labels, []string{"report", "task"}) || receipt.PostURL != both.PostURL || receipt.CardURL != both.CardURL {
		t.Fatal(receipt)
	}
	var retry PostLabelReceipt
	call(ca, "wall_set_post_labels", edit, &retry, false)
	if retry.CardRevision != receipt.CardRevision {
		t.Fatal(retry)
	}
	call(cb, "wall_set_post_labels", edit, &retry, true)
	changed := map[string]any{"id": card.ID, "post_id": both.ID, "expected_labels": []string{"question", "review"}, "labels": []string{"other"}, "event_id": "stale"}
	call(ca, "wall_set_post_labels", changed, &retry, true)
	call(cb, "wall_set_post_labels", map[string]any{"id": card.ID, "post_id": private.ID, "expected_labels": []string{"private-label"}, "labels": []string{}, "event_id": "peer-private"}, &retry, true)
	check(a, `Post.Labels("report AND task")`, card.ID)
	check(a, `Post.Labels("question AND review")`)
	thread, e := s.Get(owner, card.ID, 0, 100)
	if e != nil || thread.Card.Status != "inbox" || len(thread.Card.Labels) != 0 || thread.Posts[0].Done || thread.Card.OpenActions != 0 {
		t.Fatal(thread, e)
	}
	call(ca, "wall_set_post_labels", map[string]any{"id": card.ID, "post_id": both.ID, "expected_labels": []string{"report", "task"}, "labels": []string{}, "event_id": "clear"}, &retry, false)
	check(a, `Post.Label("report")`)
	// First-comment authoring and selected batch use the same metadata path.
	var created Card
	call(ca, "wall_upsert_card", map[string]any{"title": "First labels", "namespace": "project:labels", "external_id": "first", "tags": []string{"project:labels"}, "next_actor": "assigned_agent", "initial_post": "Initial", "initial_kind": "information", "initial_post_labels": []string{"report", "summary"}}, &created, false)
	check(a, `Post.Labels("report AND summary")`, created.ID)
}
