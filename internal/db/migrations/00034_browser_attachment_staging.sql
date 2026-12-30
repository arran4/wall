-- +goose Up
-- Capture uploads do not create a card before the owner submits it.
CREATE TABLE staged_attachments_v34 (
 id TEXT PRIMARY KEY, card_id TEXT REFERENCES cards(id), actor TEXT NOT NULL,
 event_id TEXT NOT NULL, name TEXT NOT NULL, size INTEGER NOT NULL CHECK(size>0),
 sha256 TEXT NOT NULL, received INTEGER NOT NULL DEFAULT 0 CHECK(received>=0 AND received<=size),
 expires INTEGER NOT NULL, UNIQUE(card_id,actor,event_id),
 CHECK(card_id IS NOT NULL OR actor GLOB 'browser:*')
);
CREATE TABLE staged_attachment_chunks_v34 (
 upload_id TEXT NOT NULL REFERENCES staged_attachments_v34(id) ON DELETE CASCADE,
 offset_bytes INTEGER NOT NULL CHECK(offset_bytes>=0),
 data BLOB NOT NULL CHECK(length(data)>0 AND length(data)<=3145728),
 PRIMARY KEY(upload_id,offset_bytes)
);
INSERT INTO staged_attachments_v34 SELECT * FROM staged_attachments;
INSERT INTO staged_attachment_chunks_v34 SELECT * FROM staged_attachment_chunks;
DROP TABLE staged_attachment_chunks;
DROP TABLE staged_attachments;
ALTER TABLE staged_attachments_v34 RENAME TO staged_attachments;
ALTER TABLE staged_attachment_chunks_v34 RENAME TO staged_attachment_chunks;
CREATE INDEX staged_attachment_expiry ON staged_attachments(expires);
CREATE UNIQUE INDEX staged_capture_event ON staged_attachments(actor,event_id) WHERE card_id IS NULL;

CREATE TABLE browser_capture_receipts (
 actor TEXT NOT NULL, event_id TEXT NOT NULL, digest TEXT NOT NULL,
 card_id TEXT NOT NULL REFERENCES cards(id), expires INTEGER NOT NULL,
 PRIMARY KEY(actor,event_id)
);

-- +goose Down
CREATE TEMP TABLE wall_refuse_browser_staging_downgrade (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_browser_staging_downgrade VALUES(0);
