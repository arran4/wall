package wall

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func syntheticPDF() []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R >>", "<< /Length 0 >>\nstream\nendstream"}
	offsets := []int{0}
	for i, o := range objects {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, o := range offsets[1:] {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return out.Bytes()
}

func TestMCPGeneralAttachmentRoundTrip(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-owner-password"); e != nil {
		t.Fatal(e)
	}
	p, token := agent(t, s, "fixture", "project:alpha")
	_, peerToken := agent(t, s, "peer", "project:alpha")
	_, otherToken := agent(t, s, "other", "project:beta")
	card := relationPut(t, s, "attachment example", "inbox", "project:alpha")
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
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
	client, peer, other := connect(token), connect(peerToken), connect(otherToken)
	pdf := largeSyntheticPDF()
	log := bytes.Repeat([]byte("synthetic log\n"), 90000)
	files := []map[string]any{{"name": "proof.pdf", "base64": base64.StdEncoding.EncodeToString(pdf)}, {"name": "build.log", "base64": base64.StdEncoding.EncodeToString(log)}}
	args := map[string]any{"id": card.ID, "body": "synthetic files", "event_id": "attachment-fixture-1", "files": files, "kind": "action", "done": true, "resolution_evidence": "Synthetic file readback verified"}
	appendPost := func() Post {
		t.Helper()
		result, e := client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_append_post", Arguments: args})
		if e != nil || result.IsError {
			t.Fatal(result, e)
		}
		b, e := json.Marshal(result.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		var post Post
		if e = json.Unmarshal(b, &post); e != nil {
			t.Fatal(e)
		}
		return post
	}
	post := appendPost()
	retry := appendPost()
	if !post.Done || post.CardStatus != "inbox" || retry.CardStatus != "inbox" || post.ID != retry.ID || len(post.Attachments) != 2 || post.Attachments[0].ID != retry.Attachments[0].ID {
		t.Fatal("retry duplicated files")
	}
	for i, ref := range post.Attachments {
		want := [][]byte{pdf, log}[i]
		if ref.MIME != "application/octet-stream" {
			t.Fatal(ref)
		}
		var got []byte
		for offset := int64(0); ; {
			result, e := client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_get_attachment", Arguments: map[string]any{"id": ref.ID, "offset_bytes": offset, "limit_bytes": MaxMCPFileBytes}})
			if e != nil || result.IsError {
				t.Fatal(result, e)
			}
			b, e := json.Marshal(result.StructuredContent)
			if e != nil {
				t.Fatal(e)
			}
			var chunk attachmentResult
			if e = json.Unmarshal(b, &chunk); e != nil {
				t.Fatal(e)
			}
			data, e := base64.StdEncoding.DecodeString(chunk.Base64)
			if e != nil {
				t.Fatal(e)
			}
			if chunk.NextOffset != offset+int64(len(data)) {
				t.Fatal(chunk.NextOffset, offset)
			}
			got = append(got, data...)
			offset = chunk.NextOffset
			if chunk.EOF {
				break
			}
		}
		if !bytes.Equal(got, want) {
			t.Fatal("byte mismatch", ref.Name)
		}
		result, e := other.CallTool(ctx, &mcp.CallToolParams{Name: "wall_get_attachment", Arguments: map[string]any{"id": ref.ID}})
		if e == nil && !result.IsError {
			t.Fatal("other scope read attachment")
		}
		request, _ := http.NewRequest(http.MethodGet, ref.URL, nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response, e := http.DefaultClient.Do(request)
		if e != nil {
			t.Fatal(e)
		}
		response.Body.Close()
		if response.StatusCode != 200 || response.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(response.Header.Get("Content-Disposition"), "attachment") {
			t.Fatal(response.Status, response.Header)
		}
	}
	args["body"] = "different input"
	args["files"] = []map[string]any{{"name": "proof.pdf", "base64": base64.StdEncoding.EncodeToString(syntheticPDF())}}
	if result, e := client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_append_post", Arguments: args}); e == nil && !result.IsError {
		t.Fatal("changed retry accepted")
	}
	args["body"] = "synthetic files"
	args["event_id"] = "attachment-private"
	args["agent_note"] = true
	delete(args, "kind")
	delete(args, "done")
	delete(args, "resolution_evidence")
	args["files"] = []map[string]any{{"name": "private.pdf", "base64": base64.StdEncoding.EncodeToString(syntheticPDF())}}
	private := appendPost()
	result, e := peer.CallTool(ctx, &mcp.CallToolParams{Name: "wall_get_attachment", Arguments: map[string]any{"id": private.Attachments[0].ID}})
	if e == nil && !result.IsError {
		t.Fatal("peer read private attachment")
	}
	if _, _, e = s.attachmentRange(p, attachmentReadArgs{ID: private.Attachments[0].ID, Offset: -1}); e == nil {
		t.Fatal("invalid range accepted")
	}
}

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
func TestMCPDirectAttachmentBounds(t *testing.T) {
	defaults := mcpDirectLimits(DefaultAttachmentLimits())
	if defaults.MaxFileBytes != 256<<20 || defaults.MaxTotalBytes != 512<<20 {
		t.Fatal(defaults)
	}
	l := DefaultAttachmentLimits()
	l.MaxFileBytes = 512 << 20
	l.MaxTotalBytes = 768 << 20
	capped := mcpDirectLimits(l)
	if capped.MaxFileBytes != 512<<20 || capped.MaxTotalBytes != 512<<20 {
		t.Fatal(capped)
	}
	invalid := DefaultAttachmentLimits()
	invalid.MaxFileBytes = 513 << 20
	invalid.MaxTotalBytes = 768 << 20
	if _, e := invalid.normalized(); e == nil {
		t.Fatal("accepted over-hard file limit")
	}
	invalid.MaxFileBytes = 512 << 20
	invalid.MaxTotalBytes = 2 << 30
	if _, e := invalid.normalized(); e != nil {
		t.Fatal("optional total quota must not be limited by direct transport", e)
	}
	if invalid.browserLimits().MaxTotalBytes != 768<<20 || mcpDirectLimits(invalid).MaxTotalBytes != 512<<20 {
		t.Fatal("transport bounds lost")
	}
	if mcpRequestLimit(defaults) < int64(base64.StdEncoding.EncodedLen(256<<20)) {
		t.Fatal("base64 request overhead too small")
	}
	if _, cleanup, e := spoolMCPFile("x", base64.StdEncoding.EncodeToString([]byte("1234")), 3); e == nil {
		cleanup()
		t.Fatal("oversize accepted")
	}
	file, cleanup, e := spoolMCPFile("x", base64.StdEncoding.EncodeToString([]byte("123")), 3)
	if e != nil {
		t.Fatal(e)
	}
	defer cleanup()
	if file.Size != 3 {
		t.Fatal(file.Size)
	}
}
