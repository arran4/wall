package wall

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	wallDB "github.com/arran4/wall/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func evidenceFile(name string, data []byte) FileInput {
	hash := sha256.Sum256(data)
	return FileInput{Name: name, Size: int64(len(data)), SHA256: hex.EncodeToString(hash[:]), Reader: bytes.NewReader(data)}
}
func evidencePNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if e := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); e != nil {
		t.Fatal(e)
	}
	return buf.Bytes()
}

func TestCardEvidenceScopeIndexAndReference(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "author", "project:evidence")
	peer, _ := agent(t, s, "peer", "project:evidence")
	outsider, _ := agent(t, s, "outside", "project:other")
	card := relationPut(t, s, "Evidence card", "inbox", "project:evidence")
	// Existing comment attachments, including a legacy raster and a private
	// agent note, retain their exact post identity and bytes.
	public, e := s.AppendEvent(p, card.ID, "public original", false, []ImageInput{{Name: "public.png", Data: evidencePNG(t)}}, "public-image")
	if e != nil {
		t.Fatal(e)
	}
	private, e := s.AppendEvent(p, card.ID, "author only", true, []ImageInput{{Name: "private-only.png", Data: evidencePNG(t)}}, "private-image")
	if e != nil {
		t.Fatal(e)
	}
	before, e := s.Get(peer, card.ID, 0, 20)
	if e != nil {
		t.Fatal(e)
	}
	pdf := syntheticPDF()
	pngData := evidencePNG(t)
	files := []FileInput{evidenceFile("direct.pdf", pdf), evidenceFile("direct.png", pngData)}
	if _, e = s.AddCardEvidence(outsider, card.ID, "outside", files, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrNotFound) {
		t.Fatal("out of scope write", e)
	}
	out, e := s.AddCardEvidence(p, card.ID, "direct", files, nil, DefaultAttachmentLimits())
	if e != nil || len(out.Attachments) != 2 {
		t.Fatal(out, e)
	}
	replay, e := s.AddCardEvidence(p, card.ID, "direct", files, nil, DefaultAttachmentLimits())
	if e != nil || replay.Attachments[0].ID != out.Attachments[0].ID {
		t.Fatal("retry duplicated", replay, e)
	}
	if _, e = s.AddCardEvidence(p, card.ID, "direct", []FileInput{evidenceFile("different.log", []byte("other"))}, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrConflict) {
		t.Fatal("changed retry", e)
	}
	after, e := s.Get(peer, card.ID, 0, 20)
	if e != nil || len(after.Posts) != len(before.Posts) || after.Posts[0].ID != public.ID || after.Posts[0].Body != "public original" || after.Card.Status != before.Card.Status || after.Card.Unread != before.Card.Unread || after.Card.NextActor != before.Card.NextActor || after.Reference.Revision != before.Reference.Revision {
		t.Fatal(after, e)
	}
	for _, tc := range []struct {
		principal Principal
		count     int
	}{{p, 4}, {peer, 3}, {owner, 4}} {
		page, e := s.ListCardEvidence(tc.principal, CardEvidenceFilter{ID: card.ID})
		if e != nil || len(page.Evidence) != tc.count {
			t.Fatal(tc, page, e)
		}
		for _, item := range page.Evidence {
			if item.ID == public.Images[0].ID && item.PostURL != postURL(card.ID, public.ID) {
				t.Fatal(item)
			}
			if item.ID == out.Attachments[0].ID && item.PostID != 0 {
				t.Fatal(item)
			}
		}
	}
	page, e := s.ListCardEvidence(peer, CardEvidenceFilter{ID: card.ID, Search: "PDF", Limit: 1})
	if e != nil || len(page.Evidence) != 1 || page.Evidence[0].ID != out.Attachments[0].ID {
		t.Fatal(page, e)
	}
	page, e = s.ListCardEvidence(peer, CardEvidenceFilter{ID: card.ID, Limit: 1})
	if e != nil || page.NextOffset == nil || *page.NextOffset != 1 {
		t.Fatal(page, e)
	}
	if _, e = s.ListCardEvidence(outsider, CardEvidenceFilter{ID: card.ID}); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		principal Principal
		word      string
		count     int
	}{{p, "private-only.png", 1}, {peer, "private-only.png", 0}, {peer, "direct.pdf", 1}, {outsider, "direct.pdf", 0}, {peer, "application/octet-stream", 1}} {
		found, e := s.List(tc.principal, Filter{Status: "all", Search: tc.word})
		if e != nil || len(found.Cards) != tc.count {
			t.Fatal(tc, found, e)
		}
	}
	if _, _, e = s.attachmentRange(peer, attachmentReadArgs{ID: private.Images[0].ID}); !errors.Is(e, ErrNotFound) {
		t.Fatal("private attachment range", e)
	}
	if _, _, e = s.attachmentRange(outsider, attachmentReadArgs{ID: out.Attachments[0].ID}); !errors.Is(e, ErrNotFound) {
		t.Fatal("direct outside range", e)
	}
	_, data, e := s.attachmentRange(peer, attachmentReadArgs{ID: out.Attachments[0].ID})
	if e != nil || !bytes.Equal(data, pdf) {
		t.Fatal("direct download", e)
	}
	_, data, e = s.Image(peer, out.Attachments[1].ID)
	if e != nil || !bytes.Equal(data, pngData) {
		t.Fatal("direct raster", e)
	}
	ref, e := s.referenceEvidence(owner, card.ID, "![direct](attachment:direct.png) ![public](attachment:public.png) ![private](attachment:private-only.png)")
	if e != nil {
		t.Fatal(e)
	}
	html := string(renderPostMarkdown(ref, "http://localhost", externalLinksExisting).HTML)
	if !strings.Contains(html, out.Attachments[1].URL) || !strings.Contains(html, public.Images[0].URL) || strings.Contains(html, private.Images[0].URL) {
		t.Fatal(html)
	}
	// No blob copies for indexing, viewing or referencing old attachments.
	var count int
	if e = s.db.QueryRow("SELECT count(*) FROM attachments").Scan(&count); e != nil || count != 4 {
		t.Fatal(count, e)
	}
	if e = s.Revoke(p.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.AddCardEvidence(p, card.ID, "direct", files, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrNotFound) {
		t.Fatal("revoked receipt replay", e)
	}
}

func TestCardEvidenceStagedMCPAndTenantBoundary(t *testing.T) {
	s1, _ := newStore(t)
	s2, _ := newStore(t)
	for i, s := range []*Store{s1, s2} {
		if e := s.BootstrapAccount([]string{"alice", "bob"}[i], "synthetic-password-123"); e != nil {
			t.Fatal(e)
		}
	}
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	key := strings.Repeat("d", 32)
	a1, e := NewApp(s1, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	a2, e := NewApp(s2, Config{BaseURL: base, TenantID: key})
	if e != nil {
		t.Fatal(e)
	}
	boundary, e := newTenantBoundary(a1, map[string]*App{key: a2})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/t/") {
			boundary.serveProtocol(w, r)
			return
		}
		a1.Handler().ServeHTTP(w, r)
	})
	server.Start()
	defer server.Close()
	card := relationPut(t, s1, "Direct evidence", "inbox", "project:evidence")
	otherCard := relationPut(t, s2, "Other evidence", "inbox", "project:evidence")
	_, tok := agent(t, s1, "same", "project:evidence")
	_, otherTok := agent(t, s2, "same", "project:evidence")
	_, peerTok := agent(t, s1, "peer", "project:evidence")
	_, readerTok, e := s1.AddAgent("reader", []string{"project:evidence"}, false)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	connect := func(path, token string) *mcp.ClientSession {
		c, e := mcp.NewClient(&mcp.Implementation{Name: "evidence-test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + path, HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	client := connect("/mcp", tok)
	peer := connect("/mcp", peerTok)
	reader := connect("/mcp", readerTok)
	other := connect("/t/"+key+"/mcp", otherTok)
	call := func(c *mcp.ClientSession, name string, args map[string]any, dst any) {
		t.Helper()
		r, e := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || r.IsError {
			t.Fatal(name, r, e)
		}
		data, e := json.Marshal(r.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(data, dst); e != nil {
			t.Fatal(e)
		}
	}
	reject := func(c *mcp.ClientSession, name string, args map[string]any) {
		t.Helper()
		r, e := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e == nil && !r.IsError {
			t.Fatal("accepted", name)
		}
	}
	pdf := syntheticPDF()
	var direct CardEvidenceReceipt
	call(client, "wall_add_card_evidence", map[string]any{"id": card.ID, "event_id": "direct", "files": []map[string]string{{"name": "sample.pdf", "base64": base64.StdEncoding.EncodeToString(pdf)}}}, &direct)
	log := bytes.Repeat([]byte("chunked evidence\n"), 100000)
	sum := sha256.Sum256(log)
	var stage stageStatus
	call(client, "wall_begin_attachment", map[string]any{"card_id": card.ID, "event_id": "stage", "name": "staged.log", "size_bytes": len(log), "sha256": hex.EncodeToString(sum[:])}, &stage)
	for offset := 0; offset < len(log); {
		n := min(attachmentChunkBytes, len(log)-offset)
		call(client, "wall_upload_attachment_chunk", map[string]any{"upload_id": stage.ID, "offset_bytes": offset, "base64": base64.StdEncoding.EncodeToString(log[offset : offset+n])}, &stage)
		offset += n
	}
	args := map[string]any{"id": card.ID, "event_id": "finalize", "upload_ids": []string{stage.ID}}
	reject(peer, "wall_add_card_evidence", args)
	var receipt, retry CardEvidenceReceipt
	call(client, "wall_add_card_evidence", args, &receipt)
	call(client, "wall_add_card_evidence", args, &retry)
	if receipt.Attachments[0].ID != retry.Attachments[0].ID {
		t.Fatal("duplicate finalize")
	}
	var rangeResult attachmentResult
	call(reader, "wall_get_attachment", map[string]any{"id": receipt.Attachments[0].ID}, &rangeResult)
	data, e := base64.StdEncoding.DecodeString(rangeResult.Base64)
	if e != nil || !bytes.Equal(data, log) {
		t.Fatal("chunk hash mismatch", e)
	}
	var indexed CardEvidencePage
	call(reader, "wall_list_card_evidence", map[string]any{"id": card.ID}, &indexed)
	if len(indexed.Evidence) != 2 {
		t.Fatal(indexed)
	}
	for _, tool := range []string{"wall_add_card_evidence", "wall_list_card_evidence"} {
		bad := map[string]any{"id": card.ID}
		if tool == "wall_add_card_evidence" {
			bad["event_id"] = "cross"
			bad["files"] = []map[string]string{{"name": "wrong.txt", "base64": "YQ=="}}
		}
		reject(other, tool, bad)
	}
	reject(other, "wall_get_attachment", map[string]any{"id": receipt.Attachments[0].ID})
	reject(reader, "wall_add_card_evidence", map[string]any{"id": card.ID, "event_id": "readonly", "files": []map[string]string{{"name": "wrong.txt", "base64": "YQ=="}}})
	reject(client, "wall_list_card_evidence", map[string]any{"id": otherCard.ID})
	tools, e := reader.ListTools(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "wall_add_card_evidence" {
			t.Fatal("read-only discovery exposed writes")
		}
	}
	thread, e := s1.Get(owner, card.ID, 0, 20)
	if e != nil || len(thread.Posts) != 0 {
		t.Fatal("dummy post", thread, e)
	}
}

func TestCardEvidenceMigrationKeepsOldChunks(t *testing.T) {
	files, e := wallDB.Migrations()
	if e != nil {
		t.Fatal(e)
	}
	entries, e := fs.ReadDir(files, ".")
	if e != nil {
		t.Fatal(e)
	}
	older := fstest.MapFS{}
	for _, entry := range entries {
		if entry.IsDir() || entry.Name() >= "00028_" {
			continue
		}
		d, e := fs.ReadFile(files, entry.Name())
		if e != nil {
			t.Fatal(e)
		}
		older[entry.Name()] = &fstest.MapFile{Data: d}
	}
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	if e = migrateStoreWith(db, older); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO cards(id,title,status,namespace,external_id,created,updated) VALUES('old','Card','inbox','','',1,1); INSERT INTO posts(id,card_id,actor,author,body,private,created) VALUES(42,'old','owner','Owner','existing',0,1); INSERT INTO attachments(id,post_id,name,mime,size,legacy_image) VALUES('old-file',42,'old.log','application/octet-stream',3,0),('old-image',42,'old.png','image/png',3,1); INSERT INTO attachment_chunks VALUES('old-file',0,x'010203'),('old-image',0,x'040506'); INSERT INTO mutation_receipts(actor,card_id,operation,event_id,digest,response) VALUES('owner','old','card_reference','old','hash',x'07')`); e != nil {
		t.Fatal(e)
	}
	if e = migrateStoreWith(db, files); e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		id   string
		want []byte
	}{{"old-file", []byte{1, 2, 3}}, {"old-image", []byte{4, 5, 6}}} {
		var got []byte
		var pid int64
		var cardID sql.NullString
		if e = db.QueryRow("SELECT a.post_id,a.card_id,c.data FROM attachments a JOIN attachment_chunks c ON c.attachment_id=a.id WHERE a.id=?", tc.id).Scan(&pid, &cardID, &got); e != nil || pid != 42 || cardID.Valid || !bytes.Equal(got, tc.want) {
			t.Fatal(tc, pid, cardID, got, e)
		}
	}
	var receipt []byte
	if e = db.QueryRow("SELECT response FROM mutation_receipts WHERE event_id='old'").Scan(&receipt); e != nil || !bytes.Equal(receipt, []byte{7}) {
		t.Fatal(receipt, e)
	}
	var on int
	if e = db.QueryRow("PRAGMA foreign_keys").Scan(&on); e != nil || on != 1 {
		t.Fatal("FK not restored", on, e)
	}
	if _, e = db.Exec("INSERT INTO attachments(id,post_id,card_id,name,mime,size,actor,author,created) VALUES('bad',42,'old','bad','application/octet-stream',1,'owner','Owner',1)"); e == nil {
		t.Fatal("double-target accepted")
	}
	if e = migrateStoreWith(db, files); e != nil {
		t.Fatal(e)
	}
	if e = migrateStoreWith(db, older); e == nil {
		t.Fatal("downgrade accepted")
	}
}
