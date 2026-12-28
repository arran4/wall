CREATE TABLE IF NOT EXISTS post_done (
    post_id INTEGER PRIMARY KEY REFERENCES posts(id)
);
CREATE TABLE IF NOT EXISTS card_forks (
    child_id TEXT PRIMARY KEY REFERENCES cards(id),
    parent_id TEXT NOT NULL REFERENCES cards(id),
    post_id INTEGER REFERENCES posts(id),
    actor TEXT NOT NULL,
    request_id TEXT NOT NULL,
    CHECK(child_id != parent_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS fork_request ON card_forks(parent_id,COALESCE(post_id,0),actor,request_id);
CREATE INDEX IF NOT EXISTS fork_parent ON card_forks(parent_id, child_id);
PRAGMA user_version=2;
