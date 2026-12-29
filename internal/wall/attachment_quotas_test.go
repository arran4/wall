package wall

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestOptionalAttachmentQuotasBrowserAndMCP(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-owner-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-owner-password")
	if e != nil {
		t.Fatal(e)
	}
	_, writer := agent(t, s, "writer", "project:alpha")
	_, other := agent(t, s, "outside", "project:beta")
	card := relationPut(t, s, "many files", "inbox", "project:alpha")
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	defer server.Close()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for k, v := range map[string]string{"csrf": session.CSRF, "body": "many browser files"} {
		if e := form.WriteField(k, v); e != nil {
			t.Fatal(e)
		}
	}
	var uploads []map[string]string
	for i := 0; i < 13; i++ {
		name, data := fmt.Sprintf("fixture-%02d.log", i), []byte(fmt.Sprintf("bytes %d", i))
		f, e := form.CreateFormFile("attachment", name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write(data); e != nil {
			t.Fatal(e)
		}
		uploads = append(uploads, map[string]string{"name": name, "base64": base64.StdEncoding.EncodeToString(data)})
	}
	if e = form.Close(); e != nil {
		t.Fatal(e)
	}
	req := httptest.NewRequest("POST", base+"/cards/"+card.ID+"/posts", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Origin", base)
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	thread, e := s.Get(owner, card.ID, 0, 10)
	if e != nil || len(thread.Posts[len(thread.Posts)-1].Attachments) != 13 {
		t.Fatal(thread, e)
	}
	ctx := context.Background()
	connect := func(tok string) *mcp.ClientSession {
		c, e := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{tok}}, DisableStandaloneSSE: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	client, peer := connect(writer), connect(other)
	call := func(c *mcp.ClientSession, name string, args map[string]any, dst any) {
		t.Helper()
		r, e := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || r.IsError {
			t.Fatal(name, r, e)
		}
		b, e := json.Marshal(r.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(b, dst); e != nil {
			t.Fatal(e)
		}
	}
	args := map[string]any{"id": card.ID, "event_id": "many-direct", "body": "many MCP files", "files": uploads}
	var post, replay Post
	call(client, "wall_append_post", args, &post)
	call(client, "wall_append_post", args, &replay)
	if len(post.Attachments) != 13 || post.ID != replay.ID {
		t.Fatal(post, replay)
	}
	var ids []string
	for i, v := range uploads {
		data, _ := base64.StdEncoding.DecodeString(v["base64"])
		digest := sha256.Sum256(data)
		var stage, progress stageStatus
		call(client, "wall_begin_attachment", map[string]any{"card_id": card.ID, "event_id": fmt.Sprintf("many-stage-%d", i), "name": v["name"], "size_bytes": len(data), "sha256": hex.EncodeToString(digest[:])}, &stage)
		call(client, "wall_upload_attachment_chunk", map[string]any{"upload_id": stage.ID, "offset_bytes": 0, "base64": v["base64"]}, &progress)
		if progress.Received != int64(len(data)) {
			t.Fatal(progress)
		}
		ids = append(ids, stage.ID)
	}
	args = map[string]any{"id": card.ID, "event_id": "many-staged", "body": "many staged files", "upload_ids": ids}
	call(client, "wall_append_post", args, &post)
	call(client, "wall_append_post", args, &replay)
	if len(post.Attachments) != 13 || post.ID != replay.ID {
		t.Fatal(post, replay)
	}
	for i, a := range post.Attachments {
		var result attachmentResult
		call(client, "wall_get_attachment", map[string]any{"id": a.ID}, &result)
		if result.Base64 != uploads[i]["base64"] || !result.EOF {
			t.Fatal(result)
		}
		r, e := peer.CallTool(ctx, &mcp.CallToolParams{Name: "wall_get_attachment", Arguments: map[string]any{"id": a.ID}})
		if e == nil && !r.IsError {
			t.Fatal("outside scope read")
		}
	}
}

func TestStagingReservationCapacityIndependentOfOptionalQuota(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "writer", "project:alpha")
	card := relationPut(t, s, "capacity", "inbox", "project:alpha")
	l := DefaultAttachmentLimits()
	// Reserve 3 x 256 MiB without allocating those bytes. This previously
	// failed at 512 MiB aggregate; actual storage remains chunk bounded.
	for i := 0; i < 3; i++ {
		v := stageBeginArgs{CardID: card.ID, EventID: fmt.Sprint(i), Name: "large.log", Size: 256 << 20, SHA256: fmt.Sprintf("%064x", i+1)}
		r, e := s.beginStage(p, v, l)
		if e != nil || r.Received != 0 {
			t.Fatal(r, e)
		}
		if r.Size != 256<<20 {
			t.Fatal(r)
		}
	}
	l.MaxStagedBytes = 3 * (256 << 20)
	if _, e := s.beginStage(p, stageBeginArgs{CardID: card.ID, EventID: "over-cap", Name: "one.log", Size: 1, SHA256: fmt.Sprintf("%064x", 1)}, l); !errors.Is(e, errAttachmentLimit) {
		t.Fatal(e)
	}
	// Explicit per-comment limits are not instance-wide reservation limits.
	// Finalization must enforce both limits atomically, without consuming data.
	l = DefaultAttachmentLimits()
	l.MaxFileBytes = 2
	l.MaxTotalBytes = 3
	l.MaxFiles = 2
	var ids []string
	for i := 0; i < 3; i++ {
		data := []byte("xy")
		h := sha256.Sum256(data)
		v, e := s.beginStage(p, stageBeginArgs{CardID: card.ID, EventID: fmt.Sprintf("small-%d", i), Name: "small.log", Size: 2, SHA256: hex.EncodeToString(h[:])}, l)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = s.uploadStage(p, v.ID, 0, data); e != nil {
			t.Fatal(e)
		}
		ids = append(ids, v.ID)
	}
	meta := PostMetadata{}
	for i, set := range [][]string{ids, ids[:2]} {
		if _, e := s.appendEventMetadataFiles(p, card.ID, "limit test", false, nil, nil, fmt.Sprintf("reject-%d", i), set, l, meta); e == nil {
			t.Fatal("quota ignored")
		}
	}
	for _, id := range ids {
		if v, e := s.stageStatus(p, id); e != nil || v.Received != 2 {
			t.Fatal(v, e)
		}
	}
	if _, e := s.appendEventMetadataFiles(p, card.ID, "limit test", false, nil, nil, "accepted", ids[:1], l, meta); e != nil {
		t.Fatal(e)
	}
}
