-- Optional per-principal UI preferences; safe to add to existing databases.
CREATE TABLE IF NOT EXISTS queue_settings (
    principal TEXT PRIMARY KEY,
    shortcuts TEXT NOT NULL
);
