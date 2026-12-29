-- name: GetCardReference :one
SELECT revision,description,body,updated,actor,author FROM card_reference_revisions WHERE card_id=? ORDER BY revision DESC LIMIT 1;

-- name: ListCardReferenceRevisions :many
SELECT revision,description,body,updated,actor,author FROM card_reference_revisions
WHERE card_id=sqlc.arg(card_id) AND (sqlc.arg(before_revision)=0 OR revision<sqlc.arg(before_revision)) ORDER BY revision DESC LIMIT sqlc.arg(page_size);

-- name: InsertCardReference :exec
INSERT INTO card_reference_revisions(card_id,revision,description,body,updated,actor,author) VALUES(?,?,?,?,?,?,?);
