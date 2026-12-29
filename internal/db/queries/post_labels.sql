-- name: ListPostLabels :many
SELECT label FROM post_labels WHERE post_id=? ORDER BY label;
-- name: InsertPostLabel :exec
INSERT INTO post_labels(post_id,label) VALUES(?,?);
-- name: DeletePostLabels :exec
DELETE FROM post_labels WHERE post_id=?;
-- name: GetPostLabelCatalog :many
SELECT label FROM card_labels UNION SELECT label FROM post_labels ORDER BY label;
