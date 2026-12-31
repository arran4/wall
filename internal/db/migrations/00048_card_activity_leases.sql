-- +goose Up
-- Activity is neither a lifecycle status nor assignment. Existing cards start
-- without leases; preserve lease generation across expiry/end until replaced.
CREATE TABLE card_activity_leases (
 card_id TEXT PRIMARY KEY REFERENCES cards(id) ON DELETE CASCADE,
 agent_id TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
 generation TEXT NOT NULL,
 started_ms INTEGER NOT NULL,
 confirmed_ms INTEGER NOT NULL,
 expires_ms INTEGER NOT NULL,
 invalidated INTEGER NOT NULL DEFAULT 0 CHECK(invalidated IN(0,1)),
 ended_ms INTEGER,
 CHECK(started_ms<=confirmed_ms AND confirmed_ms<expires_ms)
);
CREATE INDEX card_activity_due ON card_activity_leases(invalidated,ended_ms,expires_ms);
CREATE INDEX card_activity_agent ON card_activity_leases(agent_id);
CREATE TABLE card_activity_clock(singleton INTEGER PRIMARY KEY CHECK(singleton=1), revision INTEGER NOT NULL);
INSERT INTO card_activity_clock VALUES(1,0);
-- +goose StatementBegin
CREATE TRIGGER card_activity_insert AFTER INSERT ON card_activity_leases BEGIN
 UPDATE card_activity_clock SET revision=revision+1 WHERE singleton=1;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER card_activity_update AFTER UPDATE ON card_activity_leases BEGIN
 UPDATE card_activity_clock SET revision=revision+1 WHERE singleton=1;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER card_activity_delete AFTER DELETE ON card_activity_leases BEGIN
 UPDATE card_activity_clock SET revision=revision+1 WHERE singleton=1;
END;
-- +goose StatementEnd
-- Invalidate in the same transaction as the route/assignment/permission
-- transition, including direct SQL paths and a later reversal of that change.
-- +goose StatementBegin
CREATE TRIGGER card_activity_route AFTER UPDATE OF status,next_actor ON cards
 WHEN NEW.status<>'inbox' OR NEW.next_actor<>'assigned_agent' BEGIN
 UPDATE card_activity_leases SET invalidated=1 WHERE card_id=NEW.id AND invalidated=0;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER card_activity_assignment_update AFTER UPDATE OF agent_id,tag ON card_assignments
 WHEN OLD.agent_id<>NEW.agent_id OR OLD.tag<>NEW.tag BEGIN
 UPDATE card_activity_leases SET invalidated=1 WHERE card_id=OLD.card_id AND invalidated=0;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER card_activity_assignment_delete AFTER DELETE ON card_assignments BEGIN
 UPDATE card_activity_leases SET invalidated=1 WHERE card_id=OLD.card_id AND invalidated=0;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER card_activity_agent_revoke AFTER UPDATE OF revoked,can_write ON agents
 WHEN NEW.revoked<>0 OR NEW.can_write=0 BEGIN
 UPDATE card_activity_leases SET invalidated=1 WHERE agent_id=NEW.id AND invalidated=0;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER card_activity_grant_delete AFTER DELETE ON agent_tags BEGIN
 UPDATE card_activity_leases SET invalidated=1 WHERE invalidated=0 AND agent_id=OLD.agent_id
 AND EXISTS(SELECT 1 FROM card_assignments a WHERE a.card_id=card_activity_leases.card_id AND a.tag=OLD.tag);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER card_activity_card_tag_delete AFTER DELETE ON tags BEGIN
 UPDATE card_activity_leases SET invalidated=1 WHERE card_id=OLD.card_id AND invalidated=0
 AND EXISTS(SELECT 1 FROM card_assignments a WHERE a.card_id=OLD.card_id AND a.tag=OLD.tag);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER card_activity_oauth_update AFTER UPDATE OF scope ON oauth_grants WHEN OLD.scope<>NEW.scope BEGIN
 UPDATE card_activity_leases SET invalidated=1 WHERE agent_id=OLD.id AND invalidated=0;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER card_activity_oauth_delete AFTER DELETE ON oauth_grants BEGIN
 UPDATE card_activity_leases SET invalidated=1 WHERE agent_id=OLD.id AND invalidated=0;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER card_activity_grant_update AFTER UPDATE OF agent_id,tag ON agent_tags
 WHEN OLD.agent_id<>NEW.agent_id OR OLD.tag<>NEW.tag BEGIN
 UPDATE card_activity_leases SET invalidated=1 WHERE invalidated=0 AND agent_id=OLD.agent_id
 AND EXISTS(SELECT 1 FROM card_assignments a WHERE a.card_id=card_activity_leases.card_id AND a.tag=OLD.tag);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER card_activity_card_tag_update AFTER UPDATE OF card_id,tag ON tags
 WHEN OLD.card_id<>NEW.card_id OR OLD.tag<>NEW.tag BEGIN
 UPDATE card_activity_leases SET invalidated=1 WHERE card_id=OLD.card_id AND invalidated=0
 AND EXISTS(SELECT 1 FROM card_assignments a WHERE a.card_id=OLD.card_id AND a.tag=OLD.tag);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER card_activity_oauth_insert AFTER INSERT ON oauth_grants BEGIN
 UPDATE card_activity_leases SET invalidated=1 WHERE agent_id=NEW.id AND invalidated=0;
END;
-- +goose StatementEnd
-- +goose Down
-- Deliberately refuse downgrade to a binary that cannot honor activity receipts.
CREATE TEMP TABLE wall_refuse_activity_lease_downgrade(ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_activity_lease_downgrade VALUES(0);
