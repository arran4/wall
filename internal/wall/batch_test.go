package wall

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPCardBatchAtomicScopedRetry(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	p, token := agent(t, s, "writer", "project:a")
	peer, peerToken := agent(t, s, "peer", "project:a")
	_, readerToken, e := s.AddAgent("reader", []string{"project:a"}, false)
	if e != nil {
		t.Fatal(e)
	}
	hidden := relationPut(t, s, "hidden", "inbox", "project:b")
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	connect := func(tok string) *mcp.ClientSession {
		t.Helper()
		c, e := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{tok}}, DisableStandaloneSSE: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	client, other, read := connect(token), connect(peerToken), connect(readerToken)
	call := func(c *mcp.ClientSession, b CardBatch) (CardBatchReceipt, error) {
		v, e := c.CallTool(ctx, &mcp.CallToolParams{Name: "wall_apply_card_batch", Arguments: b})
		if e != nil {
			return CardBatchReceipt{}, e
		}
		if v.IsError {
			return CardBatchReceipt{}, ErrInvalid
		}
		var result CardBatchReceipt
		raw, e := json.Marshal(v.StructuredContent)
		if e != nil {
			return result, e
		}
		e = json.Unmarshal(raw, &result)
		return result, e
	}
	must := func(c *mcp.ClientSession, b CardBatch) CardBatchReceipt {
		t.Helper()
		r, e := call(c, b)
		if e != nil {
			t.Fatal(e)
		}
		if len(r.Items) != len(b.Items) {
			t.Fatal(r)
		}
		return r
	}
	counts := func() [4]int {
		t.Helper()
		var n [4]int
		for i, table := range []string{"cards", "posts", "card_changes", "card_batch_receipts"} {
			if e = s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n[i]); e != nil {
				t.Fatal(e)
			}
		}
		return n
	}
	if _, e = s.db.Exec("CREATE TRIGGER fail_batch_post BEFORE INSERT ON posts WHEN NEW.body='forced failure' BEGIN SELECT RAISE(ABORT,'forced'); END;"); e != nil {
		t.Fatal(e)
	}
	create := func(event, id, title string) CardBatchItem {
		return CardBatchItem{EventID: event, Namespace: "project:a", ExternalID: id, Create: &BatchCreate{NextActor: NextOwner, Title: title, InitialPost: "Context for " + title, InitialKind: CommentInformation, Tags: []string{"project:a"}}}
	}
	first := create("first", "a", "First")
	first.Posts = []BatchPost{{Body: "Private checkpoint", AgentNote: true, Kind: CommentInformation}}
	fail := create("fail", "bad", "Fail")
	fail.Posts = []BatchPost{{Body: "forced failure", AgentNote: false}}
	second := create("second", "b", "Second")
	second.Update = &BatchUpdate{ExpectedRevision: 1, Title: ptrComment("Explicit new title")}
	mixed := CardBatch{Items: []CardBatchItem{first, fail, second, {EventID: "denied", CardID: hidden.ID, Posts: []BatchPost{{Body: "Denied", AgentNote: false}}}}}
	r := must(client, mixed)
	if r.Items[0].Status != "applied" || len(r.Items[0].Posts) != 2 || r.Items[1].Status != "error" || r.Items[1].CardID != "" || r.Items[1].ErrorCode != "internal" || r.Items[2].Status != "applied" || r.Items[2].Revision != 2 || r.Items[3].ErrorCode != "not_found" || r.Items[3].CardID != "" {
		t.Fatal(r)
	}
	one := r.Items[0]
	if one.CardURL != base+"/cards/"+one.CardID || one.Posts[0].URL != base+postURL(one.CardID, one.Posts[0].ID) {
		t.Fatal(one)
	}
	local, e := s.Get(p, one.CardID, 0, 10)
	if e != nil || len(local.Posts) != 2 || !local.Posts[1].Private {
		t.Fatal(local, e)
	}
	peerView, e := s.Get(peer, one.CardID, 0, 10)
	if e != nil || len(peerView.Posts) != 1 || peerView.Posts[0].Private {
		t.Fatal(peerView, e)
	}
	var failed int
	if e = s.db.QueryRow("SELECT COUNT(*) FROM cards WHERE external_id='bad'").Scan(&failed); e != nil || failed != 0 {
		t.Fatal(failed, e)
	}
	before := counts()
	replay := must(client, mixed)
	if replay.Items[0].Status != "replayed" || replay.Items[0].CardID != one.CardID || replay.Items[2].Status != "replayed" || replay.Items[0].Posts[1].ID != one.Posts[1].ID || counts() != before {
		t.Fatal(replay, before, counts())
	}
	changed := first
	changed.Create = &BatchCreate{NextActor: NextOwner, Title: "Changed", InitialPost: "Changed", Tags: []string{"project:a"}}
	if x := must(client, CardBatch{Items: []CardBatchItem{changed}}).Items[0]; x.ErrorCode != "conflict" || x.CardID != "" {
		t.Fatal(x)
	}
	existing := create("new-event-existing", "a", "Should not overwrite")
	x := must(client, CardBatch{Items: []CardBatchItem{existing}}).Items[0]
	if x.Status != "unchanged" || x.CardID != one.CardID || len(x.Posts) != 0 {
		t.Fatal(x)
	}
	local, e = s.Get(p, one.CardID, 0, 10)
	if e != nil || local.Card.Title != "First" || len(local.Posts) != 2 {
		t.Fatal(local, e)
	}
	// Ordered repeated targets use the revisions resulting from earlier
	// committed items; a stale later item is rejected independently.
	ordered := CardBatch{Items: []CardBatchItem{
		{EventID: "edit1", CardID: one.CardID, Update: &BatchUpdate{ExpectedRevision: local.Card.Revision, Title: ptrComment("One updated")}},
		{EventID: "edit2", Namespace: "project:a", ExternalID: "a", Update: &BatchUpdate{ExpectedRevision: local.Card.Revision + 1, Title: ptrComment("Two updated")}, Posts: []BatchPost{{Body: "Public evidence", AgentNote: false, Kind: CommentInformation}}},
		{EventID: "stale", CardID: one.CardID, Update: &BatchUpdate{ExpectedRevision: local.Card.Revision, Title: ptrComment("Never")}, Posts: []BatchPost{{Body: "Never", AgentNote: false}}},
		{EventID: "rollback-update", CardID: one.CardID, Update: &BatchUpdate{ExpectedRevision: local.Card.Revision + 2, Title: ptrComment("Rolled back")}, Posts: []BatchPost{{Body: "forced failure", AgentNote: false}}},
	}}
	r = must(client, ordered)
	if r.Items[0].Status != "applied" || r.Items[1].Status != "applied" || r.Items[2].ErrorCode != "conflict" || r.Items[3].ErrorCode != "internal" {
		t.Fatal(r)
	}
	local, e = s.Get(p, one.CardID, 0, 10)
	if e != nil || local.Card.Title != "Two updated" || len(local.Posts) != 3 || local.Posts[2].Body != "Public evidence" {
		t.Fatal(local, e)
	}
	// Read-only tools are not available, even a fully valid mutation.
	before = counts()
	if _, e = call(read, CardBatch{Items: []CardBatchItem{create("reader-create", "reader", "Reader")}}); e == nil || counts() != before {
		t.Fatal("read-only write", e)
	}
	if x := must(other, CardBatch{Items: []CardBatchItem{{EventID: "first", CardID: one.CardID, Posts: []BatchPost{{Body: "Peer own receipt", AgentNote: false}}}}}).Items[0]; x.Status != "applied" || len(x.Posts) != 1 {
		t.Fatal(x)
	}
	// Missing explicit privacy or first body is not a valid typed request.
	before = counts()
	for _, raw := range []map[string]any{
		{"items": []any{map[string]any{"event_id": "missing-privacy", "id": one.CardID, "posts": []any{map[string]any{"body": "Missing explicit privacy"}}}}},
		{"items": []any{map[string]any{"event_id": "missing-initial", "namespace": "project:a", "external_id": "missing", "create": map[string]any{"title": "No body", "tags": []string{"project:a"}}}}},
	} {
		result, e := client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_apply_card_batch", Arguments: raw})
		if e == nil && (result == nil || !result.IsError) {
			t.Fatal("missing required field accepted", result)
		}
	}
	if counts() != before {
		t.Fatal("bad schema mutated")
	}
	// Invalid envelopes reject before the first change.
	before = counts()
	oversized := CardBatch{}
	for i := 0; i < 21; i++ {
		oversized.Items = append(oversized.Items, create("too-many"+strings.Repeat("x", i), "n", "N"))
	}
	for _, b := range []CardBatch{{}, oversized, {Items: []CardBatchItem{first, first}}} {
		if _, e = call(client, b); e == nil {
			t.Fatal("invalid envelope accepted")
		}
	}
	huge := create("huge", "huge", "Huge")
	huge.Posts = []BatchPost{{Body: strings.Repeat("x", maxBatchBytes), AgentNote: false}}
	if _, e = call(client, CardBatch{Items: []CardBatchItem{huge}}); e == nil || counts() != before {
		t.Fatal("oversize accepted", e)
	}
	// Recheck a remembered receipt after the principal's grants change.
	if e = s.UpdateAgent(p.ID, p.Name, []string{"project:b"}, true, 1); e != nil {
		t.Fatal(e)
	}
	denied := must(client, CardBatch{Items: []CardBatchItem{first}}).Items[0]
	if denied.ErrorCode != "not_found" || denied.CardID != "" || denied.CardURL != "" || len(denied.Posts) != 0 {
		t.Fatal(denied)
	}
	if counts() != before {
		t.Fatal("revoked scope created mutation")
	}
}

func TestCardBatchConcurrentReplay(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "writer", "project:a")
	b := CardBatch{Items: []CardBatchItem{{EventID: "same", Namespace: "project:a", ExternalID: "one", Create: &BatchCreate{NextActor: NextOwner, Title: "One", InitialPost: "One action", Tags: []string{"project:a"}}, Posts: []BatchPost{{Body: "Follow-up", AgentNote: false}}}}}
	result := make([]CardBatchReceipt, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range result {
		wg.Add(1)
		go func(i int) { defer wg.Done(); result[i], errs[i] = s.ApplyCardBatch(p, b) }(i)
	}
	wg.Wait()
	a, z := result[0].Items[0], result[1].Items[0]
	if errs[0] != nil || errs[1] != nil || a.CardID == "" || a.CardID != z.CardID || a.Status == z.Status || len(a.Posts) != 2 || len(z.Posts) != 2 || a.Posts[1].ID != z.Posts[1].ID {
		t.Fatal(result, errs)
	}
	thread, e := s.Get(p, a.CardID, 0, 10)
	if e != nil || len(thread.Posts) != 2 {
		t.Fatal(thread, e)
	}
}
