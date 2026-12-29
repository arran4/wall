package wall

import (
	"bytes"
	"database/sql"
	"fmt"
	"io/fs"
	"strings"

	wallDB "github.com/arran4/wall/internal/db"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestGooseAdoptEveryLegacyVersion(t *testing.T) {
	files, err := wallDB.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		t.Fatal(err)
	}
	expectedHistory := 2 // initial row and adopted v18 baseline
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sql") {
			expectedHistory++
		}
	}
	for v := 0; v <= legacySchemaVersion; v++ {
		t.Run(fmt.Sprint(v), func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "wall.sqlite")
			db, err := sql.Open("sqlite", file)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			if err := applyLegacy(tx, 0, v, v%2 == 0); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			exec := func(q string) {
				t.Helper()
				if _, err := db.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			if v >= 1 {
				exec("INSERT INTO owner(id,password) VALUES(1,x'112233'); INSERT INTO agents(id,name,token_hash) VALUES('a','Agent','token-hash')")
				if v < 15 {
					exec("INSERT INTO cards(id,title,status,link,namespace,external_id,created,updated) VALUES('c','Title','blocked','https://example.test/old','','',1,1)")
				} else {
					exec("INSERT INTO cards(id,title,status,namespace,external_id,created,updated) VALUES('c','Title','blocked','','',1,1); INSERT INTO card_links(id,card_id,relationship,url,label) VALUES('primary:c','c','primary','https://example.test/old','')")
				}
				exec("INSERT INTO posts(id,card_id,actor,author,body,private,created) VALUES(42,'c','a','Agent','body',0,1); INSERT INTO tags VALUES('c','agent:a'); INSERT INTO agent_tags VALUES('a','agent:a')")
				if v >= 8 {
					exec("INSERT INTO oauth_clients(id,name,redirects,created) VALUES('oauth','Client','[]',1); INSERT INTO oauth_grants(id,client,resource,scope) VALUES('a','oauth','resource','scope'); INSERT INTO oauth_tokens(hash,grant_id,kind,expires) VALUES('hash','a','access',9999999999999)")
				}
				if v >= 11 {
					exec("UPDATE owner SET username='account' WHERE id=1")
				}

			}
			var key []byte
			if v >= 4 {
				if err := db.QueryRow("SELECT secret FROM change_cursor_key").Scan(&key); err != nil {
					t.Fatal(err)
				}
			}
			if v >= 13 {
				exec("INSERT INTO attachments(id,post_id,name,mime,size) VALUES('attachment',42,'test','text/plain',3); INSERT INTO attachment_chunks VALUES('attachment',0,x'010203')")
			}
			if v == 17 {
				exec("INSERT INTO card_assignments VALUES('c','a','agent:a',1); INSERT INTO staged_attachments(id,card_id,actor,event_id,name,size,sha256,received,expires) VALUES('upload','c','a','event','file',3,'checksum',3,9999999999999); INSERT INTO staged_attachment_chunks VALUES('upload',0,x'010203')")
			}
			store, err := OpenStore(db)
			if err != nil {
				t.Fatal(err)
			}
			if v >= 1 {
				var password []byte
				var hash, body string
				if err := db.QueryRow("SELECT owner.password,agents.token_hash,posts.body FROM owner JOIN agents JOIN posts WHERE owner.id=1 AND agents.id='a' AND posts.id=42").Scan(&password, &hash, &body); err != nil || !bytes.Equal(password, []byte{0x11, 0x22, 0x33}) || hash != "token-hash" || body != "body" {
					t.Fatal("credential or post altered:", err)
				}
			}
			if v >= 1 {
				var url string
				if err := db.QueryRow("SELECT url FROM card_links WHERE id='primary:c'").Scan(&url); err != nil || url != "https://example.test/old" {
					t.Fatal(url, err)
				}
			}
			if v >= 8 {
				var hash string
				if err := db.QueryRow("SELECT hash FROM oauth_tokens WHERE grant_id='a'").Scan(&hash); err != nil || hash != "hash" {
					t.Fatal(hash, err)
				}
			}
			if v >= 11 {
				var username string
				if err := db.QueryRow("SELECT username FROM owner WHERE id=1").Scan(&username); err != nil || username != "account" {
					t.Fatal(username, err)
				}
			}
			if v >= 13 {
				var content []byte
				if err := db.QueryRow("SELECT data FROM attachment_chunks WHERE attachment_id='attachment' AND chunk_no=0").Scan(&content); err != nil || !bytes.Equal(content, []byte{1, 2, 3}) {
					t.Fatal("attachment altered:", err)
				}
			}
			if v >= 4 {
				var after []byte
				if err := db.QueryRow("SELECT secret FROM change_cursor_key").Scan(&after); err != nil || !bytes.Equal(key, after) {
					t.Fatal("cursor key altered:", err)
				}
			}
			if v == 17 {
				var raw []byte
				if err := db.QueryRow("SELECT data FROM staged_attachment_chunks WHERE upload_id='upload'").Scan(&raw); err != nil || !bytes.Equal(raw, []byte{1, 2, 3}) {
					t.Fatal(raw, err)
				}
				var agent string
				if err := db.QueryRow("SELECT agent_id FROM card_assignments WHERE card_id='c'").Scan(&agent); err != nil || agent != "a" {
					t.Fatal(agent, err)
				}
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			db, err = sql.Open("sqlite", file)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := OpenStore(db); err != nil {
				t.Fatal("reopen adopted database:", err)
			}
			var version, count int
			if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != gooseBaselineVersion {
				t.Fatal(version, err)
			}
			if err := db.QueryRow("SELECT count(*) FROM goose_db_version").Scan(&count); err != nil || count != expectedHistory {
				t.Fatal(count, err)
			}
		})
	}
}

func TestGooseRejectInvalidLegacyAndFuture(t *testing.T) {
	for _, ddl := range []string{
		"PRAGMA user_version=1",
		"CREATE TABLE unknown(id INTEGER); PRAGMA user_version=0",
		fmt.Sprintf("PRAGMA user_version=%d", gooseBaselineVersion+1),
		fmt.Sprintf("PRAGMA user_version=%d", gooseBaselineVersion),
	} {
		db, err := sql.Open("sqlite", ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
		var before, after, history int
		if err := db.QueryRow("PRAGMA user_version").Scan(&before); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenStore(db); err == nil {
			t.Fatal("accepted mismatched schema:", ddl)
		}
		if err := db.QueryRow("PRAGMA user_version").Scan(&after); err != nil || before != after {
			t.Fatal(before, after, err)
		}
		if err := db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='goose_db_version'").Scan(&history); err != nil || history != 0 {
			t.Fatal("history changed:", history, err)
		}
		db.Close()
	}
}

// Exercise a real Goose-managed SQL migration after the adopted checkpoint,
// and verify an older Goose-capable binary will refuse its unknown history.
func TestGooseFutureMigrationAndDowngrade(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "wall.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	files := fstest.MapFS{
		fmt.Sprintf("%05d_test.sql", gooseBaselineVersion+100): {Data: []byte("-- +goose Up\nCREATE TABLE future_data (id INTEGER PRIMARY KEY);\n-- +goose Down\nDROP TABLE future_data;\n")},
	}
	if err := migrateStoreWith(db, files); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO future_data VALUES(1)"); err != nil {
		t.Fatal(err)
	}
	if err := migrateStoreWith(db, files); err != nil {
		t.Fatal("reopen migrated database:", err)
	}
	if _, err := OpenStore(db); err == nil {
		t.Fatal("older binary opened unsupported Goose history")
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM future_data").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
}

func TestGooseRejectMissingCursorKeyWithoutMigration(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, ddl := range legacyMigrations[:4] {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := OpenStore(db); err == nil {
		t.Fatal("missing original cursor key was accepted")
	}
	var version, history int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 4 {
		t.Fatal(version, err)
	}
	if err := db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='goose_db_version'").Scan(&history); err != nil || history != 0 {
		t.Fatal(history, err)
	}
}

func TestGooseRebuildPreservesChildrenAndRestoresForeignKeys(t *testing.T) {
	for _, bad := range []bool{false, true} {
		db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "wall.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		if err = migrateStoreWith(db, nil); err != nil {
			t.Fatal(err)
		}
		_, err = db.Exec("INSERT INTO cards(id,title,status,namespace,external_id,created,updated) VALUES('a','A','inbox','','',1,1),('b','B','done','','',1,1); INSERT INTO card_links(id,card_id,relationship,url,label) VALUES('child','a','dependency','https://example.test',''); INSERT INTO posts(id,card_id,actor,author,body,private,created) VALUES(42,'a','owner','Owner','Text',0,1); INSERT INTO attachments(id,post_id,name,mime,size) VALUES('attachment',42,'file','text/plain',3); INSERT INTO attachment_chunks VALUES('attachment',0,x'010203'); INSERT INTO card_relations(source_id,target_id,condition_json,target_condition_json,action_json) VALUES('a','b','[]','[]','[]')")
		if err != nil {
			t.Fatal(err)
		}
		sqlText := `-- +goose Up
CREATE TABLE cards_new(id TEXT PRIMARY KEY,title TEXT NOT NULL,status TEXT NOT NULL CHECK(status IN ('inbox','done','blocked','scheduled')),namespace TEXT NOT NULL,external_id TEXT NOT NULL,created INTEGER NOT NULL,updated INTEGER NOT NULL,defer_until INTEGER NOT NULL DEFAULT 0,revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0));
INSERT INTO cards_new SELECT * FROM cards;
DROP TABLE cards;
ALTER TABLE cards_new RENAME TO cards;
CREATE UNIQUE INDEX card_external ON cards(namespace,external_id) WHERE external_id!='';
CREATE INDEX card_updated ON cards(updated DESC,id);
`
		if bad {
			sqlText += "DELETE FROM cards WHERE id='a';\n"
		}
		sqlText += "CREATE TEMP TABLE safety(ok INTEGER NOT NULL CHECK(ok=1));\nINSERT INTO safety SELECT NOT EXISTS(SELECT 1 FROM pragma_foreign_key_check);\nDROP TABLE safety;\n"
		err = migrateStoreWith(db, fstest.MapFS{"00021_rebuild.sql": {Data: []byte(sqlText)}})
		if (err != nil) != bad {
			t.Fatal(bad, err)
		}
		for _, table := range []string{"card_links", "posts", "attachments", "attachment_chunks", "card_relations"} {
			var n int
			if err := db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != 1 {
				t.Fatal(table, n, err)
			}
		}
		var fk, history int
		if err := db.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
			t.Fatal(fk, err)
		}
		if err := db.QueryRow("SELECT count(*) FROM goose_db_version WHERE version_id=21").Scan(&history); err != nil || history != map[bool]int{false: 1, true: 0}[bad] {
			t.Fatal(history, err)
		}
		db.Close()
	}
}
