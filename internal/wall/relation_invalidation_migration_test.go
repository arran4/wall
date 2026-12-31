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

func TestRelationInvalidationMigrationKeepsRulesAndHistory(t *testing.T) {
	files, e := wallDB.Migrations()
	if e != nil {
		t.Fatal(e)
	}
	entries, e := fs.ReadDir(files, ".")
	if e != nil {
		t.Fatal(e)
	}
	previous := fstest.MapFS{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") || name >= "00047_" {
			continue
		}
		data, e := fs.ReadFile(files, name)
		if e != nil {
			t.Fatal(e)
		}
		previous[name] = &fstest.MapFile{Data: data}
	}
	migration, e := fs.ReadFile(files, "00047_relation_invalidation.sql")
	if e != nil {
		t.Fatal(e)
	}
	db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "wall.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if e = migrateStoreWith(db, previous); e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`INSERT INTO cards(id,title,status,namespace,external_id,created,updated,revision,next_actor) VALUES('a','A','done','','',1,2,3,'none'),('b','B','inbox','','',1,2,2,'owner'); INSERT INTO card_relations(id,source_id,target_id,condition_json,target_condition_json,action_json) VALUES(19,'a','b','{"status":"done"}','{"status":"blocked"}','{"status":"inbox"}'); INSERT INTO relation_runs(rule_id,source_revision,target_revision,outcome,created) VALUES(19,3,2,'applied',2);`)
	if e != nil {
		t.Fatal(e)
	}
	previous["00047_relation_invalidation.sql"] = &fstest.MapFile{Data: migration}
	if e = migrateStoreWith(db, previous); e != nil {
		t.Fatal(e)
	}
	var enabled int
	var policy, outcome string
	var stamp sql.NullInt64
	e = db.QueryRow("SELECT r.enabled,r.invalidation_json,r.invalidated_at,rr.outcome FROM card_relations r JOIN relation_runs rr ON r.id=rr.rule_id WHERE r.id=19").Scan(&enabled, &policy, &stamp, &outcome)
	if e != nil || enabled != 1 || policy != "{}" || stamp.Valid || outcome != "applied" {
		t.Fatal(enabled, policy, stamp, outcome, e)
	}
}
