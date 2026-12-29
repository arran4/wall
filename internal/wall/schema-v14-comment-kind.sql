ALTER TABLE posts ADD COLUMN kind TEXT NOT NULL DEFAULT 'legacy' CHECK(kind IN ('legacy','action','information','summary'));
ALTER TABLE posts ADD COLUMN summary_refs TEXT NOT NULL DEFAULT '[]';
CREATE INDEX post_kind_card ON posts(card_id,private,kind,id);
CREATE TABLE post_kind_edits (
    id INTEGER PRIMARY KEY,
    post_id INTEGER NOT NULL REFERENCES posts(id),
    actor TEXT NOT NULL,
    old_kind TEXT NOT NULL,
    new_kind TEXT NOT NULL,
    created INTEGER NOT NULL
);
PRAGMA user_version=14;
ALTER TABLE post_done ADD COLUMN resolved_ms INTEGER NOT NULL DEFAULT 0;
ALTER TABLE post_done ADD COLUMN resolved_by TEXT NOT NULL DEFAULT '';
ALTER TABLE post_done ADD COLUMN resolved_author TEXT NOT NULL DEFAULT '';
ALTER TABLE post_done ADD COLUMN evidence TEXT NOT NULL DEFAULT '';
CREATE TABLE post_resolution_history (
    id INTEGER PRIMARY KEY,
    post_id INTEGER NOT NULL REFERENCES posts(id),
    actor TEXT NOT NULL,
    author TEXT NOT NULL,
    done INTEGER NOT NULL CHECK(done IN (0,1)),
    evidence TEXT NOT NULL DEFAULT '',
    created INTEGER NOT NULL
);
