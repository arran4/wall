-- name: GetTagCatalog :many
WITH names AS (SELECT tag FROM tags UNION SELECT tag FROM agent_tags)
SELECT tag,
       (SELECT COUNT(*) FROM tags WHERE tags.tag=names.tag) AS cards,
       (SELECT COUNT(*) FROM agent_tags WHERE agent_tags.tag=names.tag) AS agents,
       (SELECT COUNT(*) FROM agent_tags JOIN agents ON agents.id=agent_tags.agent_id WHERE agent_tags.tag=names.tag AND agents.revoked=0) AS active_agents
FROM names ORDER BY tag;

-- name: GetLabelCatalog :many
SELECT label, COUNT(*) AS cards FROM card_labels GROUP BY label ORDER BY label;
