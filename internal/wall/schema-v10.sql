CREATE TABLE guidance_proposals (
    id TEXT PRIMARY KEY,
    agent_id TEXT NOT NULL REFERENCES agents(id),
    author TEXT NOT NULL,
    event_id TEXT NOT NULL,
    base_revision TEXT NOT NULL,
    base_body TEXT NOT NULL,
    operation TEXT NOT NULL CHECK(operation IN ('append','amend')),
    body TEXT NOT NULL,
    proposed_body TEXT NOT NULL,
    reason TEXT NOT NULL,
    created INTEGER NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','approved','dismissed')),
    decided INTEGER NOT NULL DEFAULT 0,
    decision_author TEXT NOT NULL DEFAULT '',
    approved_revision TEXT REFERENCES guidance_revisions(id),
    UNIQUE(agent_id,event_id)
);
CREATE INDEX guidance_proposals_status ON guidance_proposals(status,created,id);
PRAGMA user_version=10;
