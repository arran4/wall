# Database development

Wall uses SQLite. Keep schema definitions in the existing ordered migration SQL files; sqlc reads those files directly rather than maintaining a separate schema copy. Add named static queries under `internal/db/queries`, and use the generated `internal/db/sqlc` package. Use `WithTx` for queries that participate in a transaction. Dynamic query-language filters may still construct parameterized SQL.

Regenerate code after changing queries or the schema:

```sh
go generate ./internal/db/...
go test ./...
```

The generator is pinned to sqlc v1.30.0. Commit the generated files rather than editing them by hand. CI checks for drift.

## Goose adoption checkpoint

This branch is not a release candidate. Its baseline version is a placeholder
immediately after the legacy schema used for the tests. Integrate all outstanding
legacy migrations first, update the ordered legacy list and schema inventory
verification (including additive tables), then choose the next unused version
for the baseline and regenerate sqlc. Historical schema files remain the
authoritative source; new numbered migrations go in `internal/db/migrations`.

For an existing or empty database, startup first verifies the legacy schema
against that historical SQL and checks foreign keys and the original cursor key.
The remaining legacy migrations, final schema verification, Goose history
initialization and legacy-format downgrade marker are committed together in a
single SQLite transaction. Already-applied legacy migrations are never replayed.
The Goose history starts with version 0 and the adopted baseline, not fabricated
Goose entries for migrations previously managed by Wall. The existing
`user_version` becomes a fixed marker; Goose owns every later version. Unknown
or incomplete history is rejected by older builds.

Take a stopped, verified database and application-data backup before starting an
image that adopts the baseline, including any SQLite WAL/SHM sidecars. Keep the
old image and exact Compose/config revision; don't run a pre-Goose binary
against the migrated database. To roll back, stop the new image and restore the
verified pre-upgrade backup and former image as a pair. Wall does not provide a
destructive Goose down command. Test the migration on a detached synthetic or
restored copy before a production rollout.
