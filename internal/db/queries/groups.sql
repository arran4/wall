-- name: ListCardGroups :many
SELECT id,name,kind,query,note_label,share_tag,revision FROM card_groups ORDER BY id;

-- name: ListCardGroupEdges :many
SELECT parent_id,child_id,mode FROM card_group_edges ORDER BY parent_id,child_id;

-- name: InsertCardGroup :exec
INSERT INTO card_groups(id,name,kind,query,note_label,share_tag,revision) VALUES(?,?,?,?,?,?,?);

-- name: UpdateCardGroup :execrows
UPDATE card_groups SET name=?,kind=?,query=?,note_label=?,share_tag=?,revision=revision+1 WHERE id=? AND revision=?;

-- name: SetCardGroupEdge :exec
INSERT INTO card_group_edges(parent_id,child_id,mode) VALUES(?,?,?)
ON CONFLICT(parent_id,child_id) DO UPDATE SET mode=excluded.mode;

-- name: RemoveCardGroupEdge :exec
DELETE FROM card_group_edges WHERE parent_id=? AND child_id=?;

-- name: DeleteCardGroup :execrows
DELETE FROM card_groups WHERE id=? AND revision=?;
