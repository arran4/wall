-- name: GetAgentPrimaryTag :one
SELECT tag FROM agent_primary_tags WHERE agent_id = ?;

-- name: UpsertAgentPrimaryTag :exec
INSERT INTO agent_primary_tags(agent_id, tag) VALUES (?, ?)
ON CONFLICT(agent_id) DO UPDATE SET tag=excluded.tag;

-- name: DeleteAgentPrimaryTag :exec
DELETE FROM agent_primary_tags WHERE agent_id = ?;
