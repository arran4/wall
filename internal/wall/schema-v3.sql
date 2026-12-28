ALTER TABLE cards ADD COLUMN revision INTEGER NOT NULL DEFAULT 1 CHECK(revision > 0);
CREATE TABLE mutation_receipts (
    actor TEXT NOT NULL,
    card_id TEXT NOT NULL REFERENCES cards(id),
    operation TEXT NOT NULL CHECK(operation IN ('update','append')),
    event_id TEXT NOT NULL,
    digest TEXT NOT NULL,
    response BLOB NOT NULL,
    PRIMARY KEY(actor,card_id,operation,event_id)
);
PRAGMA user_version=3;
