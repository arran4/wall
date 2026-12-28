CREATE TABLE card_labels (card_id TEXT NOT NULL REFERENCES cards(id), label TEXT NOT NULL, PRIMARY KEY(card_id,label));
CREATE TABLE card_relations (
 id INTEGER PRIMARY KEY,
 source_id TEXT NOT NULL REFERENCES cards(id),
 target_id TEXT NOT NULL REFERENCES cards(id),
 condition_json TEXT NOT NULL,
 target_condition_json TEXT NOT NULL,
 action_json TEXT NOT NULL,
 enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)),
 CHECK(source_id<>target_id)
);
CREATE INDEX relation_source ON card_relations(source_id,enabled);
CREATE INDEX relation_target ON card_relations(target_id,enabled);
CREATE TABLE relation_runs (
 rule_id INTEGER NOT NULL REFERENCES card_relations(id),
 source_revision INTEGER NOT NULL,
 target_revision INTEGER NOT NULL,
 outcome TEXT NOT NULL,
 created INTEGER NOT NULL,
 PRIMARY KEY(rule_id,source_revision)
);
PRAGMA user_version=5;
