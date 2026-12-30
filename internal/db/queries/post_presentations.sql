-- name: RecordPostPresentation :exec
INSERT INTO post_presentations(post_id,actor,presented_ms) VALUES(?,?,?) ON CONFLICT(post_id,actor) DO NOTHING;
-- name: ListPostPresentationsInRange :many
SELECT pp.post_id FROM post_presentations pp JOIN posts p ON p.id=pp.post_id
WHERE p.card_id=sqlc.arg(card_id) AND pp.actor=sqlc.arg(actor) AND pp.post_id>=sqlc.arg(first_id) AND pp.post_id<=sqlc.arg(last_id);
