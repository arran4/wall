package wallclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAttachmentDownloadAtomicAndVerified(t *testing.T) {
	const card = "0123456789abcdef0123456789abcdef"
	const attachment = "abcdef0123456789abcdef0123456789"
	data := "fixture bytes"
	h := sha256.Sum256([]byte(data))
	digest := hex.EncodeToString(h[:])
	bad := false
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+fixtureToken {
			t.Error("wrong credential")
		}
		if r.URL.Path != "/api/v1/cli/cards/"+card+"/attachments/"+attachment {
			t.Error("wrong path")
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Wall-Content-SHA256", digest)
		if bad {
			w.Write([]byte("tampered"))
			return
		}
		w.Write([]byte(data))
	}))
	defer s.Close()
	c, e := New(s.URL, fixtureToken, nil)
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	output := filepath.Join(dir, "local.log")
	out, e := c.DownloadAttachment(context.Background(), card, attachment, output, digest)
	if e != nil || out.SHA256 != digest || out.Size != int64(len(data)) {
		t.Fatal(out, e)
	}
	b, e := os.ReadFile(output)
	if e != nil || string(b) != data {
		t.Fatal(string(b), e)
	}
	if _, e = c.DownloadAttachment(context.Background(), card, attachment, output, ""); e == nil {
		t.Fatal("overwrote existing")
	}
	symlink := filepath.Join(dir, "link")
	if e = os.Symlink(output, symlink); e != nil {
		t.Fatal(e)
	}
	if _, e = c.DownloadAttachment(context.Background(), card, attachment, symlink, ""); e == nil {
		t.Fatal("overwrote symlink")
	}
	bad = true
	other := filepath.Join(dir, "bad.log")
	if _, e = c.DownloadAttachment(context.Background(), card, attachment, other, ""); e == nil {
		t.Fatal("accepted tampered digest")
	}
	if _, e = os.Stat(other); !os.IsNotExist(e) {
		t.Fatal("bad output persisted", e)
	}
	names, _ := os.ReadDir(dir)
	for _, n := range names {
		if strings.HasPrefix(n.Name(), ".wall-download-") {
			t.Fatal("leaked temporary file")
		}
	}
	if _, e = c.DownloadAttachment(context.Background(), card, attachment, other, strings.Repeat("a", 64)); e == nil {
		t.Fatal("accepted wrong expected digest")
	}
	if _, e = c.DownloadAttachment(context.Background(), card, "../other", other, ""); e == nil {
		t.Fatal("accepted traversal")
	}
}
