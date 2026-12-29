-- +goose Up
-- Runner has disabled foreign keys outside the transaction for this migration
-- only. Child tables still refer to cards; never drop a parent with foreign
-- keys enabled. Preserve IDs and all existing metadata without new history.
CREATE TABLE cards_v21 (
 id TEXT PRIMARY KEY,
 title TEXT NOT NULL,
 status TEXT NOT NULL CHECK(status IN ('inbox','blocked','scheduled','hold','planned','backlog','done','abandoned','failed')),
 namespace TEXT NOT NULL,
 external_id TEXT NOT NULL,
 created INTEGER NOT NULL,
 updated INTEGER NOT NULL,
 defer_until INTEGER NOT NULL DEFAULT 0,
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
 next_actor TEXT NOT NULL DEFAULT 'owner' CHECK(next_actor IN ('owner','assigned_agent','none'))
);
INSERT INTO cards_v21(id,title,status,namespace,external_id,created,updated,defer_until,revision,next_actor)
 SELECT id,title,status,namespace,external_id,created,updated,defer_until,revision,
 CASE WHEN status='done' THEN 'none' ELSE 'owner' END FROM cards;
CREATE TEMP TABLE wall_v21_card_count(ok INTEGER CHECK(ok=1));
INSERT INTO wall_v21_card_count SELECT (SELECT count(*) FROM cards)=(SELECT count(*) FROM cards_v21);
DROP TABLE wall_v21_card_count;
DROP TABLE cards;
ALTER TABLE cards_v21 RENAME TO cards;
CREATE UNIQUE INDEX card_external ON cards(namespace,external_id) WHERE external_id!='';
CREATE INDEX card_updated ON cards(updated DESC,id);
CREATE INDEX card_action_state ON cards(status,next_actor,updated DESC,id);
ALTER TABLE posts ADD COLUMN intended_actor TEXT CHECK(intended_actor IS NULL OR (kind='action' AND intended_actor IN ('owner','assigned_agent')));
CREATE TABLE card_status_history (
 id INTEGER PRIMARY KEY,
 card_id TEXT NOT NULL REFERENCES cards(id),
 from_status TEXT NOT NULL,
 to_status TEXT NOT NULL,
 revision INTEGER NOT NULL CHECK(revision>0),
 actor TEXT NOT NULL,
 source TEXT NOT NULL CHECK(source IN ('manual','rule','resource','comment','schedule')),
 reason TEXT NOT NULL DEFAULT '',
 created INTEGER NOT NULL,
 UNIQUE(card_id,revision)
);
CREATE INDEX card_status_history_card ON card_status_history(card_id,id DESC);
CREATE TEMP TABLE wall_v21_fk_check(ok INTEGER CHECK(ok=1));
INSERT INTO wall_v21_fk_check SELECT NOT EXISTS(SELECT 1 FROM pragma_foreign_key_check);
DROP TABLE wall_v21_fk_check;

-- +goose Down
-- Restore the complete pre-upgrade database backup; new states/audit cannot safely downgrade.
CREATE TEMP TABLE wall_refuse_status_downgrade (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_status_downgrade VALUES(0);
