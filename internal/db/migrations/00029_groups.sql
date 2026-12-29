-- +goose Up
CREATE TABLE card_groups (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT '',
    query TEXT NOT NULL,
    note_label TEXT NOT NULL DEFAULT '',
    share_tag TEXT NOT NULL DEFAULT '',
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0)
);
CREATE TABLE card_group_edges (
    parent_id TEXT NOT NULL REFERENCES card_groups(id) ON DELETE CASCADE,
    child_id TEXT NOT NULL REFERENCES card_groups(id) ON DELETE CASCADE,
    mode TEXT NOT NULL CHECK(mode IN ('union','intersection')),
    PRIMARY KEY(parent_id,child_id),
    CHECK(parent_id<>child_id)
);
CREATE INDEX card_group_edges_child ON card_group_edges(child_id);
-- +goose Down
CREATE TEMP TABLE wall_refuse_group_downgrade (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_group_downgrade VALUES(0);
