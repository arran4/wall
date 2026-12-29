ALTER TABLE card_relations ADD COLUMN creator TEXT REFERENCES agents(id);
CREATE TABLE relation_create_receipts (
    actor TEXT NOT NULL REFERENCES agents(id),
    event_id TEXT NOT NULL,
    digest TEXT NOT NULL,
    rule_id INTEGER NOT NULL REFERENCES card_relations(id),
    PRIMARY KEY(actor,event_id)
);
PRAGMA user_version=16;
