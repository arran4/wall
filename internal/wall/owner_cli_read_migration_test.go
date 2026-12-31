package wall

import (
	"database/sql"
	wallDB "github.com/arran4/wall/internal/db"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestCLIAttachmentReadMigrationDoesNotWidenExistingGrants(t *testing.T) {
	files, e := wallDB.Migrations()
	if e != nil {
		t.Fatal(e)
	}
	entries, e := fs.ReadDir(files, ".")
	if e != nil {
		t.Fatal(e)
	}
	prev := fstest.MapFS{}
	for _, entry := range entries {
		if entry.Name() >= "00051_" {
			continue
		}
		b, e := fs.ReadFile(files, entry.Name())
		if e != nil {
			t.Fatal(e)
		}
		prev[entry.Name()] = &fstest.MapFile{Data: b}
	}
	db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "store.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if e = migrateStoreWith(db, prev); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO owner_cli_tokens(id,name,token_hash,created_ms,expires_ms) VALUES('old','Existing','hash',1,1000); INSERT INTO cli_device_logins(verifier_hash,code_hash,expires_ms,decision) VALUES('verifier','code',1000,'approved')"); e != nil {
		t.Fatal(e)
	}
	if e = migrateStoreWith(db, files); e != nil {
		t.Fatal(e)
	}
	var token, device, secret string
	if e = db.QueryRow("SELECT permission,token_hash FROM owner_cli_tokens WHERE id='old'").Scan(&token, &secret); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow("SELECT permission FROM cli_device_logins WHERE verifier_hash='verifier'").Scan(&device); e != nil {
		t.Fatal(e)
	}
	if token != "append" || device != "append" || secret != "hash" {
		t.Fatal(token, device, secret)
	}
}
