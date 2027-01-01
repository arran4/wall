package wall

import (
	"database/sql"
	"encoding/json"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	wallDB "github.com/arran4/wall/internal/db"
)

func TestActiveInboxPresetMigrationPreservesCustomFilters(t *testing.T) {
	files, err := wallDB.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		t.Fatal(err)
	}
	previous := fstest.MapFS{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") || name >= "00052_" {
			continue
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			t.Fatal(err)
		}
		previous[name] = &fstest.MapFile{Data: data}
	}
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "wall.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err = migrateStoreWith(db, previous); err != nil {
		t.Fatal(err)
	}

	const oldQuery = formerInboxQuery
	fixedQuery, err := queueViewSearch("inbox", "")
	if err != nil || fixedQuery != activeInboxQuery {
		t.Fatal(fixedQuery, err)
	}
	legacy := QueueShortcut{Name: "Inbox", View: "all", Search: oldQuery}
	stable := legacy
	stable.ID, stable.Revision = strings.Repeat("a", 32), 5
	custom := QueueShortcut{Name: "Inbox", View: "all", Search: `=AND(NOT(status("done")) OR(actionfor("owner") attentionfor("owner")) Tag("project:custom"))`}
	renamed := legacy
	renamed.Name = "All notices"
	extra := legacy
	extra.Tags = "project:custom"
	extraLabel := legacy
	extraLabel.Labels = "project:custom"
	customCase := legacy
	customCase.Search = `=AND(NOT(Status(done)) OR(ActionFor(owner) AttentionFor(owner)))`
	oldOld := legacy
	oldOld.Search = `=OR(actionfor("owner") attentionfor("owner"))`
	// These exact former formulas with changed names, metadata or syntax
	// are user preferences, including the deliberately restored pre-v50 query.
	rows := []QueueShortcut{renamed, stable, custom, extra, legacy, extraLabel, customCase, oldOld}
	insert := func(key string, rows []QueueShortcut) {
		t.Helper()
		data, err := json.Marshal(rows)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("INSERT OR REPLACE INTO queue_settings(principal,shortcuts) VALUES(?,?)", key, string(data)); err != nil {
			t.Fatal(err)
		}
	}
	read := func(key string) []QueueShortcut {
		t.Helper()
		var raw string
		if err := db.QueryRow("SELECT shortcuts FROM queue_settings WHERE principal=?", key).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var got []QueueShortcut
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	insert("a", rows)
	insert("b", []QueueShortcut{custom, renamed})
	insert("c", []QueueShortcut{stable})
	insert("a:group-shortcuts", []QueueShortcut{legacy})
	if err = migrateStoreWith(db, files); err != nil {
		t.Fatal(err)
	}
	want := append([]QueueShortcut(nil), rows...)
	want[1].Search, want[1].Revision = fixedQuery, 6
	want[4].Search = fixedQuery
	if got := read("a"); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
	if got := read("b"); !reflect.DeepEqual(got, []QueueShortcut{custom, renamed}) {
		t.Fatal(got)
	}
	wantStable := stable
	wantStable.Search, wantStable.Revision = fixedQuery, 6
	if got := read("c"); !reflect.DeepEqual(got, []QueueShortcut{wantStable}) {
		t.Fatal(got)
	}
	if got := read("a:group-shortcuts"); !reflect.DeepEqual(got, []QueueShortcut{legacy}) {
		t.Fatal(got)
	}
	// A later deliberate edit of the former formula is not silently undone.
	insert("a", []QueueShortcut{legacy})
	if err = migrateStoreWith(db, files); err != nil {
		t.Fatal(err)
	}
	if got := read("a"); !reflect.DeepEqual(got, []QueueShortcut{legacy}) {
		t.Fatal(got)
	}
}
