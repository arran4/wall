CREATE TABLE guidance_revisions (
    id TEXT PRIMARY KEY,
    body TEXT NOT NULL,
    shared INTEGER NOT NULL CHECK(shared IN (0,1)),
    author TEXT NOT NULL,
    created INTEGER NOT NULL
);
CREATE TABLE guidance_current (
    id INTEGER PRIMARY KEY CHECK(id=1),
    revision_id TEXT NOT NULL REFERENCES guidance_revisions(id)
);
PRAGMA user_version=6;
