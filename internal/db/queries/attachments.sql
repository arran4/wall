-- name: ListPostLegacyImages :many
SELECT id,name,mime FROM attachments WHERE post_id=? AND legacy_image=1 ORDER BY id;

-- name: ListPostAttachments :many
SELECT id,name,mime,size FROM attachments WHERE post_id=? AND legacy_image=0 ORDER BY id;

-- name: InsertLegacyImage :exec
INSERT INTO attachments(id,post_id,name,mime,size,legacy_image) VALUES(?,?,?,?,?,1);

-- name: InsertAttachment :exec
INSERT INTO attachments(id,post_id,name,mime,size) VALUES(?,?,?,?,?);

-- name: InsertAttachmentChunk :exec
INSERT INTO attachment_chunks(attachment_id,chunk_no,data) VALUES(?,?,?);

-- name: InsertCardAttachment :exec
INSERT INTO attachments(id,card_id,name,mime,size,actor,author,created) VALUES(?,?,?,?,?,?,?,?);
