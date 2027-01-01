-- +goose Up
-- Keep legacy relation IDs, group membership and revision-keyed receipts intact.
-- The target-only action rule has no artificial source card.
CREATE TABLE action_webhook_rules (
    id TEXT PRIMARY KEY,
    target_id TEXT NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
    creator TEXT NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision=1),
    guard_json TEXT NOT NULL,
    action_json TEXT NOT NULL,
    invalidation_json TEXT NOT NULL,
    created INTEGER NOT NULL,
    invalidated_at INTEGER,
    invalidated_reason TEXT NOT NULL DEFAULT ''
);
CREATE INDEX action_webhook_target ON action_webhook_rules(target_id);
CREATE TABLE rule_triggers (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL CHECK(kind IN ('source_becomes_matching','webhook')),
    relation_id INTEGER REFERENCES card_relations(id) ON DELETE CASCADE,
    action_rule_id TEXT REFERENCES action_webhook_rules(id) ON DELETE CASCADE,
    signing_key BLOB,
    display_label TEXT NOT NULL DEFAULT '',
    metadata_revision INTEGER NOT NULL DEFAULT 1 CHECK(metadata_revision>=1),
    expires INTEGER,
    revoked_at INTEGER,
    CHECK ((kind='source_becomes_matching' AND relation_id IS NOT NULL AND action_rule_id IS NULL AND signing_key IS NULL AND expires IS NULL) OR
           (kind='webhook' AND relation_id IS NULL AND action_rule_id IS NOT NULL AND signing_key IS NOT NULL AND length(signing_key)=32 AND expires IS NOT NULL AND expires>0))
);
-- The only permitted changes to issued definitions are lifetime state and
-- descriptive/expiry metadata. A new rule/key requires a new opaque binding.
-- +goose StatementBegin
CREATE TRIGGER action_webhook_rule_immutable BEFORE UPDATE OF id,target_id,creator,revision,guard_json,action_json,invalidation_json,created ON action_webhook_rules
BEGIN
  SELECT RAISE(ABORT,'action webhook rule definition is immutable');
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER rule_trigger_binding_immutable BEFORE UPDATE OF id,kind,relation_id,action_rule_id,signing_key ON rule_triggers
BEGIN
  SELECT RAISE(ABORT,'rule trigger binding is immutable');
END;
-- +goose StatementEnd
CREATE UNIQUE INDEX rule_triggers_relation ON rule_triggers(relation_id) WHERE relation_id IS NOT NULL;
CREATE INDEX rule_triggers_action ON rule_triggers(action_rule_id);
INSERT INTO rule_triggers(id,kind,relation_id)
SELECT 'relation:' || id, 'source_becomes_matching', id FROM card_relations;
-- +goose StatementBegin
CREATE TRIGGER rule_trigger_relation_insert AFTER INSERT ON card_relations
BEGIN
  INSERT INTO rule_triggers(id,kind,relation_id) VALUES('relation:' || NEW.id,'source_becomes_matching',NEW.id);
END;
-- +goose StatementEnd
CREATE TABLE action_webhook_creations (
    creator TEXT NOT NULL,
    target_id TEXT NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
    event_id TEXT NOT NULL,
    digest TEXT NOT NULL,
    hook_id TEXT NOT NULL REFERENCES rule_triggers(id) ON DELETE CASCADE,
    PRIMARY KEY(creator,target_id,event_id)
);
CREATE TABLE action_webhook_runs (
    hook_id TEXT NOT NULL REFERENCES rule_triggers(id) ON DELETE CASCADE,
    event_id TEXT NOT NULL,
    digest TEXT NOT NULL,
    outcome TEXT NOT NULL,
    guard_matched INTEGER NOT NULL,
    target_revision INTEGER NOT NULL,
    target_status TEXT NOT NULL,
    applied_count INTEGER NOT NULL,
    evidence_url TEXT NOT NULL DEFAULT '',
    created INTEGER NOT NULL,
    PRIMARY KEY(hook_id,event_id)
);
-- +goose Down
-- Refuse downgrade: dropping a live callback or history is destructive.
CREATE TEMP TABLE wall_refuse_webhook_downgrade (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_webhook_downgrade VALUES(0);
