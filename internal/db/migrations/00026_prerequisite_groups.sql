-- +goose Up
-- A group holds shared action and release provenance; its members are the
-- existing graph edges, not a second dependency list or independent scheduler.
CREATE TABLE relation_groups (
 id TEXT PRIMARY KEY,
 target_id TEXT NOT NULL REFERENCES cards(id),
 creator TEXT REFERENCES agents(id),
 action_json TEXT NOT NULL,
 active INTEGER NOT NULL DEFAULT 1 CHECK(active IN (0,1)),
 released_revision INTEGER,
 overridden_revision INTEGER
);
CREATE UNIQUE INDEX relation_group_target ON relation_groups(target_id) WHERE active=1;
ALTER TABLE card_relations ADD COLUMN group_id TEXT REFERENCES relation_groups(id);
CREATE INDEX relation_group_members ON card_relations(group_id,enabled,id);

-- +goose Down
-- Restore the pre-upgrade database to retain group and member provenance.
CREATE TEMP TABLE wall_refuse_prerequisite_downgrade (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_prerequisite_downgrade VALUES(0);
