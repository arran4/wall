-- +goose Up
CREATE TABLE cli_device_logins (
 verifier_hash TEXT PRIMARY KEY,
 code_hash TEXT NOT NULL UNIQUE,
 expires_ms INTEGER NOT NULL,
 decision TEXT NOT NULL DEFAULT 'pending' CHECK(decision IN ('pending','approved','denied')),
 name TEXT NOT NULL DEFAULT '',
 card_id TEXT NOT NULL DEFAULT '',
 days INTEGER NOT NULL DEFAULT 0
);
-- +goose Down
DROP TABLE cli_device_logins;
