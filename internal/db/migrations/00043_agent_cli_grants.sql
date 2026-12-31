-- +goose Up
CREATE TABLE agent_cli_signing_key (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 secret TEXT NOT NULL
);
CREATE TABLE agent_cli_grants (
 id TEXT PRIMARY KEY,
 actor TEXT NOT NULL REFERENCES agents(id),
 card_id TEXT NOT NULL REFERENCES cards(id),
 issued_ms INTEGER NOT NULL,
 expires_ms INTEGER NOT NULL CHECK(expires_ms>issued_ms),
 revoked_ms INTEGER
);
CREATE TABLE agent_cli_posts (
 post_id INTEGER PRIMARY KEY REFERENCES posts(id),
 grant_id TEXT NOT NULL REFERENCES agent_cli_grants(id),
 actor TEXT NOT NULL REFERENCES agents(id),
 card_id TEXT NOT NULL REFERENCES cards(id),
 event_id TEXT NOT NULL,
 digest TEXT NOT NULL,
 receipt TEXT NOT NULL,
 UNIQUE(actor,card_id,event_id)
);
-- +goose Down
CREATE TEMP TABLE wall_refuse_agent_cli_downgrade(ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_agent_cli_downgrade VALUES(0);
