package wall

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPTermAndAuthorizationHints(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	_, writer := agent(t, s, "writer", "project:test")
	_, reader, e := s.AddAgent("reader", []string{"project:test"}, false)
	if e != nil {
		t.Fatal(e)
	}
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
	connect := func(tok string) *mcp.ClientSession {
		t.Helper()
		sess, e := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{tok}}, DisableStandaloneSSE: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { sess.Close() })
		return sess
	}
	w, r := connect(writer), connect(reader)
	list, e := w.ListTools(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	type hints struct{ read, destructive, idempotent, needsWrite bool }
	read := hints{true, false, false, false}
	additive := hints{false, false, true, true}
	mutable := hints{false, true, false, true}
	mutableStable := hints{false, true, true, true}
	expected := map[string]hints{
		"wall_get_work_queue": read,
		"wall_identity":       read, "wall_issue_agent_cli_token": mutable, "wall_list_agent_cli_tokens": read, "wall_revoke_agent_cli_token": {false, true, true, false}, "wall_list_job_uploads": read, "wall_issue_job_upload": mutable, "wall_revoke_job_upload": mutableStable, "wall_get_guidance": read, "wall_list_cards": read, "wall_list_changes": read,
		"wall_list_collections": read, "wall_list_groups": read, "wall_get_group": read, "wall_get_collection_note": read, "wall_update_collection_note": mutableStable,
		"wall_list_card_reference_revisions": read, "wall_update_card_reference": mutableStable,
		"wall_list_card_evidence": read, "wall_add_card_evidence": additive,
		"wall_list_timed_actions": read, "wall_list_resources": read, "wall_list_due_resource_checks": read, "wall_list_relations": read,
		"wall_validate_relation_rule": read, "wall_validate_action_webhook": read, "wall_list_action_webhooks": read, "wall_create_action_webhook": additive, "wall_revoke_action_webhook": mutableStable, "wall_update_action_webhook": mutable, "wall_get_card": read, "wall_get_image": read, "wall_get_attachment": read,
		// Reading an upload is nonmutating but remains restricted to its
		// uploader and the existing write grant.
		"wall_attachment_upload_status": {true, false, false, true},
		"wall_upsert_card":              additive, "wall_fork_card": additive, "wall_propose_guidance": additive, "wall_create_relation_rule": additive,
		"wall_schedule_card": mutableStable, "wall_cancel_schedule": mutableStable, "wall_apply_card_batch": mutableStable, "wall_observe_resource": mutableStable, "wall_disable_own_relation": mutableStable,
		"wall_update_card": mutable, "wall_set_card_link": mutable, "wall_remove_card_link": mutable, "wall_append_post": mutable,
		"wall_accept_card": mutableStable, "wall_card_activity": mutableStable, "wall_claim_card": mutableStable, "wall_complete_triage": mutable, "wall_mark_read": mutable, "wall_begin_attachment": mutable,
		"wall_upload_attachment_chunk": mutable, "wall_abort_attachment": mutable, "wall_set_post_done": mutable, "wall_set_post_labels": mutableStable,
	}
	seen := map[string]bool{}
	for _, tool := range list.Tools {
		want, ok := expected[tool.Name]
		a := tool.Annotations
		if !ok || a == nil || a.OpenWorldHint == nil || *a.OpenWorldHint || a.ReadOnlyHint != want.read || a.IdempotentHint != want.idempotent || (!want.read && (a.DestructiveHint == nil || *a.DestructiveHint != want.destructive)) {
			t.Fatalf("%s annotations %+v; want %+v", tool.Name, a, want)
		}
		seen[tool.Name] = true
	}
	if len(seen) != len(expected) {
		t.Fatal(seen)
	}
	rr, e := r.ListTools(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	for _, tool := range rr.Tools {
		if expected[tool.Name].needsWrite {
			t.Fatalf("read-only grant advertised %s", tool.Name)
		}
	}
	for name, h := range expected {
		if !h.needsWrite {
			continue
		}
		result, e := r.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if e == nil && (result == nil || !result.IsError) {
			t.Fatalf("read-only grant called %s", name)
		}
	}
}
