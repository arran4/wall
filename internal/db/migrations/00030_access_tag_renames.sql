-- +goose Up
-- A namespace is immutable external identity, not a permission. Reserve both
-- historical and current spellings; only current_tag is a live access tag.
CREATE TABLE access_tag_aliases (
 alias TEXT PRIMARY KEY,
 namespace TEXT NOT NULL CHECK(namespace<>''),
 current_tag TEXT NOT NULL CHECK(current_tag<>''),
 CHECK(alias<>'')
);
CREATE INDEX access_tag_alias_namespace ON access_tag_aliases(namespace);
CREATE TABLE access_tag_rename_events (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 source TEXT NOT NULL,
 destination TEXT NOT NULL,
 snapshot TEXT NOT NULL UNIQUE,
 created INTEGER NOT NULL,
 CHECK(source<>destination)
);
-- +goose Down
CREATE TEMP TABLE wall_refuse_tag_rename_downgrade (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_tag_rename_downgrade VALUES(0);
