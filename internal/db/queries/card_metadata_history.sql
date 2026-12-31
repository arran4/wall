-- name: InsertCardMetadataEvent :exec
INSERT INTO card_metadata_events(card_id,revision,post_id,actor,author,source,created_ms)
VALUES(?,?,?,?,?,?,?);

-- name: InsertCardMetadataDelta :exec
INSERT INTO card_metadata_deltas(card_id,revision,kind,operation,value) VALUES(?,?,?,?,?);

-- name: LinkCardMetadataPost :exec
UPDATE card_metadata_events SET post_id=sqlc.arg(post_id)
WHERE card_metadata_events.card_id=sqlc.arg(card_id) AND card_metadata_events.revision=sqlc.arg(revision) AND card_metadata_events.source='update' AND card_metadata_events.post_id IS NULL
AND EXISTS(SELECT 1 FROM posts p WHERE p.id=sqlc.arg(post_id) AND p.card_id=sqlc.arg(card_id));

-- name: ListCardMetadataHistory :many
WITH events AS (
 SELECT e.* FROM card_metadata_events e
 WHERE e.card_id=sqlc.arg(card_id) AND ((sqlc.arg(post_id)=0 AND e.post_id IS NULL) OR e.post_id=sqlc.arg(post_id))
 AND (sqlc.arg(before_revision)=0 OR e.revision<sqlc.arg(before_revision))
 AND (e.post_id IS NULL OR EXISTS(SELECT 1 FROM posts p WHERE p.id=e.post_id AND p.card_id=e.card_id AND (sqlc.arg(is_owner) OR p.private=0 OR p.actor=sqlc.arg(viewer))))
 AND EXISTS(SELECT 1 FROM card_metadata_deltas d WHERE d.card_id=e.card_id AND d.revision=e.revision AND (sqlc.arg(is_owner) OR d.kind='label'))
 ORDER BY e.revision DESC LIMIT sqlc.arg(event_limit)
)
SELECT e.revision,CAST(COALESCE(e.post_id,0) AS INTEGER) AS linked_post_id,e.actor,e.author,e.source,e.created_ms,d.kind,d.operation,d.value
FROM events e JOIN card_metadata_deltas d ON d.card_id=e.card_id AND d.revision=e.revision
WHERE (sqlc.arg(is_owner) OR d.kind='label')
ORDER BY e.revision DESC,d.kind,d.operation,d.value;
