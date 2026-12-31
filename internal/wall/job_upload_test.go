package wall

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	wallDB "github.com/arran4/wall/internal/db"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestJobUploadMCPAndHTTP(t *testing.T) {
	const base = "https://example.test"
	s, now := newStore(t)
	if err := s.BootstrapAccount("job-owner", "synthetic-password-123"); err != nil {
		t.Fatal(err)
	}
	cookie, session, err := s.LoginAccount("job-owner", "synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	p, agentToken := agent(t, s, "Job issuer", "project:jobs")
	other, _ := agent(t, s, "Other issuer", "project:jobs")
	card, err := s.Put(owner, Put{Title: "Job target", Status: "inbox", Tags: []string{"project:jobs"}})
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := s.Put(owner, Put{Title: "Forbidden", Status: "inbox", Tags: []string{"project:other"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Append(owner, card.ID, "Existing owner message", false, nil); err != nil {
		t.Fatal(err)
	}
	before, err := s.Get(owner, card.ID, 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(s, Config{BaseURL: base, CookieSecure: true, Attachments: AttachmentLimits{MaxFileBytes: 20, MaxTotalBytes: 20, MaxFiles: 1}})
	if err != nil {
		t.Fatal(err)
	}
	h := app.Handler()
	server := httptest.NewServer(h)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	mc := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cl, err := mc.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{agentToken}}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	call := func(name string, in any, out any, ok bool) {
		t.Helper()
		r, e := cl.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: in})
		if !ok {
			if e == nil && r != nil && !r.IsError {
				t.Fatal("unexpected tool success", name)
			}
			return
		}
		if e != nil || r.IsError {
			t.Fatal(name, "failed", e)
		}
		raw, e := json.Marshal(r.StructuredContent)
		if e != nil || json.Unmarshal(raw, out) != nil {
			t.Fatal("invalid tool receipt", name)
		}
	}
	var g JobUploadGrant
	call("wall_issue_job_upload", JobUploadInput{CardID: foreign.ID, JobID: "no"}, &g, false)
	in := JobUploadInput{CardID: card.ID, JobID: "deployment.1"}
	call("wall_issue_job_upload", in, &g, true)
	if g.Actor != p.ID || g.CardID != card.ID || g.Expires-g.Created != jobUploadLifetime.Milliseconds() || g.ExpiresUTC != now.Add(48*time.Hour).UTC().Format(time.RFC3339Nano) {
		t.Fatal("wrong grant metadata")
	}
	u, err := url.Parse(g.UploadURL)
	if err != nil || u.Scheme != "https" || u.Host != "example.test" || u.Path != "/api/v1/job-results/"+g.ID || u.RawQuery != "" || !strings.HasPrefix(u.Fragment, jobUploadPrefix) {
		t.Fatal("wrong capability URL")
	}
	secret := u.Fragment
	var stored string
	if e := s.db.QueryRow("SELECT token_hash FROM job_upload_grants WHERE id=?", g.ID).Scan(&stored); e != nil || stored != hash(secret) || stored == secret {
		t.Fatal("secret not hashed")
	}
	call("wall_issue_job_upload", in, &JobUploadGrant{}, false)
	var list struct{ Grants []JobUploadGrant }
	call("wall_list_job_uploads", map[string]string{"card_id": card.ID}, &list, true)
	if len(list.Grants) != 1 || list.Grants[0].UploadURL != "" || list.Grants[0].ID != g.ID {
		t.Fatal("grant listing leaked token or lost ID")
	}
	if _, err := s.authenticateCLI(secret); err == nil {
		t.Fatal("job token accepted as owner CLI")
	}
	if _, _, err := app.authenticateMCP(secret); err == nil {
		t.Fatal("job token accepted as MCP")
	}
	post := func(path, token, body, file, extra, origin string, withCookie bool) *httptest.ResponseRecorder {
		t.Helper()
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		_ = m.WriteField("body", body)
		if extra != "" {
			_ = m.WriteField(extra, "done")
		}
		if file != "" {
			f, _ := m.CreateFormFile("files", "proof.log")
			_, _ = f.Write([]byte(file))
		}
		_ = m.Close()
		r := httptest.NewRequest("POST", base+path, &b)
		r.Header.Set("Content-Type", m.FormDataContentType())
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if withCookie {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, bad := range []struct {
		path, token, origin string
		cookie              bool
	}{
		{u.Path, agentToken, "", false}, {u.Path, "", "", true}, {u.Path, secret, base, false}, {u.Path + "?token=" + secret, "", "", false},
		{"/api/v1/job-results/" + strings.Repeat("f", 32), secret, "", false},
	} {
		if w := post(bad.path, bad.token, "bad", "", "", bad.origin, bad.cookie); w.Code != 401 {
			t.Fatal("unauthorized upload accepted", w.Code)
		}
	}
	if w := post(u.Path, secret, "oversize", strings.Repeat("a", 21), "", "", false); w.Code != 413 {
		t.Fatal("configured attachment quota ignored", w.Code)
	}
	if w := post(u.Path, secret, "bad", "", "status", "", false); w.Code != 400 {
		t.Fatal("workflow injection accepted", w.Code)
	}
	if w := post(u.Path, secret, "", "", "", "", false); w.Code != 400 {
		t.Fatal("empty result accepted", w.Code)
	}
	if err = s.revokeJobUpload(other, Session{}, JobUploadSelector{CardID: card.ID, ID: g.ID}); err == nil {
		t.Fatal("other agent revoked grant")
	}
	w := post(u.Path, secret, "Completed locally", "exact result bytes", "", "", false)
	var receipt JobUploadResult
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &receipt) != nil || receipt.ID <= 0 || receipt.GrantID != g.ID || receipt.JobID != g.JobID || receipt.Replayed || len(receipt.Attachments) != 1 {
		t.Fatal("invalid result receipt", w.Code)
	}
	w = post(u.Path, secret, "Completed locally", "exact result bytes", "", "", false)
	var replay JobUploadResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &replay) != nil || replay.ID != receipt.ID || !replay.Replayed || replay.Attachments[0].ID != receipt.Attachments[0].ID {
		t.Fatal("replay added another result", w.Code)
	}
	if w = post(u.Path, secret, "Completed locally", "different bytes", "", "", false); w.Code != 409 {
		t.Fatal("changed result replay", w.Code)
	}
	thread, err := s.Get(owner, card.ID, 0, 20)
	if err != nil || len(thread.Posts) != 2 {
		t.Fatal("wrong post count", err)
	}
	result := thread.Posts[1]
	if result.Actor != p.ID || result.ViaCLI || result.Kind != CommentInformation || result.Done || result.JobUploadID != g.ID || result.ScriptJobID != g.JobID || !strings.Contains(result.Body, "Unverified script result") || thread.Card.Status != before.Card.Status || thread.Card.NextActor != before.Card.NextActor || thread.Card.Revision != before.Card.Revision {
		t.Fatal("job provenance or workflow changed")
	}
	var readRows int
	if err = s.db.QueryRow("SELECT count(*) FROM reads WHERE card_id=? AND actor=?", card.ID, p.ID).Scan(&readRows); err != nil || readRows != 0 {
		t.Fatal("job falsely acknowledged issuer reads", err)
	}
	r := httptest.NewRequest("GET", receipt.Attachments[0].URL, nil)
	r.Header.Set("Authorization", "Bearer "+agentToken)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != "exact result bytes" {
		t.Fatal("authorized download mismatch", w.Code)
	}
	r = httptest.NewRequest("GET", receipt.Attachments[0].URL, nil)
	r.Header.Set("Authorization", "Bearer "+secret)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatal("job upload token could read data", w.Code)
	}
	call("wall_list_job_uploads", map[string]string{"card_id": card.ID}, &list, true)
	if len(list.Grants) != 1 || list.Grants[0].PostID != receipt.ID || list.Grants[0].UploadURL != "" {
		t.Fatal("missing immutable post receipt")
	}
	// Owner receives explicit revoke control; no URL secret is rendered.
	r = httptest.NewRequest("GET", base+"/settings/account", nil)
	r.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), g.JobID) || strings.Contains(w.Body.String(), secret) {
		t.Fatal("unsafe owner grant listing", w.Code)
	}
	form := url.Values{"csrf": {session.CSRF}, "id": {g.ID}}
	r = httptest.NewRequest("POST", base+"/account/job-uploads/revoke", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", base)
	r.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 303 {
		t.Fatal("owner revocation failed", w.Code)
	}
	if w = post(u.Path, secret, "Completed locally", "exact result bytes", "", "", false); w.Code != 401 {
		t.Fatal("revoked replay accepted", w.Code)
	}
	in.Replace = true
	call("wall_issue_job_upload", in, &JobUploadGrant{}, false) // committed result can't be replaced
}

func TestJobUploadExpiryAndCurrentScope(t *testing.T) {
	s, now := newStore(t)
	p, _ := agent(t, s, "Scoped issuer", "project:test")
	card, err := s.Put(owner, Put{Title: "Job", Status: "inbox", Tags: []string{"project:test"}})
	if err != nil {
		t.Fatal(err)
	}
	in := JobUploadInput{CardID: card.ID, JobID: "job"}
	g, token, err := s.issueJobUpload(p, in)
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(48*time.Hour - time.Millisecond)
	if _, err = s.authenticateJobUpload(g.ID, token); err != nil {
		t.Fatal("not yet expired", err)
	}
	*now = now.Add(time.Millisecond)
	if _, err = s.authenticateJobUpload(g.ID, token); err == nil {
		t.Fatal("accepted exact expiry")
	}
	if _, err = s.submitJobUpload(g.ID, token, "too late", nil, AttachmentLimits{}); err == nil {
		t.Fatal("commit accepted exact expiry")
	}
	if _, _, err = s.issueJobUpload(p, in); err == nil {
		t.Fatal("implicit replacement")
	}
	in.Replace = true
	g2, token2, err := s.issueJobUpload(p, in)
	if err != nil || g2.ID != g.ID || token == token2 || g2.Expires-g2.Created != jobUploadLifetime.Milliseconds() {
		t.Fatal("explicit replacement failed", err)
	}
	if _, err = s.authenticateJobUpload(g.ID, token); err == nil {
		t.Fatal("rotated token retained access")
	}
	agents, err := s.Agents()
	if err != nil || len(agents) != 1 {
		t.Fatal(err)
	}
	if err = s.UpdateAgent(p.ID, p.Name, []string{"project:test"}, false, agents[0].Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = s.authenticateJobUpload(g.ID, token2); err == nil {
		t.Fatal("read-only issuer retained job write")
	}
	if _, err = s.submitJobUpload(g.ID, token2, "downgraded", nil, AttachmentLimits{}); err == nil {
		t.Fatal("downgraded commit accepted")
	}
	agents, err = s.Agents()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.UpdateAgent(p.ID, p.Name, []string{"project:test"}, true, agents[0].Revision); err != nil {
		t.Fatal(err)
	}
	tags := []string{"different:scope"}
	if _, err = s.Update(owner, Update{ID: card.ID, Tags: &tags}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.authenticateJobUpload(g.ID, token2); err == nil {
		t.Fatal("lost card access retained job write")
	}
	if err = s.Revoke(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.submitJobUpload(g.ID, token2, "revoked", nil, AttachmentLimits{}); err == nil {
		t.Fatal("revoked commit accepted")
	}
}

func TestJobUploadTenantBoundary(t *testing.T) {
	s1, _ := newStore(t)
	s2, _ := newStore(t)
	for idx, s := range []*Store{s1, s2} {
		if err := s.BootstrapAccount([]string{"tenant-one", "tenant-two"}[idx], "synthetic-password-123"); err != nil {
			t.Fatal(err)
		}
	}
	a1, err := NewApp(s1, Config{BaseURL: "https://example.test", CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("a", 32)
	a2, err := NewApp(s2, Config{BaseURL: "https://example.test", TenantID: key, CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	b, err := newTenantBoundary(a1, map[string]*App{key: a2})
	if err != nil {
		t.Fatal(err)
	}
	p, _ := agent(t, s2, "Issuer", "project:job")
	c, err := s2.Put(owner, Put{Title: "Second", Status: "inbox", Tags: []string{"project:job"}})
	if err != nil {
		t.Fatal(err)
	}
	g, token, err := s2.issueJobUpload(p, JobUploadInput{CardID: c.ID, JobID: "second"})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "https://example.test/api/v1/job-results/"+g.ID, nil)
	r.Header.Set("Authorization", "Bearer "+token)
	if selected, err := b.selectJobUpload(r); err != nil || selected != a2 {
		t.Fatal("wrong tenant selected", err)
	}
	// Exercise production installation routing, not merely its selector.
	var payload bytes.Buffer
	m := multipart.NewWriter(&payload)
	_ = m.WriteField("body", "Second tenant proof")
	_ = m.Close()
	req := httptest.NewRequest("POST", "https://example.test/api/v1/job-results/"+g.ID, &payload)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", m.FormDataContentType())
	w := httptest.NewRecorder()
	(&Installation{first: a1, boundary: b}).Handler().ServeHTTP(w, req)
	if w.Code != 201 {
		t.Fatal("installation write failed", w.Code)
	}
	var firstPosts, secondPosts int
	if err = s1.db.QueryRow("SELECT count(*) FROM posts").Scan(&firstPosts); err != nil {
		t.Fatal(err)
	}
	if err = s2.db.QueryRow("SELECT count(*) FROM posts").Scan(&secondPosts); err != nil {
		t.Fatal(err)
	}
	if firstPosts != 0 || secondPosts != 1 {
		t.Fatal("wrong tenant mutated", firstPosts, secondPosts)
	}
	if _, err = s1.authenticateJobUpload(g.ID, token); err == nil {
		t.Fatal("cross tenant token accepted")
	}
	r = httptest.NewRequest("POST", "https://example.test/api/v1/job-results/"+strings.Repeat("a", 32), nil)
	r.Header.Set("Authorization", "Bearer "+token)
	if selected, err := b.selectJobUpload(r); err == nil || selected != nil {
		t.Fatal("wrong grant ID routed")
	}
}

func TestJobUploadMigrationPreservesV39(t *testing.T) {
	files, err := wallDB.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		t.Fatal(err)
	}
	old := fstest.MapFS{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() >= "00040" {
			continue
		}
		data, err := fs.ReadFile(files, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		old[entry.Name()] = &fstest.MapFile{Data: data}
	}
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "v39.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err = migrateStoreWith(db, old); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO cards(id,title,status,namespace,external_id,created,updated) VALUES('old','Original','inbox','','',1,1);
	INSERT INTO owner(id,password,username) VALUES(1,x'112233','original-owner');
	INSERT INTO agents(id,name,token_hash) VALUES('agent','Existing','stable-hash');
	INSERT INTO posts(id,card_id,actor,author,body,private,created) VALUES(42,'old','agent','Existing','Original body',0,1);
	INSERT INTO attachments(id,post_id,name,mime,size) VALUES('file',42,'existing.txt','text/plain',3);
	INSERT INTO attachment_chunks VALUES('file',0,x'010203');
	INSERT INTO owner_cli_tokens(id,name,token_hash,card_id,created_ms,expires_ms) VALUES('cli-token','Existing CLI','stable-cli-hash','old',1,1000);
	INSERT INTO owner_cli_posts(post_id,card_id,token_id,event_id,digest,receipt) VALUES(42,'old','cli-token','old-event','stable-digest','old-receipt')`); err != nil {
		t.Fatal(err)
	}
	if err = migrateStoreWith(db, files); err != nil {
		t.Fatal(err)
	}
	var username, password, actorHash, body, attachment, cliHash, receipt string
	var grants, badKeys int
	if err = db.QueryRow(`SELECT owner.username,hex(owner.password),agents.token_hash,posts.body,hex(attachment_chunks.data),owner_cli_tokens.token_hash,owner_cli_posts.receipt,
	(SELECT count(*) FROM job_upload_grants),(SELECT count(*) FROM pragma_foreign_key_check)
	FROM owner JOIN agents JOIN posts JOIN attachments ON attachments.post_id=posts.id JOIN attachment_chunks ON attachment_chunks.attachment_id=attachments.id
	JOIN owner_cli_posts ON owner_cli_posts.post_id=posts.id JOIN owner_cli_tokens ON owner_cli_tokens.id=owner_cli_posts.token_id`).Scan(&username, &password, &actorHash, &body, &attachment, &cliHash, &receipt, &grants, &badKeys); err != nil {
		t.Fatal(err)
	}
	if username != "original-owner" || password != "112233" || actorHash != "stable-hash" || body != "Original body" || attachment != "010203" || cliHash != "stable-cli-hash" || receipt != "old-receipt" || grants != 0 || badKeys != 0 {
		t.Fatal("migration altered existing records or fabricated grants")
	}
	if err = migrateStoreWith(db, old); err == nil {
		t.Fatal("old reader accepted v40 migration")
	}
}
