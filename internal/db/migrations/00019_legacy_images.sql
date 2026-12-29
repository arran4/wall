-- +goose Up
ALTER TABLE attachments ADD COLUMN legacy_image INTEGER NOT NULL DEFAULT 0 CHECK(legacy_image IN (0,1));

INSERT INTO attachments(id,post_id,name,mime,size,legacy_image)
SELECT id,post_id,name,mime,length(data),1 FROM images;

WITH RECURSIVE offsets(id,part,pos,total) AS (
    SELECT id,0,1,length(data) FROM images
    UNION ALL
    SELECT id,part+1,pos+1048576,total FROM offsets WHERE pos+1048576<=total
)
INSERT INTO attachment_chunks(attachment_id,chunk_no,data)
SELECT o.id,o.part,substr(i.data,o.pos,1048576)
FROM offsets o JOIN images i ON i.id=o.id;

-- Check all metadata and every byte before removing the legacy table.
-- Constraint failure aborts the enclosing Goose transaction.
CREATE TEMP TABLE wall_verify_legacy_images (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_verify_legacy_images(ok)
SELECT NOT EXISTS (
    SELECT 1 FROM images i LEFT JOIN attachments a ON a.id=i.id
    WHERE typeof(i.data)!='blob' OR a.id IS NULL OR a.legacy_image!=1 OR a.post_id!=i.post_id
       OR a.name!=i.name OR a.mime!=i.mime OR a.size!=length(i.data)
       OR (SELECT count(*) FROM attachment_chunks c WHERE c.attachment_id=i.id)
          != ((length(i.data)+1048575)/1048576)
       OR EXISTS (
          SELECT 1 FROM attachment_chunks c WHERE c.attachment_id=i.id
          AND (c.chunk_no>=((length(i.data)+1048575)/1048576)
               OR c.data!=substr(i.data,c.chunk_no*1048576+1,1048576))
       )
);
DROP TABLE wall_verify_legacy_images;
DROP TABLE images;

-- +goose Down
-- A downgrade must restore the complete pre-upgrade database backup.
CREATE TEMP TABLE wall_refuse_image_downgrade (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_image_downgrade VALUES(0);
