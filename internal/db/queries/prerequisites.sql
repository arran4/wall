-- name: GetRelationGroup :one
SELECT id,target_id,creator,action_json,active,released_revision,overridden_revision FROM relation_groups WHERE id=?;

-- name: CreateRelationGroup :exec
INSERT INTO relation_groups(id,target_id,creator,action_json) VALUES(?,?,?,?);

-- name: ResetRelationGroup :exec
UPDATE relation_groups SET action_json=?,released_revision=NULL,overridden_revision=NULL WHERE id=? AND active=1;

-- name: ReleaseRelationGroup :exec
UPDATE relation_groups SET released_revision=? WHERE id=? AND active=1;

-- name: ClearRelationGroup :exec
UPDATE relation_groups SET active=0 WHERE id=?;

-- name: OverrideManagedGroup :exec
UPDATE relation_groups SET overridden_revision=? WHERE target_id=? AND active=1 AND released_revision IS NULL AND overridden_revision IS NULL AND id<>?;
