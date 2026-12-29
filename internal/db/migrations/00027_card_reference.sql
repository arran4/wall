-- +goose Up
CREATE TABLE card_reference_revisions (
    card_id TEXT NOT NULL REFERENCES cards(id),
    revision INTEGER NOT NULL CHECK(revision>0),
    description TEXT NOT NULL,
    body TEXT NOT NULL,
    updated INTEGER NOT NULL,
    actor TEXT NOT NULL,
    author TEXT NOT NULL,
    PRIMARY KEY(card_id,revision)
);
CREATE INDEX card_reference_actor ON card_reference_revisions(actor);

-- Extend the existing receipt ledger without discarding historical responses.
CREATE TABLE mutation_receipts_v27 (
    actor TEXT NOT NULL,
    card_id TEXT NOT NULL REFERENCES cards(id),
    operation TEXT NOT NULL CHECK(operation IN ('update','append','schedule','cancel_schedule','card_reference')),
    event_id TEXT NOT NULL,
    digest TEXT NOT NULL,
    response BLOB NOT NULL,
    PRIMARY KEY(actor,card_id,operation,event_id)
);
INSERT INTO mutation_receipts_v27 SELECT actor,card_id,operation,event_id,digest,response FROM mutation_receipts;
DROP TABLE mutation_receipts;
ALTER TABLE mutation_receipts_v27 RENAME TO mutation_receipts;

-- +goose Down
-- Reference history cannot be discarded during downgrade; restore backup.
CREATE TEMP TABLE wall_refuse_card_reference_downgrade (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_card_reference_downgrade VALUES(0);
