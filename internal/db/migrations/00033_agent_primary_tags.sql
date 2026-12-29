-- +goose Up
CREATE TABLE agent_primary_tags (
 agent_id TEXT NOT NULL PRIMARY KEY,
 tag TEXT NOT NULL,
 FOREIGN KEY(agent_id, tag) REFERENCES agent_tags(agent_id, tag) ON UPDATE CASCADE ON DELETE CASCADE
);

-- +goose Down
DROP TABLE agent_primary_tags;
