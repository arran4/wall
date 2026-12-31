-- +goose Up
-- Extend the existing typed receipt vocabulary without changing any prior value.
CREATE TABLE mutation_receipts_v39 (
 actor TEXT NOT NULL,
 card_id TEXT NOT NULL REFERENCES cards(id),
 operation TEXT NOT NULL CHECK(operation IN ('update','append','schedule','cancel_schedule','card_reference','card_evidence','post_labels','relation_create')),
 event_id TEXT NOT NULL,
 digest TEXT NOT NULL,
 response BLOB NOT NULL,
 PRIMARY KEY(actor,card_id,operation,event_id)
);
INSERT INTO mutation_receipts_v39 SELECT actor,card_id,operation,event_id,digest,response FROM mutation_receipts;
DROP TABLE mutation_receipts;
ALTER TABLE mutation_receipts_v39 RENAME TO mutation_receipts;

-- +goose Down
-- Never discard a successful rule creation's receipt.
CREATE TEMP TABLE wall_refuse_rule_receipts_downgrade(ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_rule_receipts_downgrade VALUES(0);
