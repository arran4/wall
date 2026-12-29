package wall

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/arran4/wall/internal/reconcile"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type ambiguousAppend struct {
	reconcile.WallBackend
	lose bool
}

func (a *ambiguousAppend) AppendShared(ctx context.Context, card, event string, p reconcile.PostContent) (reconcile.PostContent, error) {
	receipt, err := a.WallBackend.AppendShared(ctx, card, event, p)
	if err == nil && a.lose {
		a.lose = false
		return reconcile.PostContent{}, errors.New("synthetic lost response")
	}
	return receipt, err
}

func TestParallelReconciliationMCPPilot(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	connect := func(name string) (*Store, Principal, reconcile.WallBackend) {
		t.Helper()
		s, _ := newStore(t)
		if err := s.Bootstrap("synthetic-fixture-password"); err != nil {
			t.Fatal(err)
		}
		p, token := agent(t, s, name, "project:pilot")
		srv := httptest.NewUnstartedServer(nil)
		base := "http://" + srv.Listener.Addr().String()
		app, err := NewApp(s, Config{BaseURL: base})
		if err != nil {
			t.Fatal(err)
		}
		srv.Config.Handler = app.Handler()
		srv.Start()
		t.Cleanup(srv.Close)
		session, err := mcp.NewClient(&mcp.Implementation{Name: name, Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { session.Close() })
		return s, p, reconcile.WallBackend{Session: session}
	}
	ls, lp, left := connect("left")
	rs, rp, right := connect("right")
	tags := []string{"project:pilot"}
	l, err := left.Create(ctx, tags[0], "external-1", "Fixture", "inbox", "Left initial", tags)
	if err != nil {
		t.Fatal(err)
	}
	r, err := right.Create(ctx, tags[0], "wall-1", "Fixture", "inbox", "Right initial", tags)
	if err != nil {
		t.Fatal(err)
	}
	again, err := right.Create(ctx, tags[0], "wall-1", "ignored", "inbox", "must not duplicate", tags)
	if err != nil || again.ID != r.ID {
		t.Fatal(again, err)
	}
	for _, v := range []struct {
		s  *Store
		p  Principal
		id string
	}{{ls, lp, l.ID}, {rs, rp, r.ID}} {
		card := relationGet(t, v.s, v.id)
		if _, err = v.s.SetAssignment(owner, v.id, card.Revision, &CardAssignment{AgentID: v.p.ID, Tag: tags[0]}, false); err != nil {
			t.Fatal(err)
		}
	}
	l, err = left.Get(ctx, l.ID)
	if err != nil {
		t.Fatal(err)
	}
	r, err = right.Get(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "private")
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	store := reconcile.FileStore{Path: filepath.Join(dir, "checkpoint.json")}
	flaky := &ambiguousAppend{WallBackend: right, lose: true}
	engine := reconcile.New(left, flaky, store)
	if err = engine.Bind(ctx, "pair", l.ID, r.ID, []string{"title", "status", "defer_until_ms"}); err != nil {
		t.Fatal(err)
	}
	l, err = left.Apply(ctx, reconcile.Operation{ID: l.ID, ExpectedRevision: l.Revision, EventID: "pilot-meta", Patch: reconcile.Fields{"title": "Updated left", "defer_until_ms": "1893628800000"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = engine.Reconcile(ctx, "pair"); err != nil {
		t.Fatal(err)
	}
	r, err = right.Get(ctx, r.ID)
	if err != nil || r.Fields["title"] != "Updated left" || r.Fields["defer_until_ms"] != "1893628800000" {
		t.Fatal(r, err)
	}
	appendPost := func(b reconcile.WallBackend, card, body, event string, private bool, files bool) Post {
		t.Helper()
		args := map[string]any{"id": card, "body": body, "event_id": event, "agent_note": private}
		if files {
			args["files"] = []map[string]string{{"name": "selected.txt", "base64": base64.StdEncoding.EncodeToString([]byte("selected bytes"))}, {"name": "not-shared.txt", "base64": base64.StdEncoding.EncodeToString([]byte("unselected bytes"))}}
		}
		result, err := b.Session.CallTool(ctx, &mcp.CallToolParams{Name: "wall_append_post", Arguments: args})
		if err != nil || result.IsError {
			t.Fatal(result, err)
		}
		raw, _ := json.Marshal(result.StructuredContent)
		var p Post
		if err = json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	private := appendPost(left, l.ID, "private fixture never exported", "private", true, false)
	if err = engine.SharePost(ctx, "pair", reconcile.Left, strconv.FormatInt(private.ID, 10), nil); err == nil {
		t.Fatal("private post selected")
	}
	p := appendPost(left, l.ID, "Shared left", "left-post", false, true)
	pid := strconv.FormatInt(p.ID, 10)
	if err = engine.SharePost(ctx, "pair", reconcile.Left, pid, []string{p.Attachments[0].ID}); err != nil {
		t.Fatal(err)
	}
	if got, err := engine.ReconcileThreads(ctx, "pair", true); err != nil || got.Pending != 1 {
		t.Fatal(got, err)
	}
	if err = engine.PauseThreads("pair", true); err != nil {
		t.Fatal(err)
	}
	if got, err := engine.ReconcileThreads(ctx, "pair", false); err != nil || !got.Paused {
		t.Fatal(got, err)
	}
	if err = engine.PauseThreads("pair", false); err != nil {
		t.Fatal(err)
	}
	if _, err = engine.ReconcileThreads(ctx, "pair", false); err == nil {
		t.Fatal("expected lost response")
	}
	engine = reconcile.New(left, right, store)
	if got, err := engine.ReconcileThreads(ctx, "pair", false); err != nil || got.Copied != 1 {
		t.Fatal(got, err)
	}
	rt, err := rs.Get(rp, r.ID, 0, 20)
	if err != nil || len(rt.Posts) != 2 {
		t.Fatal(rt, err)
	}
	mirror := rt.Posts[1]
	if mirror.Body != "Shared left" || len(mirror.Attachments) != 1 || mirror.Attachments[0].Name != "selected.txt" {
		t.Fatal(mirror)
	}
	if err = engine.SharePost(ctx, "pair", reconcile.Right, strconv.FormatInt(mirror.ID, 10), nil); !errors.Is(err, reconcile.ErrConflict) {
		t.Fatal("echo allowed", err)
	}
	reverse := appendPost(right, r.ID, "Shared right", "right-post", false, true)
	if err = engine.SharePost(ctx, "pair", reconcile.Right, strconv.FormatInt(reverse.ID, 10), []string{reverse.Attachments[0].ID}); err != nil {
		t.Fatal(err)
	}
	if got, err := engine.ReconcileThreads(ctx, "pair", false); err != nil || got.Copied != 2 || got.LastSuccessMS <= 0 || got.Blocked != "" {
		t.Fatal(got, err)
	}
	lt, err := ls.Get(lp, l.ID, 0, 20)
	if err != nil || len(lt.Posts) != 4 || lt.Posts[3].Body != "Shared right" {
		t.Fatal(lt, err)
	}
	raw, err := os.ReadFile(store.Path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private fixture", "unselected bytes", "not-shared.txt", "selected bytes"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("leaked checkpoint content")
		}
	}
	// A stale guarded write must not overwrite a current revision. Independent
	l, err = left.Get(ctx, l.ID)
	if err != nil {
		t.Fatal(err)
	}
	r, err = right.Get(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = left.Apply(ctx, reconcile.Operation{ID: l.ID, ExpectedRevision: l.Revision, EventID: "left-conflict", Patch: reconcile.Fields{"title": "Left divergent"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = right.Apply(ctx, reconcile.Operation{ID: r.ID, ExpectedRevision: r.Revision, EventID: "right-conflict", Patch: reconcile.Fields{"title": "Right divergent"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = left.Apply(ctx, reconcile.Operation{ID: l.ID, ExpectedRevision: l.Revision, EventID: "stale", Patch: reconcile.Fields{"title": "stale overwrite"}}); !errors.Is(err, reconcile.ErrConflict) {
		t.Fatal("stale guard", err)
	}
	got, err := engine.Reconcile(ctx, "pair")
	if err != nil || len(got.Conflicts) != 1 {
		t.Fatal(got, err)
	}
	pending := appendPost(left, l.ID, "revocation fixture", "revocation", false, false)
	if err = engine.SharePost(ctx, "pair", reconcile.Left, strconv.FormatInt(pending.ID, 10), nil); err != nil {
		t.Fatal(err)
	}
	if err = rs.Revoke(rp.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = engine.ReconcileThreads(ctx, "pair", false); err == nil {
		t.Fatal("write after revoked scope")
	}
	if got, err := engine.ThreadStatus("pair"); err != nil || got.Pending != 1 || got.Blocked == "" || got.LastSuccessMS <= 0 {
		t.Fatal(got, err)
	}
}
