# Database development

Wall uses SQLite. Keep schema definitions in the existing ordered migration SQL files; sqlc reads those files directly rather than maintaining a separate schema copy. Add named static queries under `internal/db/queries`, and use the generated `internal/db/sqlc` package. Use `WithTx` for queries that participate in a transaction. Dynamic query-language filters may still construct parameterized SQL.

Regenerate code after changing queries or the schema:

```sh
go generate ./internal/db/...
go test ./...
```

The generator is pinned to sqlc v1.30.0. Commit the generated files rather than editing them by hand. CI checks for drift.
