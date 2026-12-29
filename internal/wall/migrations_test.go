package wall

import (
	"bytes"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestGooseAdoptEveryLegacyVersion(t *testing.T) {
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
				exec("INSERT INTO owner(id,password) VALUES(1,x'112233'); INSERT INTO agents(id,name,token_hash) VALUES('a','Agent','token-hash'); INSERT INTO cards(id,title,status,link,namespace,external_id,created,updated) VALUES('c','Title','blocked','','','',1,1); INSERT INTO posts VALUES(42,'c','a','Agent','body',0,1); INSERT INTO tags VALUES('c','agent:a'); INSERT INTO agent_tags VALUES('a','agent:a')")
			}
			var key []byte
			if v >= 4 {
				if err := db.QueryRow("SELECT secret FROM change_cursor_key").Scan(&key); err != nil {
					t.Fatal(err)
				}
			}
			if v >= 13 {
				exec("INSERT INTO attachments VALUES('attachment',42,'test','text/plain',3); INSERT INTO attachment_chunks VALUES('attachment',0,x'010203')")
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
			if err := db.QueryRow("SELECT count(*) FROM goose_db_version").Scan(&count); err != nil || count != 2 {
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
		fmt.Sprintf("%05d_test.sql", gooseBaselineVersion+1): {Data: []byte("-- +goose Up\nCREATE TABLE future_data (id INTEGER PRIMARY KEY);\n-- +goose Down\nDROP TABLE future_data;\n")},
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
