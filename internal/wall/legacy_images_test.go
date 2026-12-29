package wall

import (
	"bytes"
	"database/sql"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func legacyImageFixture(t *testing.T, file string, collision bool) []byte {
	t.Helper()
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, ddl := range []string{schema, schemaV2, schemaV3, schemaV4, schemaV5, schemaV6, schemaV7, schemaV8, schemaV9, schemaV10, schemaQueueSettings, schemaV11, schemaV12, schemaV13} {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("INSERT INTO change_cursor_key VALUES(1,randomblob(32)); INSERT INTO agents(id,name,token_hash) VALUES('a','Agent','hash-a'),('b','Peer','hash-b'); INSERT INTO cards(id,title,status,link,namespace,external_id,created,updated) VALUES('old','Legacy','inbox','','','',1,1); INSERT INTO tags VALUES('old','pilot:one'); INSERT INTO agent_tags VALUES('a','pilot:one'),('b','pilot:one'); INSERT INTO posts VALUES(42,'old','a','Agent','![image](attachment:old.png)',1,1)"); err != nil {
		t.Fatal(err)
	}
	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	// Valid raster header and >2 chunks; the old API accepted trailing bytes.
	imageBytes.Write(bytes.Repeat([]byte{0x19, 0xc2, 0xe3}, attachmentChunkBytes))
	data := imageBytes.Bytes()
	if _, err := db.Exec("INSERT INTO images VALUES('legacy-id',42,'image/png','old.png',?)", data); err != nil {
		t.Fatal(err)
	}
	fileID := "general-id"
	if collision {
		fileID = "legacy-id"
	}
	if _, err := db.Exec("INSERT INTO attachments(id,post_id,name,mime,size) VALUES(?,42,'text.log','application/octet-stream',3);", fileID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO attachment_chunks VALUES(?,0,x'010203')", fileID); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestLegacyImagesMigrationAndRestore(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "old.sqlite")
	expected := legacyImageFixture(t, source, false)
	original, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(dir, "restored.sqlite")
	if err := os.WriteFile(restored, original, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", restored)
	if err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(db)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []Principal{owner, {ID: "a", Name: "Agent"}} {
		ref, data, err := store.Image(p, "legacy-id")
		if err != nil || ref.ID != "legacy-id" || ref.Name != "old.png" || ref.MIME != "image/png" || ref.URL != "/images/legacy-id" || !bytes.Equal(expected, data) {
			t.Fatal(ref, err)
		}
		thread, err := store.Get(p, "old", 0, 100)
		if err != nil || len(thread.Posts) != 1 || len(thread.Posts[0].Images) != 1 || len(thread.Posts[0].Attachments) != 1 || thread.Posts[0].Images[0].ID != "legacy-id" || thread.Posts[0].Attachments[0].ID != "general-id" {
			t.Fatal(thread, err)
		}
	}
	if _, _, err := store.Image(Principal{ID: "b", Name: "Peer"}, "legacy-id"); !errors.Is(err, ErrNotFound) {
		t.Fatal("private image disclosed:", err)
	}
	if _, f, err := store.spoolAttachment(owner, "legacy-id"); !errors.Is(err, ErrNotFound) {
		if f != nil {
			f.Close()
			os.Remove(f.Name())
		}
		t.Fatal("new attachment alias created:", err)
	}
	ref, general, err := store.spoolAttachment(owner, "general-id")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(general.Name())
	fileBytes, err := io.ReadAll(general)
	general.Close()
	if err != nil || ref.MIME != "application/octet-stream" || !bytes.Equal(fileBytes, []byte{1, 2, 3}) {
		t.Fatal("general attachment altered", ref, err)
	}
	var images, chunks int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='images'").Scan(&images); err != nil || images != 0 {
		t.Fatal(images, err)
	}
	if err := db.QueryRow("SELECT count(*) FROM attachment_chunks WHERE attachment_id='legacy-id'").Scan(&chunks); err != nil || chunks != 4 {
		t.Fatal(chunks, err)
	}
	post, err := store.AppendEvent(Principal{ID: "a", Name: "Agent"}, "old", "new", true, []ImageInput{{"new.png", expected}}, "legacy:new")
	if err != nil || len(post.Images) != 1 || len(post.Attachments) != 0 {
		t.Fatal(post, err)
	}
	replay, err := store.AppendEvent(Principal{ID: "a", Name: "Agent"}, "old", "new", true, []ImageInput{{"new.png", expected}}, "legacy:new")
	if err != nil || replay.ID != post.ID || replay.Images[0].ID != post.Images[0].ID {
		t.Fatal(replay, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	// A stopped backup copied independently remains byte-exact and intact.
	after, err := os.ReadFile(source)
	if err != nil || !bytes.Equal(original, after) {
		t.Fatal("backup changed", err)
	}
	again, err := sql.Open("sqlite", restored)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenStore(again)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	_, data, err := reopened.Image(owner, "legacy-id")
	if err != nil || !bytes.Equal(expected, data) {
		t.Fatal("restart failed", err)
	}
}

func TestLegacyImageCollisionRefusesWithoutLoss(t *testing.T) {
	file := filepath.Join(t.TempDir(), "old.sqlite")
	data := legacyImageFixture(t, file, true)
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := OpenStore(db); err == nil {
		t.Fatal("accepted cross-representation ID conflict")
	}
	var old, chunk []byte
	if err := db.QueryRow("SELECT data FROM images WHERE id='legacy-id'").Scan(&old); err != nil || !bytes.Equal(data, old) {
		t.Fatal("legacy image lost", err)
	}
	if err := db.QueryRow("SELECT data FROM attachment_chunks WHERE attachment_id='legacy-id' AND chunk_no=0").Scan(&chunk); err != nil || !bytes.Equal(chunk, []byte{1, 2, 3}) {
		t.Fatal("general file lost", err)
	}
	var column int
	if err := db.QueryRow("SELECT count(*) FROM pragma_table_info('attachments') WHERE name='legacy_image'").Scan(&column); err != nil || column != 0 {
		t.Fatal("partial schema change", column, err)
	}
}

func TestLegacyImageUnexpectedStorageClassRefuses(t *testing.T) {
	file := filepath.Join(t.TempDir(), "old.sqlite")
	legacyImageFixture(t, file, false)
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE images SET data='not a blob' WHERE id='legacy-id'"); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(db); err == nil {
		t.Fatal("accepted unexpected SQLite image storage class")
	}
	var text, kind string
	if err := db.QueryRow("SELECT data,typeof(data) FROM images WHERE id='legacy-id'").Scan(&text, &kind); err != nil || text != "not a blob" || kind != "text" {
		t.Fatal(text, kind, err)
	}
}
