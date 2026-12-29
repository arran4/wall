-- Unattached temporary uploads; prior releases can safely ignore this data.
CREATE TABLE IF NOT EXISTS staged_attachments (
 id TEXT PRIMARY KEY, card_id TEXT NOT NULL REFERENCES cards(id), actor TEXT NOT NULL,
 event_id TEXT NOT NULL, name TEXT NOT NULL, size INTEGER NOT NULL CHECK(size>0),
 sha256 TEXT NOT NULL, received INTEGER NOT NULL DEFAULT 0 CHECK(received>=0 AND received<=size),
 expires INTEGER NOT NULL, UNIQUE(card_id,actor,event_id)
);
CREATE INDEX IF NOT EXISTS staged_attachment_expiry ON staged_attachments(expires);
CREATE TABLE IF NOT EXISTS staged_attachment_chunks (
 upload_id TEXT NOT NULL REFERENCES staged_attachments(id) ON DELETE CASCADE,
 offset_bytes INTEGER NOT NULL CHECK(offset_bytes>=0),
 data BLOB NOT NULL CHECK(length(data)>0 AND length(data)<=3145728),
 PRIMARY KEY(upload_id,offset_bytes)
);
