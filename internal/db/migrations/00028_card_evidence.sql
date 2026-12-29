-- +goose Up
-- Rebuild metadata only: chunks retain their original attachment IDs and bytes.
-- Like v21, the migration runner disables foreign keys on the single connection
-- before beginning this transaction and restores them after validation.
CREATE TABLE attachments_v28 (
    id TEXT PRIMARY KEY,
    post_id INTEGER REFERENCES posts(id),
    card_id TEXT REFERENCES cards(id),
    name TEXT NOT NULL,
    mime TEXT NOT NULL,
    size INTEGER NOT NULL CHECK(size>0),
    legacy_image INTEGER NOT NULL DEFAULT 0 CHECK(legacy_image IN (0,1)),
    actor TEXT NOT NULL DEFAULT '',
    author TEXT NOT NULL DEFAULT '',
    created INTEGER NOT NULL DEFAULT 0,
    CHECK((post_id IS NOT NULL AND card_id IS NULL AND actor='' AND author='' AND created=0)
       OR (post_id IS NULL AND card_id IS NOT NULL AND legacy_image=0 AND actor!='' AND author!='' AND created>=0))
);
INSERT INTO attachments_v28(id,post_id,name,mime,size,legacy_image)
SELECT id,post_id,name,mime,size,legacy_image FROM attachments;
DROP TABLE attachments;
ALTER TABLE attachments_v28 RENAME TO attachments;
CREATE INDEX attachments_post ON attachments(post_id,id);
CREATE INDEX attachments_card ON attachments(card_id,id);
CREATE INDEX attachments_actor ON attachments(actor) WHERE card_id IS NOT NULL;

CREATE TABLE mutation_receipts_v28 (
    actor TEXT NOT NULL,
    card_id TEXT NOT NULL REFERENCES cards(id),
    operation TEXT NOT NULL CHECK(operation IN ('update','append','schedule','cancel_schedule','card_reference','card_evidence')),
    event_id TEXT NOT NULL,
    digest TEXT NOT NULL,
    response BLOB NOT NULL,
    PRIMARY KEY(actor,card_id,operation,event_id)
);
INSERT INTO mutation_receipts_v28 SELECT actor,card_id,operation,event_id,digest,response FROM mutation_receipts;
DROP TABLE mutation_receipts;
ALTER TABLE mutation_receipts_v28 RENAME TO mutation_receipts;

CREATE TEMP TABLE wall_verify_card_evidence (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_verify_card_evidence SELECT NOT EXISTS(SELECT 1 FROM pragma_foreign_key_check);
DROP TABLE wall_verify_card_evidence;

-- +goose Down
-- Restore the pre-upgrade database backup rather than discard evidence.
CREATE TEMP TABLE wall_refuse_evidence_downgrade (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_evidence_downgrade VALUES(0);
