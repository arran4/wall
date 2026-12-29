-- +goose Up
CREATE TABLE card_batch_receipts (
    actor TEXT NOT NULL REFERENCES agents(id),
    event_id TEXT NOT NULL,
    card_id TEXT NOT NULL REFERENCES cards(id),
    digest TEXT NOT NULL,
    response BLOB NOT NULL,
    PRIMARY KEY(actor,event_id)
);

-- +goose Down
-- Restore the complete pre-upgrade database backup to preserve mutation receipts.
CREATE TEMP TABLE wall_refuse_batch_downgrade (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_batch_downgrade VALUES(0);
