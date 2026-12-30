-- +goose Up
CREATE TABLE owner_cli_tokens (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 token_hash TEXT NOT NULL UNIQUE,
 card_id TEXT REFERENCES cards(id),
 created_ms INTEGER NOT NULL,
 expires_ms INTEGER NOT NULL CHECK(expires_ms>created_ms),
 revoked_ms INTEGER
);
-- Receipts and provenance survive credential revocation. The actor of the
-- post remains the real owner; this table records the separate CLI origin.
CREATE TABLE owner_cli_posts (
 post_id INTEGER PRIMARY KEY REFERENCES posts(id),
 card_id TEXT NOT NULL REFERENCES cards(id),
 token_id TEXT NOT NULL REFERENCES owner_cli_tokens(id),
 event_id TEXT NOT NULL,
 digest TEXT NOT NULL,
 receipt TEXT NOT NULL,
 UNIQUE(card_id,event_id)
);
-- +goose Down
-- Never discard credential provenance or idempotency records.
CREATE TEMP TABLE wall_refuse_cli_downgrade(ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_cli_downgrade VALUES(0);
