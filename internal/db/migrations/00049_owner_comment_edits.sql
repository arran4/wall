-- +goose Up
-- No backfill: historical exposure cannot be reconstructed safely.
CREATE TABLE owner_comment_edits (
    post_id INTEGER PRIMARY KEY REFERENCES posts(id) ON DELETE CASCADE,
    body_revision INTEGER NOT NULL DEFAULT 1,
    edited_ms INTEGER,
    agent_seen_ms INTEGER,
    agent_seen_by TEXT
);
-- +goose StatementBegin
CREATE TRIGGER owner_comment_edit_new AFTER INSERT ON posts
WHEN NEW.actor='owner' AND NEW.private=0
BEGIN
    INSERT INTO owner_comment_edits(post_id) VALUES(NEW.id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER owner_comment_read_insert AFTER INSERT ON reads
WHEN NEW.actor<>'owner' AND NEW.last_post>0
BEGIN
    UPDATE owner_comment_edits SET agent_seen_ms=COALESCE(NEW.acknowledged_ms,1),agent_seen_by=NEW.actor
    WHERE agent_seen_ms IS NULL AND post_id IN
      (SELECT id FROM posts WHERE card_id=NEW.card_id AND id<=NEW.last_post AND private=0);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER owner_comment_read_update AFTER UPDATE OF last_post ON reads
WHEN NEW.actor<>'owner' AND NEW.last_post>0
BEGIN
    UPDATE owner_comment_edits SET agent_seen_ms=COALESCE(NEW.acknowledged_ms,1),agent_seen_by=NEW.actor
    WHERE agent_seen_ms IS NULL AND post_id IN
      (SELECT id FROM posts WHERE card_id=NEW.card_id AND id<=NEW.last_post AND private=0);
END;
-- +goose StatementEnd
-- An explicit agent resolution also demonstrates processing of the comment.
-- +goose StatementBegin
CREATE TRIGGER owner_comment_resolve_insert AFTER INSERT ON post_done
WHEN NEW.resolved_by NOT IN ('','owner')
BEGIN
    UPDATE owner_comment_edits SET agent_seen_ms=NEW.resolved_ms,agent_seen_by=NEW.resolved_by
    WHERE post_id=NEW.post_id AND agent_seen_ms IS NULL;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER owner_comment_resolve_update AFTER UPDATE ON post_done
WHEN NEW.resolved_by NOT IN ('','owner')
BEGIN
    UPDATE owner_comment_edits SET agent_seen_ms=NEW.resolved_ms,agent_seen_by=NEW.resolved_by
    WHERE post_id=NEW.post_id AND agent_seen_ms IS NULL;
END;
-- +goose StatementEnd
-- +goose Down
-- Once edits are permitted their audit and exposure state cannot be discarded.
CREATE TEMP TABLE wall_refuse_comment_edit_downgrade(ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_comment_edit_downgrade VALUES(0);
