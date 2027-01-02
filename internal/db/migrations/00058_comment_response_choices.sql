-- +goose Up
-- Immutable default choice. Revocation only sets revoked_ms; publish new defaults
-- on a new decision comment rather than overwriting historical choices.
CREATE TABLE post_response_choices (
    post_id INTEGER NOT NULL REFERENCES posts(id),
    choice_id TEXT NOT NULL,
    position INTEGER NOT NULL CHECK(position>=0 AND position<6),
    label TEXT NOT NULL,
    response TEXT NOT NULL,
    resolve INTEGER NOT NULL CHECK(resolve IN (0,1)),
    route TEXT NOT NULL CHECK(route IN ('unchanged','owner','assigned_agent')),
    revoked_ms INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(post_id,choice_id),
    UNIQUE(post_id,position)
);
-- One decision per source post, not per choice. Store the actual execution
-- separately from proposed defaults, and never replay a human action on read.
CREATE TABLE post_response_events (
    post_id INTEGER PRIMARY KEY REFERENCES posts(id),
    choice_id TEXT NOT NULL,
    response_post_id INTEGER NOT NULL UNIQUE REFERENCES posts(id),
    event_id TEXT NOT NULL UNIQUE,
    digest TEXT NOT NULL,
    actor TEXT NOT NULL CHECK(actor='owner'),
    response TEXT NOT NULL,
    edited INTEGER NOT NULL CHECK(edited IN (0,1)),
    resolve INTEGER NOT NULL CHECK(resolve IN (0,1)),
    route TEXT NOT NULL CHECK(route IN ('unchanged','owner','assigned_agent')),
    revision INTEGER NOT NULL,
    created_ms INTEGER NOT NULL,
    FOREIGN KEY(post_id,choice_id) REFERENCES post_response_choices(post_id,choice_id)
);

-- +goose Down
-- Never remove a published choice or a human decision receipt.
CREATE TEMP TABLE wall_refuse_response_choices_downgrade(ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_response_choices_downgrade VALUES(0);
