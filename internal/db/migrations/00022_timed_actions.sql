-- +goose Up
CREATE TABLE timed_actions(
 id TEXT PRIMARY KEY,
 card_id TEXT NOT NULL REFERENCES cards(id),
 actor TEXT NOT NULL,
 due_ms INTEGER NOT NULL CHECK(due_ms>0),
 condition_json TEXT NOT NULL DEFAULT '{}',
 action_json TEXT NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('pending','applied','cancelled','needs_review')),
 outcome TEXT NOT NULL DEFAULT '',
 created INTEGER NOT NULL,
 finished INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX timed_actions_one_pending ON timed_actions(card_id) WHERE state='pending';
CREATE INDEX timed_actions_due ON timed_actions(due_ms,id) WHERE state='pending';
CREATE INDEX timed_actions_card ON timed_actions(card_id,created DESC,id);
-- Old dated visibility is preserved. A previously scheduled card had no
-- defined post-date status; preserve that date and request an explicit rule.
INSERT INTO timed_actions(id,card_id,actor,due_ms,action_json,state,outcome,created)
 SELECT 'legacy-'||id,id,'owner',defer_until,
 CASE WHEN status IN ('inbox','blocked','planned','backlog') THEN json_object('status',status,'next_actor',next_actor) ELSE '{}' END,
 CASE WHEN status IN ('inbox','blocked','planned','backlog') THEN 'pending'
 WHEN status='scheduled' THEN 'needs_review' ELSE 'cancelled' END,
 CASE WHEN status='scheduled' THEN 'legacy destination unknown'
 WHEN status IN ('done','abandoned','failed','hold') THEN 'legacy parked or terminal' ELSE 'legacy date migration' END,
 updated FROM cards WHERE defer_until>0;
UPDATE cards SET status='scheduled' WHERE defer_until>0 AND status IN ('inbox','blocked','planned','backlog');
ALTER TABLE cards DROP COLUMN defer_until;
-- Extend the existing receipt ledger's operation vocabulary; preserve exact
-- historical response bytes, no second idempotency store.
CREATE TABLE mutation_receipts_v22 (
 actor TEXT NOT NULL,
 card_id TEXT NOT NULL REFERENCES cards(id),
 operation TEXT NOT NULL CHECK(operation IN ('update','append','schedule','cancel_schedule')),
 event_id TEXT NOT NULL,
 digest TEXT NOT NULL,
 response BLOB NOT NULL,
 PRIMARY KEY(actor,card_id,operation,event_id)
);
INSERT INTO mutation_receipts_v22 SELECT actor,card_id,operation,event_id,digest,response FROM mutation_receipts;
DROP TABLE mutation_receipts;
ALTER TABLE mutation_receipts_v22 RENAME TO mutation_receipts;

-- The selected browser time zone is tenant-local preference data. The timed
-- action itself always stores absolute UTC milliseconds.
CREATE TABLE user_preferences (
    principal TEXT NOT NULL,
    name TEXT NOT NULL,
    value TEXT NOT NULL,
    PRIMARY KEY(principal,name)
);
