package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	wallDB "github.com/arran4/wall/internal/db"
)

func TestFeaturedReferenceMigrationFromV34(t *testing.T) {
	files, e := wallDB.Migrations()
	if e != nil {
		t.Fatal(e)
	}
	entries, e := fs.ReadDir(files, ".")
	if e != nil {
		t.Fatal(e)
	}
	oldFiles := fstest.MapFS{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() >= "00035" {
			continue
		}
		data, e := fs.ReadFile(files, entry.Name())
		if e != nil {
			t.Fatal(e)
		}
		oldFiles[entry.Name()] = &fstest.MapFile{Data: data}
	}
	db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "v34.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if e = migrateStoreWith(db, oldFiles); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO cards(id,title,status,namespace,external_id,created,updated) VALUES('old','Old','inbox','','',1,1),('empty','Empty','inbox','','',1,1);
 INSERT INTO card_links(id,card_id,relationship,url,label,revision) VALUES
 ('primary:old','old','primary','https://Example.test/exact?x=1#original','Legacy label',7),
 ('ordinary','old','reference','https://Example.test/exact?x=1#original','Exact duplicate URL',3),
 ('custom','old','invoice-custom','https://example.test/invoice','Custom invoice',4);
 INSERT INTO owner(id,password,username) VALUES(1,x'112233','original-owner');
 INSERT INTO agents(id,name,token_hash) VALUES('old-agent','Existing agent','stable-hash');
 INSERT INTO posts(id,card_id,actor,author,body,private,created) VALUES(42,'old','old-agent','Existing agent','Existing comment',0,1);
 INSERT INTO attachments(id,post_id,name,mime,size) VALUES('existing-attachment',42,'existing.txt','text/plain',3);
 INSERT INTO attachment_chunks VALUES('existing-attachment',0,x'010203')`); e != nil {
		t.Fatal(e)
	}
	snapshot := func() [][]string {
		rows, e := db.Query("SELECT id,card_id,relationship,url,label,CAST(revision AS TEXT) FROM card_links ORDER BY id")
		if e != nil {
			t.Fatal(e)
		}
		defer rows.Close()
		var out [][]string
		for rows.Next() {
			v := make([]string, 6)
			if e = rows.Scan(&v[0], &v[1], &v[2], &v[3], &v[4], &v[5]); e != nil {
				t.Fatal(e)
			}
			out = append(out, v)
		}
		if e = rows.Err(); e != nil {
			t.Fatal(e)
		}
		return out
	}
	before := snapshot()
	s, e := OpenStore(db)
	if e != nil {
		t.Fatal(e)
	}
	if got := snapshot(); !reflect.DeepEqual(got, before) {
		t.Fatalf("legacy references changed: %v != %v", got, before)
	}
	// Verify the complete 009 migration sequence on the same real v34
	// database, including unchanged original identities and data bytes.
	var versions, username, password, agentHash, body, attachmentBytes string
	if e = db.QueryRow("SELECT group_concat(version_id, ',') FROM (SELECT version_id FROM goose_db_version WHERE version_id BETWEEN 35 AND 38 AND is_applied=1 ORDER BY id)").Scan(&versions); e != nil || versions != "35,37,38" {
		t.Fatal("009 migration order", versions, e)
	}
	if e = db.QueryRow("SELECT owner.username,hex(owner.password),agents.token_hash,posts.body,hex(attachment_chunks.data) FROM owner JOIN agents JOIN posts JOIN attachments ON attachments.post_id=posts.id JOIN attachment_chunks ON attachment_chunks.attachment_id=attachments.id WHERE owner.id=1 AND agents.id='old-agent' AND posts.id=42 AND attachments.id='existing-attachment'").Scan(&username, &password, &agentHash, &body, &attachmentBytes); e != nil || username != "original-owner" || password != "112233" || agentHash != "stable-hash" || body != "Existing comment" || attachmentBytes != "010203" {
		t.Fatal("009 changed original persisted records", username, password, agentHash, body, attachmentBytes, e)
	}
	var presentations, tokens, cliPosts, badKeys int
	if e = db.QueryRow("SELECT (SELECT count(*) FROM post_presentations),(SELECT count(*) FROM owner_cli_tokens),(SELECT count(*) FROM owner_cli_posts),(SELECT count(*) FROM pragma_foreign_key_check)").Scan(&presentations, &tokens, &cliPosts, &badKeys); e != nil || presentations != 0 || tokens != 0 || cliPosts != 0 || badKeys != 0 {
		t.Fatal("fabricated receipts/credentials or invalid keys", presentations, tokens, cliPosts, badKeys, e)
	}
	var primary, ordinary, custom int
	if e = db.QueryRow("SELECT (SELECT featured FROM card_links WHERE id='primary:old'),(SELECT featured FROM card_links WHERE id='ordinary'),(SELECT featured FROM card_links WHERE id='custom')").Scan(&primary, &ordinary, &custom); e != nil || primary != 1 || ordinary != 0 || custom != 0 {
		t.Fatal(primary, ordinary, custom, e)
	}
	thread, e := s.Get(owner, "old", 0, 20)
	if e != nil || thread.Card.Link != "https://Example.test/exact?x=1#original" || len(thread.Links) != 2 {
		t.Fatal(thread, e)
	}
	empty, e := s.Get(owner, "empty", 0, 20)
	if e != nil || empty.Card.Link != "" || len(empty.Links) != 0 {
		t.Fatal(empty, e)
	}
	if e = migrateStoreWith(db, oldFiles); e == nil {
		t.Fatal("v34 reader accepted unknown migration")
	}
	if got := snapshot(); !reflect.DeepEqual(got, before) {
		t.Fatal("downgrade attempt changed references")
	}
}
func TestFeaturedReferencesScopedAndCompatible(t *testing.T) {
	s, _ := newStore(t)
	writer, _ := agent(t, s, "writer", "project:featured")
	_, token, e := s.AddAgent("reader", []string{"project:featured"}, false)
	if e != nil {
		t.Fatal(e)
	}
	reader, e := s.Authenticate(token)
	if e != nil {
		t.Fatal(e)
	}
	legacy := "https://example.test/source"
	card, e := s.Put(owner, Put{Title: "Featured", Link: legacy, Tags: []string{"project:featured"}})
	if e != nil {
		t.Fatal(e)
	}
	hidden, e := s.Put(owner, Put{Title: "Hidden", Tags: []string{"project:hidden"}})
	if e != nil {
		t.Fatal(e)
	}
	trueValue, falseValue := true, false
	in := SetCardLink{CardID: card.ID, Relationship: "document", URL: legacy, Label: "Same URL ordinary record", Featured: &trueValue}
	first, e := s.PutLink(writer, in)
	if e != nil || !first.Featured {
		t.Fatal(first, e)
	}
	in.Featured = nil
	repeat, e := s.PutLink(writer, in)
	if e != nil || repeat != first {
		t.Fatal(repeat, e)
	}
	in.Featured = &falseValue
	if _, e = s.PutLink(writer, in); !errors.Is(e, ErrConflict) {
		t.Fatal("duplicate with different flag", e)
	}
	second, e := s.PutLink(writer, SetCardLink{CardID: card.ID, Relationship: "invoice-custom", URL: "https://example.test/invoice", Featured: &trueValue})
	if e != nil || !second.Featured {
		t.Fatal(second, e)
	}
	third, e := s.PutLink(writer, SetCardLink{CardID: card.ID, Relationship: "reference", URL: "https://example.test/ordinary"})
	if e != nil || third.Featured {
		t.Fatal(third, e)
	}
	if _, e = s.PutLink(owner, SetCardLink{CardID: hidden.ID, Relationship: "reference", URL: "https://private.test/secret", Featured: &trueValue}); e != nil {
		t.Fatal(e)
	}
	in.ID = first.ID
	in.ExpectedRevision = first.Revision
	in.Featured = nil
	in.Label = "Edited by old client"
	changed, e := s.PutLink(writer, in)
	if e != nil || !changed.Featured || changed.Revision != first.Revision+1 {
		t.Fatal(changed, e)
	}
	in.Featured = &falseValue
	if _, e = s.PutLink(writer, in); !errors.Is(e, ErrConflict) {
		t.Fatal("stale feature edit", e)
	}
	in.ExpectedRevision = changed.Revision
	if _, e = s.PutLink(reader, in); !errors.Is(e, ErrScope) {
		t.Fatal("read-only feature edit", e)
	}
	changed, e = s.PutLink(writer, in)
	if e != nil || changed.Featured || changed.ID != first.ID {
		t.Fatal(changed, e)
	}
	for _, query := range []string{"Link.Featured(true)", "=AND(Link.Featured(true) Link.Type(invoice-custom))", "Link.Featured(false)", "Link.Type(primary)", "Link.Type(document)"} {
		filters := []Filter{{Status: "all", Search: query}}
		if !strings.HasPrefix(query, "=") {
			filters = append(filters, Filter{Status: "all", LinkQuery: query})
		}
		for _, filter := range filters {
			got, e := s.List(reader, filter)
			if e != nil || len(got.Cards) != 1 || got.Cards[0].ID != card.ID {
				t.Fatal(query, got, e)
			}
		}
	}
	for _, query := range []string{"Link.Featured(maybe)", "Link.Featured()"} {
		if _, e = s.List(reader, Filter{Status: "all", Search: query}); !errors.Is(e, ErrInvalid) {
			t.Fatal(query, e)
		}
	}
	thread, e := s.Get(writer, card.ID, 0, 20)
	if e != nil {
		t.Fatal(e)
	}
	empty := ""
	card, e = s.Update(owner, Update{ID: card.ID, ExpectedRevision: &thread.Card.Revision, Link: &empty})
	if e != nil || card.Link != "" {
		t.Fatal(card, e)
	}
	thread, e = s.Get(writer, card.ID, 0, 20)
	if e != nil || len(thread.Links) != 3 {
		t.Fatal(thread, e)
	}
	found := false
	for _, link := range thread.Links {
		if link.ID == second.ID && link.Featured {
			found = true
		}
	}
	if !found {
		t.Fatal("clearing the old primary removed a featured typed link")
	}
	var primaryCount int
	if e = s.db.QueryRow("SELECT count(*) FROM card_links WHERE card_id=? AND relationship='primary'", card.ID).Scan(&primaryCount); e != nil || primaryCount != 0 {
		t.Fatal(primaryCount, e)
	}
	if _, e = s.List(reader, Filter{Status: "all", Search: "Link.Featured(true)"}); e != nil {
		t.Fatal(e)
	}
	if e = s.DeleteLink(writer, RemoveCardLink{CardID: card.ID, ID: second.ID, ExpectedRevision: second.Revision}); e != nil {
		t.Fatal(e)
	}
	got, e := s.List(reader, Filter{Status: "all", Search: "Link.Featured(true)"})
	if e != nil || len(got.Cards) != 0 {
		t.Fatal(got, e)
	}
}
func TestFeaturedHeaderLimit(t *testing.T) {
	p := pageData{}
	p.Card.Link = "https://example.test/legacy"
	for i := 0; i < 7; i++ {
		p.CardLinks = append(p.CardLinks, CardLink{ID: fmt.Sprint(i), URL: "https://example.test/link", Relationship: "document", Featured: i != 2})
	}
	if len(p.FeaturedCardLinks()) != 3 || p.FeaturedReferenceOverflow() != 3 {
		t.Fatal(p.FeaturedCardLinks(), p.FeaturedReferenceOverflow())
	}
	p.Card.Link = ""
	if len(p.FeaturedCardLinks()) != 4 || p.FeaturedReferenceOverflow() != 2 {
		t.Fatal(p.FeaturedCardLinks(), p.FeaturedReferenceOverflow())
	}
}
