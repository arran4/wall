package wall

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"reflect"

	wallDB "github.com/arran4/wall/internal/db"
	"github.com/pressly/goose/v3"
	goosedb "github.com/pressly/goose/v3/database"
)

// Frozen legacy migration chain. Goose owns subsequent migrations.
const legacySchemaVersion = 17
const gooseBaselineVersion = legacySchemaVersion + 1

var legacyMigrations = []string{
	schema, schemaV2, schemaV3, schemaV4, schemaV5, schemaV6, schemaV7,
	schemaV8, schemaV9, schemaV10, schemaV11, schemaV12, schemaV13, schemaV14, schemaV15, schemaV16, schemaCommentKind,
}

func applyLegacy(tx *sql.Tx, from, through int, scratch bool) error {
	for version := from + 1; version <= through; version++ {
		if version == 15 {
			if _, err := tx.Exec(schemaCardLinks); err != nil {
				return err
			}
			if err := migratePrimaryLinks(tx); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.Exec(legacyMigrations[version-1]); err != nil {
			return fmt.Errorf("legacy migration %d: %w", version, err)
		}
		if version == 4 {
			key := make([]byte, 32)
			if _, err := rand.Read(key); err != nil {
				return err
			}
			if _, err := tx.Exec("INSERT INTO change_cursor_key(id,secret) VALUES(1,?)", key); err != nil {
				return err
			}
		}
	}
	// These additive groups predated Goose; verify their exact schema if present.
	if !scratch {
		for _, ddl := range []string{schemaQueueSettings, schemaCardAssignments, schemaAttachmentStaging} {
			if _, err := tx.Exec(ddl); err != nil {
				return err
			}
		}
	}
	return nil
}

type schemaObject struct {
	Type, Name, Table, SQL string
}

// Compare the persisted schema against the original ordered SQL, rather than
// trusting user_version alone. Ignore SQLite's internal objects.
func schemaInventory(tx *sql.Tx) ([]schemaObject, error) {
	rows, err := tx.Query("SELECT type,name,tbl_name,COALESCE(sql,'') FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*' ORDER BY type,name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	objects := []schemaObject{}
	for rows.Next() {
		var obj schemaObject
		if err := rows.Scan(&obj.Type, &obj.Name, &obj.Table, &obj.SQL); err != nil {
			return nil, err
		}
		objects = append(objects, obj)
	}
	return objects, rows.Err()
}

func verifyLegacySchema(tx *sql.Tx, version int, requireAdditives, adopted bool) error {
	actual, err := schemaInventory(tx)
	if err != nil {
		return err
	}
	for i, obj := range actual {
		if adopted && obj.Name == "goose_db_version" && obj.Type == "table" {
			actual = append(actual[:i], actual[i+1:]...)
			break
		}
	}
	type group struct {
		sql   string
		names []string
	}
	groups := []group{
		{schemaQueueSettings, []string{"queue_settings"}},
		{schemaCardAssignments, []string{"card_assignments", "card_assignment_agent"}},
		{schemaAttachmentStaging, []string{"staged_attachments", "staged_attachment_chunks", "staged_attachment_expiry"}},
	}
	if version < 15 {
		groups = append(groups, group{schemaCardLinks, []string{"card_links", "card_primary_link"}})
	}
	var extra []string
	for _, g := range groups {
		present := false
		for _, obj := range actual {
			for _, name := range g.names {
				if obj.Name == name {
					present = true
				}
			}
		}
		if requireAdditives && !present {
			return fmt.Errorf("missing additive schema %s", g.names[0])
		}
		if present {
			extra = append(extra, g.sql)
		}
	}
	scratch, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return err
	}
	defer scratch.Close()
	scratch.SetMaxOpenConns(1)
	expectedTx, err := scratch.Begin()
	if err != nil {
		return err
	}
	defer expectedTx.Rollback()
	if err := applyLegacy(expectedTx, 0, version, true); err != nil {
		return err
	}
	for _, ddl := range extra {
		if _, err := expectedTx.Exec(ddl); err != nil {
			return err
		}
	}
	expected, err := schemaInventory(expectedTx)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(actual, expected) {
		return fmt.Errorf("schema does not match legacy version %d; restore or inspect before migrating", version)
	}
	if version >= 4 {
		var count int
		if err := tx.QueryRow("SELECT count(*) FROM change_cursor_key WHERE id=1 AND length(secret)=32").Scan(&count); err != nil {
			return err
		}
		if count != 1 {
			return fmt.Errorf("missing original change cursor key")
		}
	}
	rows, err := tx.Query("PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		return fmt.Errorf("foreign key integrity check failed")
	}
	return rows.Err()
}

func migrateStore(db *sql.DB) error {
	files, err := wallDB.Migrations()
	if err != nil {
		return err
	}
	return migrateStoreWith(db, files)
}

func migrateStoreWith(db *sql.DB, files fs.FS) error {
	if _, err := db.Exec("PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;"); err != nil {
		return err
	}
	ctx := context.Background()
	history, err := goosedb.NewStore(goosedb.DialectSQLite3, "goose_db_version")
	if err != nil {
		return err
	}
	// The baseline cannot be replayed or downgraded. Future migrations belong
	// to Goose, after the legacy baseline, not the legacy loop.
	refuse := &goose.GoFunc{RunTx: func(context.Context, *sql.Tx) error {
		return fmt.Errorf("the legacy baseline may only be adopted by Wall")
	}}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, files, goose.WithGoMigrations(goose.NewGoMigration(gooseBaselineVersion, refuse, refuse)))
	if err != nil {
		return err
	}
	sources := provider.ListSources()
	if len(sources) == 0 || sources[0].Version != gooseBaselineVersion {
		return fmt.Errorf("Goose migrations must follow the legacy baseline")
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version < 0 || version > gooseBaselineVersion {
		return fmt.Errorf("unsupported schema %d", version)
	}
	if version < gooseBaselineVersion {
		if err := verifyLegacySchema(tx, version, false, false); err != nil {
			return err
		}
		if err := applyLegacy(tx, version, legacySchemaVersion, false); err != nil {
			return err
		}
		if err := verifyLegacySchema(tx, legacySchemaVersion, true, false); err != nil {
			return err
		}
		// Adopt, don't replay: the legacy migrations predate Goose. Both the
		// history and downgrade marker are committed with the verified schema.
		if err := history.CreateVersionTable(ctx, tx); err != nil {
			return err
		}
		for _, v := range []int64{0, gooseBaselineVersion} {
			if err := history.Insert(ctx, tx, goosedb.InsertRequest{Version: v}); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", gooseBaselineVersion)); err != nil {
			return err
		}
	} else {
		entries, err := history.ListMigrations(ctx, tx)
		if err != nil {
			return err
		}
		// Goose history is authoritative after adoption. The PRAGMA is now
		// merely a permanent marker that prevents pre-Goose binaries opening
		// this database. Refuse an unknown or incomplete migration history.
		if len(entries) < 2 || len(entries) > len(sources)+1 ||
			entries[len(entries)-1].Version != 0 || !entries[len(entries)-1].IsApplied {
			return fmt.Errorf("Goose history does not match the supported migrations")
		}
		for i := 0; i < len(entries)-1; i++ {
			entry := entries[len(entries)-2-i]
			if entry.Version != sources[i].Version || !entry.IsApplied {
				return fmt.Errorf("Goose history contains an unsupported or missing migration")
			}
		}
		if len(entries) == 2 {
			if err := verifyLegacySchema(tx, legacySchemaVersion, true, true); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	current, err := provider.GetDBVersion(ctx)
	if err != nil {
		return err
	}
	for _, source := range sources {
		if source.Version <= current {
			continue
		}
		if err := applyGooseVersion(ctx, db, provider, source.Version, source.Version == 21 || source.Version == 25 || source.Version == 28); err != nil {
			return err
		}
	}
	return nil
}

// A referenced-table rebuild needs foreign_keys disabled before the Goose
// transaction. Only designated migrations use this path; it must check
// pragma_foreign_key_check inside its transaction before history is recorded.
func applyGooseVersion(ctx context.Context, db *sql.DB, provider *goose.Provider, version int64, rebuild bool) (err error) {
	if !rebuild {
		_, err = provider.ApplyVersion(ctx, version, true)
		return err
	}
	defer func() {
		_, restore := db.ExecContext(context.Background(), "PRAGMA foreign_keys=ON")
		var enabled int
		if restore == nil {
			restore = db.QueryRowContext(context.Background(), "PRAGMA foreign_keys").Scan(&enabled)
			if restore == nil && enabled != 1 {
				restore = fmt.Errorf("foreign key enforcement not restored")
			}
		}
		err = errors.Join(err, restore)
	}()
	if _, err = db.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
		return err
	}
	var enabled int
	if err = db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&enabled); err != nil {
		return err
	}
	if enabled != 0 {
		return fmt.Errorf("foreign key enforcement could not be disabled for rebuild")
	}
	_, err = provider.ApplyVersion(ctx, version, true)
	if err != nil {
		return err
	}
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		return fmt.Errorf("foreign key check failed after migration %d", version)
	}
	return rows.Err()
}
