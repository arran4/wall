# Database development

Wall uses SQLite. Keep schema definitions in the existing ordered migration SQL files; sqlc reads those files directly rather than maintaining a separate schema copy. Add named static queries under `internal/db/queries`, and use the generated `internal/db/sqlc` package. Use `WithTx` for queries that participate in a transaction. Dynamic query-language filters may still construct parameterized SQL.

Regenerate code after changing queries or the schema:

```sh
go generate ./internal/db/...
go test ./...
```

The generator is pinned to sqlc v1.30.0. Commit the generated files rather than editing them by hand. CI checks for drift.

## Goose migration and recovery

Wall adopts verified legacy schemas (versions 0–17) into Goose history without
replaying already-applied migrations. The baseline and legacy downgrade marker
are committed together with outstanding legacy migrations. Goose owns versions
after 18; older binaries refuse unknown schema/history. New migration SQL lives
in internal/db/migrations and is included directly in the sqlc schema inventory.

Stop Wall and retain a verified database/application-data backup, including any
SQLite sidecars, before upgrading across the boundary. Restore the original
backup and image together if rollback is needed; never run an older image
against the migrated database. The app does not expose destructive down commands.
