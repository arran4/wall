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
## Legacy image compatibility

Images from the original `images` table and newly submitted MCP `images`
are stored as canonical attachment chunks. Their original IDs, names, MIME
types, post ownership and `/images/{id}` URLs are retained. The compatibility
projection remains distinct from general-file attachments in the post API;
there is no second stored copy of the image.

Migration verifies exact metadata and each chunk against the legacy bytes
before removing the old table. An ID collision, invalid legacy storage class
or incomplete copy aborts the migration rather than discarding data. The
pre-upgrade backup must be retained; downgrading requires restoring it, not
running an irreversible migration backwards.

## Owner integrity diagnostics

Open Settings → Integrity & diagnostics (`/settings/integrity`). The old schedule integrity URL (`/settings/schedules`) continues to open the Schedules filter. The report is a bounded, read-only snapshot of the signed-in account, with exact recorded IDs, card links, check time in the account time zone, actual and expected state, and copyable findings. Overview checks timers, assignment anchors and write eligibility, card/post and attachment references, rule endpoints and migration history. Choose Database explicitly for SQLite quick-check and foreign-key diagnostics; the quick check is not a complete index verification. The report distinguishes partial/truncated checks from a clean result; select the relevant filter to narrow the check. No error causes automatic timer replay, grant changes or deletion. Use existing explicit card/agent/rule controls for reviewed remediation, and preserve a backup before an operator database repair. An unidentified legacy timer remains a review-required timer with its original timestamp and no invented destination.
