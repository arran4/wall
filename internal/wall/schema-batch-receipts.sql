-- Rehearsal schema only. Integrate into the allocated Goose migration before production.
CREATE TABLE IF NOT EXISTS card_batch_receipts (
    actor TEXT NOT NULL REFERENCES agents(id),
    event_id TEXT NOT NULL,
    card_id TEXT NOT NULL REFERENCES cards(id),
    digest TEXT NOT NULL,
    response BLOB NOT NULL,
    PRIMARY KEY(actor,event_id)
);
