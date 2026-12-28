CREATE TABLE change_cursor_key (
    id INTEGER PRIMARY KEY CHECK(id=1),
    secret BLOB NOT NULL CHECK(length(secret)=32)
);
CREATE TABLE change_scope_epochs (
    agent_id TEXT PRIMARY KEY REFERENCES agents(id),
    epoch INTEGER NOT NULL CHECK(epoch>0)
);
CREATE TABLE card_changes (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    card_id TEXT NOT NULL REFERENCES cards(id),
    kind TEXT NOT NULL CHECK(kind IN ('card_created','card_updated','post_appended','post_resolved','fork_linked')),
    post_id INTEGER REFERENCES posts(id),
    visible_actor TEXT NOT NULL DEFAULT '',
    related_card_id TEXT REFERENCES cards(id)
);
CREATE INDEX change_card ON card_changes(card_id,seq);
INSERT INTO card_changes(card_id,kind) SELECT id,'card_created' FROM cards ORDER BY id;
PRAGMA user_version=4;
