-- +goose Up
-- Directed notices are explicit public post metadata. Historical comments are
-- deliberately not inferred as notices or auto-classified by their text.
ALTER TABLE posts ADD COLUMN owner_attention INTEGER NOT NULL DEFAULT 0 CHECK(owner_attention IN (0,1) AND (owner_attention=0 OR private=0));
-- A later deep-linked page cannot acknowledge notices on earlier pages.
-- This owner-only bit is independent of the ordinary principal read cursor.
ALTER TABLE posts ADD COLUMN owner_attention_ack INTEGER NOT NULL DEFAULT 0 CHECK(owner_attention_ack IN (0,1) AND (owner_attention_ack=0 OR owner_attention=1));
CREATE INDEX posts_owner_attention ON posts(card_id,id) WHERE owner_attention=1 AND owner_attention_ack=0;
CREATE TABLE post_labels (
 post_id INTEGER NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
 label TEXT NOT NULL,
 PRIMARY KEY(post_id,label)
);
CREATE INDEX post_labels_label ON post_labels(label,post_id);

-- +goose Down
-- Restoring the pre-upgrade database is required to retain directed notices and label history.
CREATE TEMP TABLE wall_refuse_comment_metadata_downgrade (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_comment_metadata_downgrade VALUES(0);
