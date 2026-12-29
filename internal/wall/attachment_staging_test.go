package wall

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func largeSyntheticPDF() []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R >>"}
	for i, o := range objects {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	offsets = append(offsets, out.Len())
	padding := bytes.Repeat([]byte("% synthetic PDF padding\n"), 1331000)
	fmt.Fprintf(&out, "4 0 obj\n<< /Length %d >>\nstream\n", len(padding))
	out.Write(padding)
	out.WriteString("endstream\nendobj\n")
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, o := range offsets[1:] {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return out.Bytes()
}
func TestMCPResumableLargeAttachment(t *testing.T) {
	s, now := newStore(t)
	if e := s.Bootstrap("synthetic-owner-password"); e != nil {
		t.Fatal(e)
	}
	p, token := agent(t, s, "fixture", "project:alpha")
	_, peerToken := agent(t, s, "peer", "project:alpha")
	card := relationPut(t, s, "large PDF example", "inbox", "project:alpha")
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	connect := func(tok string) *mcp.ClientSession {
		t.Helper()
		client := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
		session, e := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{tok}}, DisableStandaloneSSE: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { session.Close() })
		return session
	}
	client, peer := connect(token), connect(peerToken)
	call := func(c *mcp.ClientSession, name string, args map[string]any, dst any) {
		t.Helper()
		r, e := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || r.IsError {
			t.Fatalf("%s failed: %v %v", name, e, r)
		}
		b, e := json.Marshal(r.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(b, dst); e != nil {
			t.Fatal(e)
		}
	}
	reject := func(c *mcp.ClientSession, name string, args map[string]any) {
		t.Helper()
		r, e := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e == nil && !r.IsError {
			t.Fatalf("%s unexpectedly accepted", name)
		}
	}
	pdf := largeSyntheticPDF()
	if len(pdf) < 29<<20 || len(pdf) > 34<<20 {
		t.Fatal("fixture not large enough", len(pdf))
	}
	digest := sha256.Sum256(pdf)
	begin := map[string]any{"card_id": card.ID, "event_id": "large-fixture", "name": "proof.pdf", "size_bytes": len(pdf), "sha256": hex.EncodeToString(digest[:])}
	var stage, again stageStatus
	call(client, "wall_begin_attachment", begin, &stage)
	call(client, "wall_begin_attachment", begin, &again)
	if stage.ID != again.ID {
		t.Fatal("begin not idempotent")
	}
	reject(peer, "wall_attachment_upload_status", map[string]any{"upload_id": stage.ID})
	for offset := 0; offset < len(pdf); {
		n := min(MaxMCPFileBytes, len(pdf)-offset)
		chunk := map[string]any{"upload_id": stage.ID, "offset_bytes": offset, "base64": base64.StdEncoding.EncodeToString(pdf[offset : offset+n])}
		call(client, "wall_upload_attachment_chunk", chunk, &again)
		if again.Received != int64(offset+n) {
			t.Fatal(again.Received, offset+n)
		}
		if offset == 0 {
			call(client, "wall_upload_attachment_chunk", chunk, &again)
			if again.Received != int64(n) {
				t.Fatal("retry advanced")
			}
			reject(peer, "wall_upload_attachment_chunk", chunk)
			var progress stageStatus
			call(client, "wall_attachment_upload_status", map[string]any{"upload_id": stage.ID}, &progress)
			if progress.Received != again.Received {
				t.Fatal("resume wrong offset")
			}
		}
		offset += n
	}
	args := map[string]any{"id": card.ID, "event_id": "large-append", "upload_ids": []string{stage.ID}, "body": "large PDF"}
	var post, replay Post
	call(client, "wall_append_post", args, &post)
	call(client, "wall_append_post", args, &replay)
	if post.ID != replay.ID || len(post.Attachments) != 1 || post.Attachments[0].ID != replay.Attachments[0].ID {
		t.Fatal("finalize retry duplicated")
	}
	reject(client, "wall_attachment_upload_status", map[string]any{"upload_id": stage.ID})
	h := sha256.New()
	var count int64
	for offset := int64(0); ; {
		var data attachmentResult
		call(client, "wall_get_attachment", map[string]any{"id": post.Attachments[0].ID, "offset_bytes": offset}, &data)
		b, e := base64.StdEncoding.DecodeString(data.Base64)
		if e != nil {
			t.Fatal(e)
		}
		h.Write(b)
		count += int64(len(b))
		offset = data.NextOffset
		if data.EOF {
			break
		}
	}
	if count != int64(len(pdf)) || !bytes.Equal(h.Sum(nil), digest[:]) {
		t.Fatal("full PDF did not round trip")
	}
	// A checksum mismatch leaves no visible post or partial attachment. Abort
	// the retained staging row explicitly; expired reservations are pruned.
	bad := stageBeginArgs{CardID: card.ID, EventID: "bad-checksum", Name: "log.txt", Size: 3, SHA256: hex.EncodeToString(digest[:])}
	broken, e := s.beginStage(p, bad, app.cfg.Attachments)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.uploadStage(p, broken.ID, 0, []byte("bad")); e != nil {
		t.Fatal(e)
	}
	reject(client, "wall_append_post", map[string]any{"id": card.ID, "event_id": "bad-append", "upload_ids": []string{broken.ID}})
	if e = s.abortStage(p, broken.ID); e != nil {
		t.Fatal(e)
	}
	bad.EventID = "expired"
	expired, e := s.beginStage(p, bad, app.cfg.Attachments)
	if e != nil {
		t.Fatal(e)
	}
	*now = now.Add(25 * time.Hour)
	if _, e = s.stageStatus(p, expired.ID); e == nil {
		t.Fatal("expired reservation retained")
	}
}
