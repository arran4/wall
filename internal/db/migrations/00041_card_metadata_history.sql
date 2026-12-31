-- +goose Up
-- New events only: old change-feed rows never recorded the deltas or author.
CREATE TABLE card_metadata_events (
 card_id TEXT NOT NULL REFERENCES cards(id),
 revision INTEGER NOT NULL CHECK(revision>0),
 post_id INTEGER REFERENCES posts(id),
 actor TEXT NOT NULL,
 author TEXT NOT NULL,
 source TEXT NOT NULL,
 created_ms INTEGER NOT NULL,
 PRIMARY KEY(card_id,revision)
);
CREATE INDEX card_metadata_events_post ON card_metadata_events(card_id,post_id,revision);
CREATE TABLE card_metadata_deltas (
 card_id TEXT NOT NULL,
 revision INTEGER NOT NULL,
 kind TEXT NOT NULL CHECK(kind IN ('label','access_tag')),
 operation TEXT NOT NULL CHECK(operation IN ('add','remove')),
 value TEXT NOT NULL,
 PRIMARY KEY(card_id,revision,kind,operation,value),
 FOREIGN KEY(card_id,revision) REFERENCES card_metadata_events(card_id,revision)
);
-- +goose Down
-- Do not silently discard durable audit history.
CREATE TEMP TABLE wall_refuse_metadata_history_downgrade(ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_metadata_history_downgrade VALUES(0);
