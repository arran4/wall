package wall

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOwnerCLIAttachmentReadScope(t *testing.T) {
	s, now := newStore(t)
	const password = "synthetic-password-123"
	if e := s.BootstrapAccount("fixture", password); e != nil {
		t.Fatal(e)
	}
	_, session, e := s.LoginAccount("fixture", password)
	if e != nil {
		t.Fatal(e)
	}
	c, e := s.Put(owner, Put{Title: "allowed", Status: "inbox"})
	if e != nil {
		t.Fatal(e)
	}
	other, e := s.Put(owner, Put{Title: "other", Status: "inbox"})
	if e != nil {
		t.Fatal(e)
	}
	issue := func(card, perm string) string {
		_, tok, e := s.issueCLI(session, password, "", "Fixture", card, false, 30, perm)
		if e != nil {
			t.Fatal(e)
		}
		return tok
	}
	old := issue(c.ID, "") // legacy form stays append only
	read := issue(c.ID, "read")
	both := issue(c.ID, "append_read")
	foreign := issue(other.ID, "append_read")
	data := []byte("a real attachment")
	h := sha256.Sum256(data)
	add := func(tok, card, event string) string {
		out, e := s.appendCLI(tok, card, "proof", event, []FileInput{{Name: "proof.txt", Size: int64(len(data)), SHA256: hex.EncodeToString(h[:]), Reader: bytes.NewReader(data)}}, DefaultAttachmentLimits())
		if e != nil {
			t.Fatal(e)
		}
		return out.Attachments[0].ID
	}
	aid := add(both, c.ID, "event-one")
	fid := add(foreign, other.ID, "event-two")
	if _, e := s.appendCLI(read, c.ID, "denied", "read-token", nil, DefaultAttachmentLimits()); e != ErrScope {
		t.Fatalf("read can append: %v", e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	handler := app.Handler()
	get := func(tok, path string, origin bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "https://example.test"+path, nil)
		if tok != "" {
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		if origin {
			r.Header.Set("Origin", "https://example.test")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	list := "/api/v1/cli/cards/" + c.ID + "/attachments"
	if got := get(old, list, false).Code; got != 403 {
		t.Fatal("old token widened", got)
	}
	if got := get(read, list, true).Code; got != 401 {
		t.Fatal("browser origin accepted", got)
	}
	w := get(read, list, false)
	var page CardEvidencePage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Evidence) != 1 || page.Evidence[0].ID != aid {
		t.Fatal(w.Code, w.Body.String())
	}
	w = get(read, list+"/"+aid, false)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), data) || w.Header().Get("X-Wall-Content-SHA256") != hex.EncodeToString(h[:]) || w.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatal(w.Code, w.Body.String(), w.Header())
	}
	if got := get(read, list+"/"+fid, false).Code; got != 404 {
		t.Fatal("cross-card attachment", got)
	}
	if got := get(read, "/api/v1/cli/cards/"+other.ID+"/attachments/"+fid, false).Code; got != 403 {
		t.Fatal("cross-card token", got)
	}
	if got := get(old, list+"/"+aid, false).Code; got != 403 {
		t.Fatal("old token download", got)
	}
	if e = s.revokeCLISelf(read); e != nil {
		t.Fatal(e)
	}
	if got := get(read, list, false).Code; got != 401 {
		t.Fatal("revoked", got)
	}
	if _, e = s.listCLIAttachments(read, CardEvidenceFilter{ID: c.ID}); e != ErrScope {
		t.Fatal("revocation not rechecked", e)
	}
	*now = now.Add(31 * 24 * time.Hour)
	if got := get(both, list, false).Code; got != 401 {
		t.Fatal("expired", got)
	}
	if got := get(both, list+"/"+aid, false).Code; got != 401 {
		t.Fatal("expired download", got)
	}
}
func TestCLIDeviceAttachmentPermission(t *testing.T) {
	s, _ := newStore(t)
	const pass = "synthetic-password-123"
	if e := s.BootstrapAccount("fixture", pass); e != nil {
		t.Fatal(e)
	}
	_, sess, e := s.LoginAccount("fixture", pass)
	if e != nil {
		t.Fatal(e)
	}
	c, e := s.Put(owner, Put{Title: "target", Status: "inbox"})
	if e != nil {
		t.Fatal(e)
	}
	for _, permission := range []string{"", "read", "append_read"} {
		code, v, _, e := s.beginCLIDevice()
		if e != nil {
			t.Fatal(e)
		}
		if e = s.consentCLIDevice(sess, code, "approve", pass, "", "Fixture", c.ID, "card", 30, permission); e != nil {
			t.Fatal(e)
		}
		tok, state, e := s.exchangeCLIDevice(v)
		if e != nil || state != "approved" {
			t.Fatal(state, e)
		}
		grant, e := s.authenticateCLI(tok)
		if e != nil {
			t.Fatal(e)
		}
		if grant.Permission != cliPermission(permission) || grant.canRead() != (permission != "") || grant.canAppend() != (permission != "read") {
			t.Fatal(grant)
		}
	}
}
