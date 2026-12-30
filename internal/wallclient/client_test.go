package wallclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixtureToken = tokenPrefix + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestCredentialStorage(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "wall")
	first := Credential{Origin: "https://wall.example.test", TenantID: strings.Repeat("a", 32), Account: "owner", Token: fixtureToken}
	second := Credential{Origin: first.Origin, TenantID: strings.Repeat("b", 32), Account: "another", Token: tokenPrefix + strings.Repeat("b", 64)}
	for _, c := range []Credential{first, second} {
		if e := Save(dir, c); e != nil {
			t.Fatal(e)
		}
	}
	i, e := os.Stat(dir)
	if e != nil || i.Mode().Perm() != 0700 {
		t.Fatal(i, e)
	}
	i, e = os.Stat(filepath.Join(dir, filename(first)))
	if e != nil || i.Mode().Perm() != 0600 {
		t.Fatal(i, e)
	}
	if got, e := Load(dir, first.Origin, "owner"); e != nil || got != first {
		t.Fatal("load correct host/account", e)
	}
	if _, e = Load(dir, first.Origin, ""); e == nil {
		t.Fatal("ambiguous account silently chosen")
	}
	if _, e = Load(dir, "https://other.test", "owner"); e == nil {
		t.Fatal("cross-origin credential")
	}
	if e = Remove(dir, second); e != nil {
		t.Fatal(e)
	}
	if got, e := Load(dir, first.Origin, ""); e != nil || got != first {
		t.Fatal("remaining login", e)
	}
	path := filepath.Join(dir, filename(first))
	if e = os.Chmod(path, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e = Load(dir, first.Origin, "owner"); e == nil {
		t.Fatal("insecure credential mode accepted")
	}
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	outside := filepath.Join(t.TempDir(), "other")
	if e = os.WriteFile(outside, []byte("other data"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(outside, path); e != nil {
		t.Fatal(e)
	}
	if e = Save(dir, first); e == nil {
		t.Fatal("symlink credential replaced")
	}
	if _, e = Load(dir, first.Origin, "owner"); e == nil {
		t.Fatal("symlink credential read")
	}
	if b, e := os.ReadFile(outside); e != nil || string(b) != "other data" {
		t.Fatal("external file changed")
	}
}

func TestClientPostFilesAndOriginGuard(t *testing.T) {
	card := strings.Repeat("c", 32)
	var base string
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+fixtureToken {
			t.Error("missing scoped token")
		}
		switch r.URL.Path {
		case "/api/v1/cli/identity":
			_ = json.NewEncoder(w).Encode(map[string]any{"origin": base, "account": "owner", "scope": []string{"post:append"}, "credential": map[string]string{"id": "fixture"}})
		case "/api/v1/cli/cards/" + card + "/posts":
			calls++
			if e := r.ParseMultipartForm(1024); e != nil {
				t.Error(e)
				w.WriteHeader(400)
				return
			}
			defer r.MultipartForm.RemoveAll()
			if r.FormValue("body") != "script output" || r.FormValue("event_id") != "fixture-event" {
				t.Error("body/event")
			}
			files := r.MultipartForm.File["files"]
			if len(files) != 2 {
				t.Error("file count", len(files))
				w.WriteHeader(400)
				return
			}
			for i, expected := range []string{"file one", "file two"} {
				f, e := files[i].Open()
				if e != nil {
					t.Error(e)
					return
				}
				b, e := io.ReadAll(f)
				f.Close()
				if e != nil || string(b) != expected {
					t.Error("file bytes", e)
				}
			}
			if calls == 1 {
				w.WriteHeader(201)
			}
			_ = json.NewEncoder(w).Encode(PostResult{ID: 7, CardURL: base + "/cards/" + card, PostURL: base + "/cards/" + card + "?after=6#post-7", Replayed: calls > 1})
		case "/api/v1/cli/revoke":
			_ = json.NewEncoder(w).Encode(map[string]bool{"revoked": true})
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	base = server.URL
	c, e := New(base, fixtureToken, nil)
	if e != nil {
		t.Fatal(e)
	}
	if id, e := c.Identity(context.Background()); e != nil || id.Account != "owner" {
		t.Fatal("identity", e)
	}
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "one.log"), filepath.Join(dir, "two.log")}
	for i, v := range []string{"file one", "file two"} {
		if e = os.WriteFile(paths[i], []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	for i := 0; i < 2; i++ {
		out, e := c.Append(context.Background(), base+"/cards/"+card+"?after=2", "script output", "fixture-event", paths)
		if e != nil || out.ID != 7 || out.Replayed != (i > 0) {
			t.Fatal("append/replay", e)
		}
	}
	if _, e = c.Append(context.Background(), "https://evil.test/cards/"+card, "script output", "fixture-event", paths); e == nil || calls != 2 {
		t.Fatal("cross-origin card reference")
	}
	if _, e = c.Append(context.Background(), card, "script output", "", paths); e == nil || calls != 2 {
		t.Fatal("missing event sent")
	}
	if e = c.Revoke(context.Background()); e != nil {
		t.Fatal(e)
	}
}

func TestNoBearerForwardingOrUnsafeOrigin(t *testing.T) {
	var referred int
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		referred++
		t.Error("credential-bearing redirect followed")
	}))
	defer dest.Close()
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, dest.URL, 307) }))
	defer src.Close()
	c, e := New(src.URL, fixtureToken, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = c.Identity(context.Background()); e == nil || referred != 0 {
		t.Fatal("redirect followed")
	}
	for _, v := range []string{"http://example.test", "https://owner@example.test", "https://example.test/mcp", "https://example.test?token=secret", "https://example.test/#frag"} {
		if _, e = Origin(v); e == nil {
			t.Fatal("unsafe origin accepted")
		}
	}
}
