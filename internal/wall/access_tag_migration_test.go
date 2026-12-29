package wall

import (
	"database/sql"
	wallDB "github.com/arran4/wall/internal/db"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestAccessTagMigrationFrom24AndFailed30(t *testing.T) {
	files, e := wallDB.Migrations()
	if e != nil {
		t.Fatal(e)
	}
	entries, e := fs.ReadDir(files, ".")
	if e != nil {
		t.Fatal(e)
	}
	prior24, prior30 := fstest.MapFS{}, fstest.MapFS{}
	for _, entry := range entries {
		n := entry.Name()
		if !strings.HasSuffix(n, ".sql") {
			continue
		}
		b, e := fs.ReadFile(files, n)
		if e != nil {
			t.Fatal(e)
		}
		if n < "00025_" {
			prior24[n] = &fstest.MapFile{Data: b}
		}
		if n < "00030_" {
			prior30[n] = &fstest.MapFile{Data: b}
		}
	}
	raw, e := fs.ReadFile(files, "00030_access_tag_renames.sql")
	if e != nil {
		t.Fatal(e)
	}
	db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "wall.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if e = migrateStoreWith(db, prior24); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO cards(id,title,status,namespace,external_id,created,updated,revision,next_actor) VALUES('original','original','inbox','access:old','stable',1,2,1,'owner'); INSERT INTO tags(card_id,tag) VALUES('original','access:old')`); e != nil {
		t.Fatal(e)
	}
	if e = migrateStoreWith(db, prior30); e != nil {
		t.Fatal(e)
	}
	invalid := fstest.MapFS{}
	for n, v := range prior30 {
		invalid[n] = v
	}
	invalid["00030_access_tag_renames.sql"] = &fstest.MapFile{Data: []byte(strings.Replace(string(raw), "-- +goose Down", "INSERT INTO access_tag_aliases VALUES('invalid','','');\n-- +goose Down", 1))}
	if e = migrateStoreWith(db, invalid); e == nil {
		t.Fatal("bad v30 succeeded")
	}
	if n, e := countRename(db, "SELECT count(*) FROM sqlite_schema WHERE name='access_tag_aliases'"); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	if n, e := countRename(db, "SELECT count(*) FROM goose_db_version WHERE version_id=30"); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	s, e := OpenStore(db)
	if e != nil {
		t.Fatal(e)
	}
	preview, e := s.PreviewAccessTagRename(owner, "access:old", "access:new")
	if e != nil || len(preview.Blockers) != 0 {
		t.Fatal(preview, e)
	}
	if e = s.RenameAccessTag(owner, "access:old", "access:new", preview.Snapshot); e != nil {
		t.Fatal(e)
	}
	if e = migrateStoreWith(db, prior30); e == nil {
		t.Fatal("unsafe downgrade allowed")
	}
	if n, e := countRename(db, "SELECT count(*) FROM cards c JOIN tags t ON c.id=t.card_id WHERE c.id='original' AND c.namespace='access:old' AND c.external_id='stable' AND t.tag='access:new'"); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	if n, e := countRename(db, "SELECT count(*) FROM pragma_foreign_key_check"); e != nil || n != 0 {
		t.Fatal(n, e)
	}
}
