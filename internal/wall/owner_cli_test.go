package wall

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestOwnerCLIRestrictedTokenAndAppend(t *testing.T) {
	const base = "https://example.test"
	const user = "fixture"
	const pass = "synthetic-password-123"
	s, now := newStore(t)
	if err := s.BootstrapAccount(user, pass); err != nil {
		t.Fatal(err)
	}
	token, session, err := s.LoginAccount(user, pass)
	if err != nil {
		t.Fatal(err)
	}
	card, err := s.Put(owner, Put{Title: "CLI target", Status: "inbox", Tags: []string{"pilot:cli"}})
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := s.Put(owner, Put{Title: "Unselected card", Status: "inbox"})
	if err != nil {
		t.Fatal(err)
	}
	_, agentToken := agent(t, s, "Fixture agent", "pilot:cli")
	before, err := s.Get(owner, card.ID, 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewApp(s, Config{BaseURL: base, CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	h := a.Handler()
	req := func(method, path, bearer, content string, body io.Reader, browser bool, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, base+path, body)
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		if content != "" {
			r.Header.Set("Content-Type", content)
		}
		if browser {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	fields := url.Values{"csrf": {session.CSRF}, "name": {"Desktop CLI"}, "scope": {"card"}, "card_id": {card.ID}, "days": {"90"}, "current": {pass}}
	issue := func() *httptest.ResponseRecorder {
		a.nextLogin = time.Time{}
		return req("POST", "/account/cli-tokens", "", "application/x-www-form-urlencoded", strings.NewReader(fields.Encode()), true, base)
	}
	fields.Set("current", "wrong")
	if w := issue(); w.Code != 400 {
		t.Fatal("bad password accepted", w.Code)
	}
	fields.Set("current", pass)
	fields.Set("csrf", "wrong")
	if w := issue(); w.Code != 403 {
		t.Fatal("bad CSRF", w.Code)
	}
	fields.Set("csrf", session.CSRF)
	w := issue()
	if w.Code != 200 {
		t.Fatal("issue", w.Code, w.Body)
	}
	raw := w.Body.String()
	start := strings.Index(raw, cliTokenPrefix)
	if start < 0 {
		t.Fatal("token not displayed")
	}
	cli := raw[start : start+len(cliTokenPrefix)+64]
	if _, err = s.Authenticate(cli); err == nil {
		t.Fatal("CLI authenticated as agent")
	}
	if _, _, err = a.authenticateMCP(cli); err == nil {
		t.Fatal("CLI authenticated MCP")
	}
	grant, err := s.authenticateCLI(cli)
	if err != nil || grant.CardID != card.ID {
		t.Fatal(grant, err)
	}
	var stored string
	if err = s.db.QueryRow("SELECT token_hash FROM owner_cli_tokens WHERE id=?", grant.ID).Scan(&stored); err != nil || stored != hash(cli) || stored == cli {
		t.Fatal("token hash", err)
	}
	if w = req("GET", "/settings/account", "", "", nil, true, ""); w.Code != 200 || strings.Contains(w.Body.String(), cli) {
		t.Fatal("token reappeared", w.Code)
	}
	if w = req("GET", "/api/v1/cli/identity", agentToken, "", nil, false, ""); w.Code != 401 {
		t.Fatal("agent token accepted", w.Code)
	}
	if w = req("GET", "/api/v1/cli/identity", "", "", nil, true, ""); w.Code != 401 {
		t.Fatal("browser cookie accepted", w.Code)
	}
	if w = req("GET", "/api/v1/cli/identity", cli, "", nil, false, "https://other.test"); w.Code != 401 {
		t.Fatal("foreign browser origin accepted", w.Code)
	}
	if w = req("GET", "/api/v1/cli/identity", cli, "", nil, false, ""); w.Code != 200 || strings.Contains(w.Body.String(), cli) {
		t.Fatal("identity disclosed credential", w.Code)
	}
	if w = req("GET", "/mcp", cli, "", nil, false, ""); w.Code != 401 {
		t.Fatal("MCP accepted CLI", w.Code)
	}
	post := func(target, body, data, event, extra, bearer string) *httptest.ResponseRecorder {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		_ = m.WriteField("body", body)
		_ = m.WriteField("event_id", event)
		if extra != "" {
			_ = m.WriteField(extra, "done")
		}
		if data != "" {
			f, _ := m.CreateFormFile("files", "proof.log")
			_, _ = io.WriteString(f, data)
		}
		_ = m.Close()
		return req("POST", "/api/v1/cli/cards/"+target+"/posts", bearer, m.FormDataContentType(), &b, false, "")
	}
	if w = post(foreign.ID, "no", "", "foreign-event", "", cli); w.Code != 403 {
		t.Fatal("restricted access", w.Code)
	}
	if w = post(card.ID, "no", "", "status-event", "status", cli); w.Code != 400 {
		t.Fatal("status injection", w.Code)
	}
	if w = post(card.ID, "no", "", "", "", cli); w.Code != 400 {
		t.Fatal("missing idempotency key", w.Code)
	}
	w = post(card.ID, "Owner script proof", "file bytes", "event-one", "", cli)
	if w.Code != 201 {
		t.Fatal("append", w.Code, w.Body)
	}
	var result cliAppendResult
	if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.ID <= 0 || len(result.Attachments) != 1 || result.Replayed {
		t.Fatal(result, err)
	}
	w = post(card.ID, "Owner script proof", "file bytes", "event-one", "", cli)
	var replay cliAppendResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &replay) != nil || replay.ID != result.ID || !replay.Replayed || replay.Attachments[0].ID != result.Attachments[0].ID {
		t.Fatal("replay", w.Code, replay)
	}
	if w = post(card.ID, "Owner script proof", "changed bytes", "event-one", "", cli); w.Code != 409 {
		t.Fatal("mismatch replay", w.Code)
	}
	thread, err := s.Get(owner, card.ID, 0, 20)
	if err != nil || len(thread.Posts) != 1 || thread.Posts[0].Actor != owner.ID || !thread.Posts[0].ViaCLI || thread.Posts[0].Kind != CommentInformation || thread.Card.Status != before.Card.Status || thread.Card.NextActor != before.Card.NextActor {
		t.Fatal("attribution/routing", thread, err)
	}
	ref, bytes, err := s.attachmentRange(owner, attachmentReadArgs{ID: result.Attachments[0].ID})
	if err != nil || ref.Name != "proof.log" || string(bytes) != "file bytes" {
		t.Fatal("attachment mismatch", ref, err)
	}
	var source string
	if err = s.db.QueryRow("SELECT token_id FROM owner_cli_posts WHERE post_id=?", result.ID).Scan(&source); err != nil || source != grant.ID {
		t.Fatal("provenance", err)
	}
	if w = req("POST", "/api/v1/cli/revoke", cli, "", nil, false, ""); w.Code != 200 {
		t.Fatal("revoke", w.Code)
	}
	if w = post(card.ID, "Owner script proof", "file bytes", "event-one", "", cli); w.Code != 401 {
		t.Fatal("revoked credential replay", w.Code)
	}
	_, next, err := s.issueCLI(session, pass, "", "Another device", card.ID, false, 30, "append")
	if err != nil {
		t.Fatal(err)
	}
	if w = post(card.ID, "Owner script proof", "file bytes", "event-one", "", next); w.Code != 200 {
		t.Fatal("retry after renewed credentials", w.Code)
	}
	if err = s.db.QueryRow("SELECT token_id FROM owner_cli_posts WHERE post_id=?", result.ID).Scan(&source); err != nil || source != grant.ID {
		t.Fatal("replay altered provenance", err)
	}
	*now = now.Add(31 * 24 * time.Hour)
	if w = post(card.ID, "Owner script proof", "file bytes", "event-one", "", next); w.Code != 401 {
		t.Fatal("expired credential", w.Code)
	}
}

func TestCLITenantBoundaryAndExplicitAllScope(t *testing.T) {
	const pass = "synthetic-password-123"
	aStore, _ := newStore(t)
	bStore, _ := newStore(t)
	for name, s := range map[string]*Store{"first": aStore, "second": bStore} {
		if err := s.BootstrapAccount(name, pass); err != nil {
			t.Fatal(err)
		}
	}
	_, firstSession, err := aStore.LoginAccount("first", pass)
	if err != nil {
		t.Fatal(err)
	}
	_, secondSession, err := bStore.LoginAccount("second", pass)
	if err != nil {
		t.Fatal(err)
	}
	card, err := bStore.Put(owner, Put{Title: "Second tenant", Status: "inbox"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = aStore.issueCLI(firstSession, pass, "", "No scope", "", false, 30, "append"); err == nil {
		t.Fatal("implicit all scope")
	}
	_, firstCLI, err := aStore.issueCLI(firstSession, pass, "", "First device", "", true, 30, "append")
	if err != nil {
		t.Fatal(err)
	}
	grant, secondCLI, err := bStore.issueCLI(secondSession, pass, "", "Second device", card.ID, false, 30, "append")
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewApp(aStore, Config{BaseURL: "https://example.test", CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	b, err := NewApp(bStore, Config{BaseURL: "https://example.test", TenantID: id, CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	boundary, err := newTenantBoundary(a, map[string]*App{id: b})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct {
		token string
		app   *App
	}{{firstCLI, a}, {secondCLI, b}} {
		r := httptest.NewRequest("GET", "https://example.test/api/v1/cli/identity", nil)
		r.Header.Set("Authorization", "Bearer "+v.token)
		got, err := boundary.selectCLI(r)
		if err != nil || got != v.app {
			t.Fatal("tenant routing", got, err)
		}
	}
	if _, err = aStore.appendCLI(firstCLI, card.ID, "cross tenant", "cross-event", nil, DefaultAttachmentLimits()); err == nil {
		t.Fatal("cross tenant write")
	}
	if err = bStore.revokeCLI(secondSession, grant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = bStore.authenticateCLI(secondCLI); err == nil {
		t.Fatal("owner revocation failed")
	}
}
