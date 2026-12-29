-- Optional per-principal preferences. Older binaries may safely ignore them.
CREATE TABLE IF NOT EXISTS user_preferences (
    principal TEXT NOT NULL,
    name TEXT NOT NULL,
    value TEXT NOT NULL,
    PRIMARY KEY(principal,name)
);
