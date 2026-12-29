-- name: CountCardComments :one
SELECT
  COUNT(CASE WHEN p.kind='action' THEN 1 END) AS action_count,
  COUNT(CASE WHEN p.kind='action' AND d.post_id IS NULL THEN 1 END) AS open_actions,
  COUNT(CASE WHEN p.kind='legacy' AND d.post_id IS NULL THEN 1 END) AS open_legacy,
  COUNT(CASE WHEN p.kind IN ('action','legacy') AND d.outcome='skipped' THEN 1 END) AS skipped_actions
FROM posts p LEFT JOIN post_done d ON d.post_id=p.id
WHERE p.card_id=? AND p.private=0;
