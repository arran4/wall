-- +goose Up
-- Automatic invalidation is opt-in. Historical definitions and run rows remain.
ALTER TABLE card_relations ADD COLUMN invalidation_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE card_relations ADD COLUMN invalidated_at INTEGER;
ALTER TABLE card_relations ADD COLUMN invalidated_reason TEXT;
ALTER TABLE card_relations ADD COLUMN invalidated_card_id TEXT REFERENCES cards(id);
ALTER TABLE card_relations ADD COLUMN invalidated_revision INTEGER;

-- +goose Down
-- Downgrade would drop audit provenance of terminal rules.
CREATE TEMP TABLE wall_refuse_relation_invalidation_downgrade (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_relation_invalidation_downgrade VALUES(0);
