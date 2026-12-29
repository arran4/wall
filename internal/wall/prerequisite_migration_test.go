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

func TestPrerequisiteMigrationPreservesGranularRules(t *testing.T) {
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
		if !strings.HasSuffix(name, ".sql") || name >= "00026_" {
			continue
		}
		content, e := fs.ReadFile(files, name)
		if e != nil {
			t.Fatal(e)
		}
		previous[name] = &fstest.MapFile{Data: content}
	}
	migration, e := fs.ReadFile(files, "00026_prerequisite_groups.sql")
	if e != nil {
		t.Fatal(e)
	}
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "preserve", true: "rollback"}[fail], func(t *testing.T) {
			db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "wall.sqlite"))
			if e != nil {
				t.Fatal(e)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			if e = migrateStoreWith(db, previous); e != nil {
				t.Fatal(e)
			}
			_, e = db.Exec(`
INSERT INTO cards(id,title,status,namespace,external_id,created,updated,revision,next_actor) VALUES('a','A','done','','',1,2,3,'none'),('b','B','blocked','','',1,2,1,'owner');
INSERT INTO card_relations(id,source_id,target_id,condition_json,target_condition_json,action_json) VALUES(19,'a','b','{"status":"done"}','{"status":"blocked"}','{"status":"inbox"}');
INSERT INTO relation_runs(rule_id,source_revision,target_revision,outcome,created) VALUES(19,3,1,'scope_denied',2);
`)
			if e != nil {
				t.Fatal(e)
			}
			candidate := fstest.MapFS{}
			for k, v := range previous {
				candidate[k] = v
			}
			content := string(migration)
			if fail {
				content = strings.Replace(content, "-- +goose Down", "INSERT INTO relation_groups(id,target_id,action_json) VALUES('invalid','missing','{}');\n-- +goose Down", 1)
			}
			candidate["00026_prerequisite_groups.sql"] = &fstest.MapFile{Data: []byte(content)}
			e = migrateStoreWith(db, candidate)
			if (e != nil) != fail {
				t.Fatal(e)
			}
			var condition, guard, action, outcome string
			var id int
			e = db.QueryRow("SELECT r.id,r.condition_json,r.target_condition_json,r.action_json,rr.outcome FROM card_relations r JOIN relation_runs rr ON rr.rule_id=r.id").Scan(&id, &condition, &guard, &action, &outcome)
			if e != nil || id != 19 || condition != `{"status":"done"}` || guard != `{"status":"blocked"}` || action != `{"status":"inbox"}` || outcome != "scope_denied" {
				t.Fatal(id, condition, guard, action, outcome, e)
			}
			var n int
			if e = db.QueryRow("SELECT count(*) FROM goose_db_version WHERE version_id=26").Scan(&n); e != nil || n != map[bool]int{false: 1, true: 0}[fail] {
				t.Fatal(n, e)
			}
			if e = db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='relation_groups'").Scan(&n); e != nil || n != map[bool]int{false: 1, true: 0}[fail] {
				t.Fatal(n, e)
			}
			if !fail {
				var group sql.NullString
				if e = db.QueryRow("SELECT group_id FROM card_relations WHERE id=19").Scan(&group); e != nil || group.Valid {
					t.Fatal(group, e)
				}
			}
		})
	}
}
