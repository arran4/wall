package wall

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCardReferences(t *testing.T) {
	s, _ := newStore(t)
	alpha, _ := agent(t, s, "alpha", "project:a")
	beta, _ := agent(t, s, "beta", "project:b")
	card, e := s.Put(owner, Put{Title: "Open", Link: "https://example.com/primary", Tags: []string{"project:a"}})
	if e != nil {
		t.Fatal(e)
	}
	other, e := s.Put(owner, Put{Title: "Hidden", Tags: []string{"project:b"}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.CreateResource(owner, Resource{CardID: card.ID, Provider: "github", Repository: "example/repo", Kind: "issue", Identifier: "42"}); e != nil {
		t.Fatal(e)
	}
	in := SetCardLink{CardID: card.ID, Relationship: "Dependency", URL: "https://GitHub.COM.:443/example/repo?ref=main#readme", Label: "A library"}
	first, e := s.PutLink(alpha, in)
	if e != nil || first.Revision != 1 || first.URL != in.URL || first.Relationship != "dependency" {
		t.Fatal(first, e)
	}
	repeated, e := s.PutLink(alpha, in)
	if e != nil || repeated != first {
		t.Fatal(repeated, e)
	}
	in.Label = "Other label"
	if _, e = s.PutLink(alpha, in); !errors.Is(e, ErrConflict) {
		t.Fatal("duplicate with different label", e)
	}
	for _, v := range []SetCardLink{
		{CardID: card.ID, URL: "https://example.com", Relationship: "resource"},
		{CardID: card.ID, URL: "https://example.com", Relationship: "primary"},
		{CardID: card.ID, URL: "javascript:alert(1)", Relationship: "source"},
		{CardID: card.ID, URL: "https://user:password@example.com", Relationship: "source"},
		{CardID: card.ID, URL: "https://:443", Relationship: "source"},
		{CardID: card.ID, URL: "https://example.com", Relationship: "bad type"},
	} {
		if _, e = s.PutLink(alpha, v); !errors.Is(e, ErrInvalid) {
			t.Fatal(v, e)
		}
	}
	second, e := s.PutLink(alpha, SetCardLink{CardID: card.ID, Relationship: "source", URL: "https://example.org/source"})
	if e != nil {
		t.Fatal(e)
	}
	hidden, e := s.PutLink(beta, SetCardLink{CardID: other.ID, Relationship: "dependency", URL: "https://github.com/secret/hidden", Label: "Hidden reference"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.PutLink(beta, in); !errors.Is(e, ErrNotFound) {
		t.Fatal("cross-scope create", e)
	}
	if _, e = s.PutLink(alpha, SetCardLink{CardID: card.ID, ID: hidden.ID, ExpectedRevision: hidden.Revision, Relationship: "source", URL: "https://example.com"}); !errors.Is(e, ErrNotFound) {
		t.Fatal("cross-card edit", e)
	}
	if e = s.DeleteLink(alpha, RemoveCardLink{CardID: card.ID, ID: hidden.ID, ExpectedRevision: hidden.Revision}); !errors.Is(e, ErrNotFound) {
		t.Fatal("cross-card delete", e)
	}
	if _, e = s.Get(alpha, other.ID, 0, 100); !errors.Is(e, ErrNotFound) {
		t.Fatal("cross-scope get", e)
	}
	thread, e := s.Get(alpha, card.ID, 0, 100)
	if e != nil || len(thread.Links) != 2 || thread.Card.Link != card.Link || thread.Card.Revision != card.Revision+2 {
		t.Fatal(thread, e)
	}
	for _, search := range []string{first.URL, first.Label, "Link.Host(github.com)", "Link.Path(/example/repo)", "Link.Type(dependency) AND NOT Link.Host(hidden.test)", "Link.Type(primary) AND Link.Type(resource)", "Link.Scheme(https)"} {
		x, e := s.List(alpha, Filter{Status: "all", Search: search})
		if e != nil || len(x.Cards) != 1 || x.Cards[0].ID != card.ID {
			t.Fatal(search, x, e)
		}
	}
	for _, search := range []string{hidden.URL, hidden.Label, "NOT Link.Type(dependency)"} {
		x, e := s.List(alpha, Filter{Status: "all", Search: search})
		if e != nil || len(x.Cards) != 0 {
			t.Fatal(search, x, e)
		}
	}
	edit := SetCardLink{CardID: card.ID, ID: first.ID, ExpectedRevision: first.Revision, Relationship: "dependency", URL: first.URL, Label: "Changed"}
	updated, e := s.PutLink(alpha, edit)
	if e != nil || updated.ID != first.ID || updated.Revision != 2 {
		t.Fatal(updated, e)
	}
	if _, e = s.PutLink(alpha, edit); !errors.Is(e, ErrConflict) {
		t.Fatal("stale edit", e)
	}
	if e = s.DeleteLink(alpha, RemoveCardLink{CardID: card.ID, ID: first.ID, ExpectedRevision: first.Revision}); !errors.Is(e, ErrConflict) {
		t.Fatal("stale removal", e)
	}
	if e = s.DeleteLink(alpha, RemoveCardLink{CardID: card.ID, ID: first.ID, ExpectedRevision: updated.Revision}); e != nil {
		t.Fatal(e)
	}
	thread, e = s.Get(alpha, card.ID, 0, 100)
	if e != nil || len(thread.Links) != 1 || thread.Links[0] != second || thread.Card.Link != card.Link {
		t.Fatal(thread, e)
	}
	resources, e := s.ListResources(alpha, ResourceFilter{CardID: card.ID})
	if e != nil || len(resources.Resources) != 1 || resources.Resources[0].Resource.Kind != "issue" {
		t.Fatal(resources, e)
	}
	if _, e = s.List(alpha, Filter{Status: "all", LinkQuery: "Link.Type(*)"}); !errors.Is(e, ErrInvalid) {
		t.Fatal("invalid relationship query accepted", e)
	}
}

// Construct the exact v14 schema, optionally including the additive
// pre-normalization references table. No v15 implementation is exercised here.
func legacyV14(t *testing.T, withReferences bool) *sql.DB {
	t.Helper()
	db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "wall.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	for _, stm := range []string{schema, schemaV2, schemaV3, schemaV4, schemaV5, schemaV6, schemaV7, schemaV8, schemaV9, schemaV10, schemaQueueSettings, schemaV11, schemaV12, schemaV13, schemaV14} {
		if _, e = db.Exec(stm); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = db.Exec("INSERT INTO change_cursor_key(id,secret) VALUES(1,randomblob(32)); INSERT INTO cards(id,title,status,link,namespace,external_id,created,updated) VALUES('old','Legacy title','inbox','https://Example.com/original?x=1#fragment','','',1,1),('empty','No primary','inbox','','','',1,1)"); e != nil {
		t.Fatal(e)
	}
	if withReferences {
		if _, e = db.Exec(schemaCardLinks); e != nil {
			t.Fatal(e)
		}
		if _, e = db.Exec("INSERT INTO card_links(id,card_id,relationship,url,label) VALUES('ref','old','dependency','https://example.org/reference','Library')"); e != nil {
			t.Fatal(e)
		}
	}
	return db
}

func TestPrimaryLinkMigrationAndProtection(t *testing.T) {
	for _, withReferences := range []bool{false, true} {
		db := legacyV14(t, withReferences)
		if _, e := db.Exec("UPDATE cards SET title='Old build title edit',revision=revision+1 WHERE id='old'"); e != nil {
			t.Fatal(e)
		}
		s, e := OpenStore(db)
		if e != nil {
			t.Fatal(e)
		}
		thread, e := s.Get(owner, "old", 0, 100)
		if e != nil || thread.Card.Title != "Old build title edit" || thread.Card.Link != "https://Example.com/original?x=1#fragment" ||
			(len(thread.Links) == 1) != withReferences {
			t.Fatal(thread, e)
		}
		var version int
		if e = s.db.QueryRow("PRAGMA user_version").Scan(&version); e != nil || version != gooseBaselineVersion {
			t.Fatal(version, e)
		}
		// Older OpenStore versions reject v15; even unversioned legacy link
		// writes cannot create divergent duplicate state after normalization.
		if _, e = s.db.Exec("UPDATE cards SET link='https://example.com/bad' WHERE id='old'"); e == nil {
			t.Fatal("legacy link writer accepted")
		}
		var id, raw string
		if e = s.db.QueryRow("SELECT id,url FROM card_links WHERE card_id='old' AND relationship='primary'").Scan(&id, &raw); e != nil || raw != thread.Card.Link {
			t.Fatal(id, raw, e)
		}
		if _, e = s.db.Exec("INSERT INTO card_links(id,card_id,relationship,url,label) VALUES('duplicate','old','primary','https://example.com/bad','')"); e == nil {
			t.Fatal("second primary link accepted")
		}
		if _, e = s.PutLink(owner, SetCardLink{CardID: "old", ID: id, ExpectedRevision: 1, Relationship: "source", URL: "https://example.com"}); !errors.Is(e, ErrNotFound) {
			t.Fatal("reference endpoint can reclassify primary", e)
		}
		if e = s.DeleteLink(owner, RemoveCardLink{CardID: "old", ID: id, ExpectedRevision: 1}); !errors.Is(e, ErrNotFound) {
			t.Fatal("reference endpoint can delete primary", e)
		}
		replacement := "https://example.com/replaced"
		card, e := s.Update(owner, Update{ID: "old", Link: &replacement, ExpectedRevision: &thread.Card.Revision})
		if e != nil || card.Link != replacement {
			t.Fatal(card, e)
		}
		if e = s.db.QueryRow("SELECT url FROM card_links WHERE id=?", id).Scan(&raw); e != nil || raw != replacement {
			t.Fatal(raw, e)
		}
		page, e := s.List(owner, Filter{Status: "all", Search: "Link.Type(primary) AND Link.Host(example.com)"})
		if e != nil || len(page.Cards) != 1 || page.Cards[0].ID != "old" {
			t.Fatal(page, e)
		}
		empty := ""
		card, e = s.Update(owner, Update{ID: "old", Link: &empty, ExpectedRevision: &card.Revision})
		if e != nil || card.Link != "" {
			t.Fatal(card, e)
		}
		thread, e = s.Get(owner, "old", 0, 100)
		if e != nil || (len(thread.Links) == 1) != withReferences {
			t.Fatal(thread, e)
		}
		if _, e = s.db.Exec("INSERT INTO card_links(id,card_id,relationship,url,label) VALUES('bad','missing','reference','https://example.com','')"); e == nil {
			t.Fatal("orphan reference accepted")
		}
		// Reopen against the already normalized database: nothing is copied again.
		reopened, e := OpenStore(s.db)
		if e != nil {
			t.Fatal(e)
		}
		thread, e = reopened.Get(owner, "old", 0, 100)
		if e != nil || thread.Card.Link != "" || (len(thread.Links) == 1) != withReferences {
			t.Fatal(thread, e)
		}
		s.Close()
	}
}

func TestPrimaryLinkMigrationRollback(t *testing.T) {
	db := legacyV14(t, true)
	defer db.Close()
	// Force a collision during migration; the entire upgrade must roll back.
	if _, e := db.Exec("INSERT INTO card_links(id,card_id,relationship,url,label) VALUES('primary:old','old','source','https://example.org/collision','')"); e != nil {
		t.Fatal(e)
	}
	if s, e := OpenStore(db); e == nil {
		s.Close()
		t.Fatal("migration failed to detect collision")
	}
	var version, count int
	var raw string
	if e := db.QueryRow("PRAGMA user_version").Scan(&version); e != nil || version != 14 {
		t.Fatal(version, e)
	}
	if e := db.QueryRow("SELECT link FROM cards WHERE id='old'").Scan(&raw); e != nil || raw != "https://Example.com/original?x=1#fragment" {
		t.Fatal(raw, e)
	}
	if e := db.QueryRow("SELECT count(*) FROM card_links").Scan(&count); e != nil || count != 2 {
		t.Fatal(count, e)
	}
}

func TestCardReferenceBrowserForms(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	c, e := s.Put(owner, Put{Title: "Reference forms"})
	if e != nil {
		t.Fatal(e)
	}
	a, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	h := a.Handler()
	req := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		r.Header.Set("Origin", "http://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	base := "/cards/" + c.ID
	form := url.Values{"csrf": {session.CSRF}, "relationship": {"dependency"}, "url": {"https://example.org/dependency"}, "label": {"Library"}}
	if w := req("POST", base+"/links", form); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := req("GET", base+"?tab=links", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "External references") || !strings.Contains(w.Body.String(), "Library") || !strings.Contains(w.Body.String(), "https://example.org/dependency") {
		t.Fatal(w.Code, w.Body.String())
	}
	thread, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || len(thread.Links) != 1 {
		t.Fatal(thread, e)
	}
	path := base + "/links/" + thread.Links[0].ID
	form.Set("expected_revision", "1")
	form.Set("label", "Updated library")
	if w := req("POST", path, form); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	form.Set("expected_revision", "2")
	if w := req("POST", path+"/remove", form); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	thread, e = s.Get(owner, c.ID, 0, 100)
	if e != nil || len(thread.Links) != 0 {
		t.Fatal(thread, e)
	}
}

func TestCardReferenceMCP(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	_, token := agent(t, s, "alpha", "project:a")
	card, e := s.Put(owner, Put{Title: "MCP reference", Tags: []string{"project:a"}})
	if e != nil {
		t.Fatal(e)
	}
	blocked, e := s.Put(owner, Put{Title: "Not visible", Tags: []string{"project:b"}})
	if e != nil {
		t.Fatal(e)
	}
	var requests atomic.Int32
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer dest.Close()
	a, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	server := httptest.NewServer(a.Handler())
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "synthetic", Version: "1"}, nil)
	session, e := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer session.Close()
	call := func(name string, args any, out any) {
		t.Helper()
		result, e := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || result.IsError {
			t.Fatal(name, result, e)
		}
		data, e := json.Marshal(result.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(data, out); e != nil {
			t.Fatal(e)
		}
	}
	featured := true
	in := SetCardLink{CardID: card.ID, Relationship: "source", URL: dest.URL + "/repo", Featured: &featured}
	var link CardLink
	call("wall_set_card_link", in, &link)
	var thread Thread
	call("wall_get_card", map[string]string{"id": card.ID}, &thread)
	if len(thread.Links) != 1 || thread.Links[0] != link || !link.Featured {
		t.Fatal(thread)
	}
	var page Page
	call("wall_list_cards", Filter{Status: "all", Search: in.URL}, &page)
	if len(page.Cards) != 1 || page.Cards[0].ID != card.ID || requests.Load() != 0 {
		t.Fatal(page, requests.Load())
	}
	call("wall_list_cards", Filter{Status: "all", Search: "Link.Featured(true)"}, &page)
	if len(page.Cards) != 1 || page.Cards[0].ID != card.ID || requests.Load() != 0 {
		t.Fatal(page, requests.Load())
	}
	in.CardID = blocked.ID
	result, e := session.CallTool(ctx, &mcp.CallToolParams{Name: "wall_set_card_link", Arguments: in})
	if e == nil && !result.IsError {
		t.Fatal("MCP accepted an out-of-scope reference")
	}
	var removed removeLinkReceipt
	call("wall_remove_card_link", RemoveCardLink{CardID: card.ID, ID: link.ID, ExpectedRevision: link.Revision}, &removed)
	if !removed.Removed || removed.CardURL != "http://example.test/cards/"+card.ID || requests.Load() != 0 {
		t.Fatal(removed, requests.Load())
	}
}
