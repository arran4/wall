-- +goose Up
-- Notes use an exact workflow label and the same existing access tags as cards.
CREATE TABLE IF NOT EXISTS collection_note_revisions (
    principal TEXT NOT NULL,
    label TEXT NOT NULL,
    revision INTEGER NOT NULL CHECK(revision>0),
    body TEXT NOT NULL,
    updated INTEGER NOT NULL,
    author TEXT NOT NULL,
    share_tag TEXT NOT NULL DEFAULT '',
    source_url TEXT NOT NULL DEFAULT '',
    source_revision TEXT NOT NULL DEFAULT '',
    event_id TEXT NOT NULL DEFAULT '',
    event_digest TEXT NOT NULL DEFAULT '',
    PRIMARY KEY(principal,label,revision)
);
CREATE UNIQUE INDEX IF NOT EXISTS collection_note_event ON collection_note_revisions(author,event_id) WHERE event_id<>'';

-- +goose Down
-- Never discard reference history during downgrade. Restore pre-upgrade backup.
CREATE TEMP TABLE wall_refuse_collection_downgrade (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_collection_downgrade VALUES(0);
