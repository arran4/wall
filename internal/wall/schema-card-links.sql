CREATE TABLE IF NOT EXISTS card_links (
    id TEXT PRIMARY KEY,
    card_id TEXT NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
    relationship TEXT NOT NULL,
    url TEXT NOT NULL,
    label TEXT NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>0),
    UNIQUE(card_id,relationship,url)
);
