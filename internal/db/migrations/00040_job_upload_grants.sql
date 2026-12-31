-- +goose Up
CREATE TABLE job_upload_grants (
 id TEXT PRIMARY KEY,
 actor TEXT NOT NULL REFERENCES agents(id),
 card_id TEXT NOT NULL REFERENCES cards(id),
 job_id TEXT NOT NULL,
 token_hash TEXT NOT NULL UNIQUE,
 created_ms INTEGER NOT NULL,
 expires_ms INTEGER NOT NULL CHECK(expires_ms>created_ms),
 revoked_ms INTEGER,
 post_id INTEGER UNIQUE REFERENCES posts(id),
 digest TEXT,
 receipt TEXT,
 UNIQUE(actor,card_id,job_id),
 CHECK((post_id IS NULL AND digest IS NULL AND receipt IS NULL) OR (post_id IS NOT NULL AND digest IS NOT NULL AND receipt IS NOT NULL))
);
-- +goose Down
-- Never discard issued capabilities or committed result provenance.
CREATE TEMP TABLE wall_refuse_job_upload_downgrade(ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_job_upload_downgrade VALUES(0);
