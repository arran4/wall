-- +goose Up
-- Snapshot the existing queue without replaying old cards as new events.
CREATE TABLE agent_wake_state (
    card_id TEXT PRIMARY KEY REFERENCES cards(id) ON DELETE CASCADE,
    agent_id TEXT NOT NULL
);
INSERT INTO agent_wake_state(card_id,agent_id)
SELECT c.id,x.agent_id FROM cards c
JOIN card_assignments x ON x.card_id=c.id
JOIN agents a ON a.id=x.agent_id
LEFT JOIN oauth_grants g ON g.id=a.id
WHERE c.status='inbox' AND c.next_actor='assigned_agent'
AND a.revoked=0 AND COALESCE(g.scope='wall:read wall:write',a.can_write)
AND EXISTS(SELECT 1 FROM agent_tags at JOIN tags t ON t.tag=at.tag
WHERE at.agent_id=x.agent_id AND at.tag=x.tag AND t.card_id=x.card_id);
CREATE TABLE outbound_events (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    id TEXT NOT NULL UNIQUE,
    card_id TEXT NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
    card_revision INTEGER NOT NULL,
    agent_id TEXT NOT NULL,
    name TEXT NOT NULL CHECK(name='wall.card.actionable'),
    reason TEXT NOT NULL CHECK(reason IN ('queue_transition','reply','rule')),
    occurrence_key TEXT NOT NULL,
    created INTEGER NOT NULL,
    UNIQUE(card_id,agent_id,name,occurrence_key)
);
CREATE INDEX outbound_events_recipient ON outbound_events(agent_id,seq);
CREATE TABLE outbound_subscriptions (
    id TEXT PRIMARY KEY,
    agent_id TEXT NOT NULL,
    name TEXT NOT NULL CHECK(name='wall.card.actionable'),
    card_id TEXT NOT NULL DEFAULT '',
    callback_url TEXT NOT NULL,
    signing_secret BLOB NOT NULL,
    expires INTEGER NOT NULL,
    cursor INTEGER NOT NULL,
    next_attempt INTEGER NOT NULL DEFAULT 0,
    attempt_count INTEGER NOT NULL DEFAULT 0,
    last_outcome TEXT NOT NULL DEFAULT '',
    generation TEXT NOT NULL,
    UNIQUE(agent_id,name,card_id,callback_url)
);
CREATE INDEX outbound_subscriptions_due ON outbound_subscriptions(expires,next_attempt);
-- +goose Down
DROP TABLE outbound_subscriptions;
DROP TABLE outbound_events;
DROP TABLE agent_wake_state;
