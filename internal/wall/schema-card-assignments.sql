-- Optional assignment metadata. Card tags continue to authorize all reads.
CREATE TABLE IF NOT EXISTS card_assignments (
    card_id TEXT PRIMARY KEY REFERENCES cards(id),
    agent_id TEXT NOT NULL REFERENCES agents(id),
    tag TEXT NOT NULL,
    pending INTEGER NOT NULL DEFAULT 1 CHECK(pending IN (0,1))
);
CREATE INDEX IF NOT EXISTS card_assignment_agent ON card_assignments(agent_id,pending);
