CREATE TABLE resource_links (
 id TEXT PRIMARY KEY,
 card_id TEXT NOT NULL REFERENCES cards(id),
 provider TEXT NOT NULL,
 origin TEXT NOT NULL,
 repository TEXT NOT NULL,
 kind TEXT NOT NULL,
 identifier TEXT NOT NULL,
 parent_id TEXT NOT NULL,
 expected_commit TEXT NOT NULL,
 expected_branch TEXT NOT NULL,
 check_minutes INTEGER NOT NULL,
 revision INTEGER NOT NULL DEFAULT 1,
 paused INTEGER NOT NULL DEFAULT 0 CHECK(paused IN (0,1)),
 UNIQUE(card_id,provider,origin,repository,kind,identifier,parent_id)
);
CREATE INDEX resource_card ON resource_links(card_id);
CREATE TABLE resource_observations (
 id TEXT PRIMARY KEY,
 resource_id TEXT NOT NULL REFERENCES resource_links(id),
 revision INTEGER NOT NULL,
 actor TEXT NOT NULL,
 state TEXT NOT NULL,
 blocker TEXT NOT NULL,
 evidence_url TEXT NOT NULL,
 checked_ms INTEGER NOT NULL,
 provider_updated_ms INTEGER NOT NULL,
 commit_sha TEXT NOT NULL,
 branch TEXT NOT NULL,
 UNIQUE(resource_id,revision)
);
CREATE TABLE resource_confirmations (
 observation_id TEXT PRIMARY KEY REFERENCES resource_observations(id),
 confirmed_ms INTEGER NOT NULL,
 resource_revision INTEGER NOT NULL,
 card_revision INTEGER NOT NULL,
 outcome TEXT NOT NULL
);
CREATE TABLE resource_mappings (
 resource_id TEXT NOT NULL REFERENCES resource_links(id),
 state TEXT NOT NULL,
 condition_json TEXT NOT NULL,
 action_json TEXT NOT NULL,
 PRIMARY KEY(resource_id,state)
);
CREATE TABLE resource_receipts (
 resource_id TEXT NOT NULL REFERENCES resource_links(id),
 actor TEXT NOT NULL,
 event_id TEXT NOT NULL,
 digest TEXT NOT NULL,
 response BLOB NOT NULL,
 PRIMARY KEY(resource_id,actor,event_id)
);
PRAGMA user_version=7;
