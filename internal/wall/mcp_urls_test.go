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

func TestMCPCanonicalCardAndPostURLs(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	_, alpha := agent(t, s, "alpha", "project:test")
	_, beta := agent(t, s, "beta", "project:test")
	_, outside := agent(t, s, "outside", "project:other")
	card := relationPut(t, s, "Example", "inbox", "project:test")
	target := relationPut(t, s, "Target", "inbox", "project:test")
	relationAdd(t, s, Relation{SourceID: card.ID, TargetID: target.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "inbox"}})
	resource := resourceAdd(t, s, card, "issue", "42")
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
	connect := func(token string) *mcp.ClientSession {
		client, e := mcp.NewClient(&mcp.Implementation{Name: "synthetic", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { client.Close() })
		return client
	}
	a, b, o := connect(alpha), connect(beta), connect(outside)
	call := func(client *mcp.ClientSession, name string, args map[string]any, out any) {
		r, e := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || r.IsError {
			t.Fatal(name, r, e)
		}
		data, e := json.Marshal(r.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(data, out); e != nil {
			t.Fatal(name, e)
		}
	}
	deny := func(client *mcp.ClientSession, name string, args map[string]any) {
		r, e := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e == nil && (r == nil || !r.IsError) {
			t.Fatal("scope escaped", name, r)
		}
		if r != nil && r.StructuredContent != nil {
			raw, _ := json.Marshal(r.StructuredContent)
			if strings.Contains(string(raw), "/cards/") {
				t.Fatal("scope error returned link", name, string(raw))
			}
		}
	}
	cardURL := base + "/cards/" + card.ID
	var post Post
	appendArgs := map[string]any{"id": card.ID, "body": "Private example", "agent_note": true, "event_id": "post:url"}
	call(a, "wall_append_post", appendArgs, &post)
	wantPostURL := base + postURL(card.ID, post.ID)
	if post.CardURL != cardURL || post.PostURL != wantPostURL || post.AcknowledgedThroughPost == nil || *post.AcknowledgedThroughPost != 0 {
		t.Fatal(post)
	}
	var replay Post
	call(a, "wall_append_post", appendArgs, &replay)
	if replay.ID != post.ID || replay.CardURL != cardURL || replay.PostURL != wantPostURL {
		t.Fatal(replay)
	}
	var stored string
	if e = s.db.QueryRow("SELECT response FROM mutation_receipts WHERE event_id='post:url'").Scan(&stored); e != nil || strings.Contains(stored, "card_url") || strings.Contains(stored, "post_url") {
		t.Fatal("URL persisted in mutation receipt", stored, e)
	}
	var thread Thread
	call(a, "wall_get_card", map[string]any{"id": card.ID}, &thread)
	if thread.Card.URL != cardURL || len(thread.Posts) != 1 || thread.Posts[0].PostURL != wantPostURL || thread.Posts[0].CardURL != cardURL {
		t.Fatal(thread)
	}
	call(b, "wall_get_card", map[string]any{"id": card.ID}, &thread)
	if len(thread.Posts) != 0 {
		t.Fatal("private post leaked", thread)
	}
	var resolution resolutionReceipt
	call(a, "wall_set_post_done", map[string]any{"id": card.ID, "post_id": post.ID, "done": true}, &resolution)
	if !resolution.Done || resolution.CardURL != cardURL || resolution.PostURL != wantPostURL {
		t.Fatal(resolution)
	}
	deny(b, "wall_set_post_done", map[string]any{"id": card.ID, "post_id": post.ID, "done": true})
	deny(a, "wall_set_post_done", map[string]any{"id": target.ID, "post_id": post.ID, "done": true})
	deny(o, "wall_mark_read", map[string]any{"id": card.ID})
	var read map[string]any
	call(a, "wall_mark_read", map[string]any{"id": card.ID, "through_post": 999999}, &read)
	if read["read"] != true || read["card_url"] != cardURL || read["post_url"] != nil {
		t.Fatal(read)
	}
	var changes ChangePage
	call(a, "wall_list_changes", map[string]any{}, &changes)
	found := false
	for _, c := range changes.Changes {
		if c.PostID == post.ID {
			found = true
			if c.CardURL != cardURL || c.PostURL != wantPostURL {
				t.Fatal(c)
			}
		}
	}
	if !found {
		t.Fatal("own scoped post missing", changes)
	}
	call(b, "wall_list_changes", map[string]any{}, &changes)
	for _, c := range changes.Changes {
		if c.PostID == post.ID {
			t.Fatal("private change link leaked", c)
		}
	}
	var obs ResourceObservation
	params := map[string]any{"resource_id": resource.ID, "expected_revision": resource.Revision, "event_id": "provider:url", "state": "completed", "evidence_url": resource.URL}
	call(a, "wall_observe_resource", params, &obs)
	if obs.CardID != card.ID || obs.CardURL != cardURL {
		t.Fatal(obs)
	}
	call(a, "wall_observe_resource", params, &obs)
	if obs.CardID != card.ID || obs.CardURL != cardURL {
		t.Fatal(obs)
	}
	deny(o, "wall_observe_resource", params)
	if e = s.db.QueryRow("SELECT response FROM resource_receipts WHERE event_id='provider:url'").Scan(&stored); e != nil || strings.Contains(stored, "card_url") {
		t.Fatal("URL persisted in resource receipt", stored, e)
	}
	seen, e := s.Append(owner, card.ID, "Observed", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Append(owner, card.ID, "Later arrival", false, nil); e != nil {
		t.Fatal(e)
	}
	var ack Post
	call(a, "wall_append_post", map[string]any{"id": card.ID, "body": "Acknowledged", "event_id": "ack:mcp", "read_through_post": seen.ID}, &ack)
	if ack.AcknowledgedThroughPost == nil || *ack.AcknowledgedThroughPost != seen.ID {
		t.Fatal(ack)
	}
	var opt Post
	call(a, "wall_append_post", map[string]any{"id": card.ID, "body": "Not yet read", "event_id": "opt:mcp", "acknowledge_prior_posts": false}, &opt)
	if opt.AcknowledgedThroughPost != nil {
		t.Fatal(opt)
	}
	var resources ResourcesPage
	call(a, "wall_list_resources", map[string]any{"card_id": card.ID}, &resources)
	if len(resources.Resources) != 1 || resources.Resources[0].CardURL != cardURL {
		t.Fatal(resources)
	}
	var relations RelationList
	call(a, "wall_list_relations", map[string]any{"id": card.ID}, &relations)
	if len(relations.Relations) != 1 || relations.Relations[0].SourceCardURL != cardURL || relations.Relations[0].TargetCardURL != base+"/cards/"+target.ID {
		t.Fatal(relations)
	}
	var link CardLink
	call(a, "wall_set_card_link", map[string]any{"card_id": card.ID, "relationship": "reference", "url": "https://example.test/reference"}, &link)
	if link.CardURL != cardURL {
		t.Fatal(link)
	}
	call(a, "wall_get_card", map[string]any{"id": card.ID}, &thread)
	if len(thread.Links) != 1 || thread.Links[0].CardURL != cardURL {
		t.Fatal(thread)
	}
	var removed removeLinkReceipt
	call(a, "wall_remove_card_link", map[string]any{"card_id": card.ID, "id": link.ID, "expected_revision": link.Revision}, &removed)
	if !removed.Removed || removed.CardURL != cardURL {
		t.Fatal(removed)
	}

}
