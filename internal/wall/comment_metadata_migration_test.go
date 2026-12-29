package wall

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	wallDB "github.com/arran4/wall/internal/db"
)

func TestCommentMetadataMigrationFrom30PreservesReceiptsAndRollsBack(t *testing.T) {
	files, e := wallDB.Migrations()
	if e != nil {
		t.Fatal(e)
	}
	entries, e := fs.ReadDir(files, ".")
	if e != nil {
		t.Fatal(e)
	}
	prior := fstest.MapFS{}
	for _, entry := range entries {
		n := entry.Name()
		if strings.HasSuffix(n, ".sql") && n < "00031_" {
			b, e := fs.ReadFile(files, n)
			if e != nil {
				t.Fatal(e)
			}
			prior[n] = &fstest.MapFile{Data: b}
		}
	}
	db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "wall.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if e = migrateStoreWith(db, prior); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO cards(id,title,status,namespace,external_id,created,updated,revision,next_actor) VALUES('original','original','inbox','','',1,2,1,'owner'); INSERT INTO posts(card_id,actor,author,body,private,created) VALUES('original','owner','Owner','historic comment',0,3)"); e != nil {
		t.Fatal(e)
	}
	for _, op := range []string{"update", "append", "schedule", "cancel_schedule", "card_reference", "card_evidence"} {
		if _, e = db.Exec("INSERT INTO mutation_receipts(actor,card_id,operation,event_id,digest,response) VALUES('owner','original',?,'event','digest',X'CAFE')", op); e != nil {
			t.Fatal(e)
		}
	}
	raw, e := fs.ReadFile(files, "00031_comment_metadata.sql")
	if e != nil {
		t.Fatal(e)
	}
	invalid := fstest.MapFS{}
	for n, v := range prior {
		invalid[n] = v
	}
	invalid["00031_comment_metadata.sql"] = &fstest.MapFile{Data: []byte(strings.Replace(string(raw), "-- +goose Down", "INSERT INTO post_labels VALUES(NULL,'invalid');\n-- +goose Down", 1))}
	if e = migrateStoreWith(db, invalid); e == nil {
		t.Fatal("invalid migration unexpectedly succeeded")
	}
	if n, e := countRename(db, "SELECT count(*) FROM sqlite_schema WHERE name='post_labels'"); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	if n, e := countRename(db, "SELECT count(*) FROM mutation_receipts WHERE response=X'CAFE'"); e != nil || n != 6 {
		t.Fatal(n, e)
	}
	if e = migrateStore(db); e != nil {
		t.Fatal(e)
	}
	if n, e := countRename(db, "SELECT count(*) FROM mutation_receipts WHERE response=X'CAFE'"); e != nil || n != 6 {
		t.Fatal(n, e)
	}
	if n, e := countRename(db, "SELECT count(*) FROM posts WHERE body='historic comment' AND owner_attention=0 AND owner_attention_ack=0"); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	if _, e = db.Exec("INSERT INTO mutation_receipts(actor,card_id,operation,event_id,digest,response) VALUES('owner','original','post_labels','event','digest',X'CAFE')"); e != nil {
		t.Fatal(e)
	}
	if e = migrateStoreWith(db, prior); e == nil {
		t.Fatal("unsafe downgrade accepted")
	}
	if n, e := countRename(db, "SELECT count(*) FROM mutation_receipts WHERE response=X'CAFE'"); e != nil || n != 7 {
		t.Fatal(n, e)
	}
	if n, e := countRename(db, "SELECT count(*) FROM pragma_foreign_key_check"); e != nil || n != 0 {
		t.Fatal(n, e)
	}
}
