CREATE TABLE attachments (
    id TEXT PRIMARY KEY,
    post_id INTEGER NOT NULL REFERENCES posts(id),
    name TEXT NOT NULL,
    mime TEXT NOT NULL,
    size INTEGER NOT NULL CHECK(size>0)
);
CREATE INDEX attachments_post ON attachments(post_id,id);
CREATE TABLE attachment_chunks (
    attachment_id TEXT NOT NULL REFERENCES attachments(id),
    chunk_no INTEGER NOT NULL CHECK(chunk_no>=0),
    data BLOB NOT NULL CHECK(length(data)>0 AND length(data)<=1048576),
    PRIMARY KEY(attachment_id,chunk_no)
);
PRAGMA user_version=13;
