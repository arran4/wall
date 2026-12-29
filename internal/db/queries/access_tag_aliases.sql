-- name: GetAccessTagAlias :one
SELECT namespace,current_tag FROM access_tag_aliases WHERE alias=?;
