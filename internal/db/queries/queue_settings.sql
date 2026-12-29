-- name: GetQueueShortcuts :one
SELECT shortcuts FROM queue_settings WHERE principal = ?;

-- name: SaveQueueShortcuts :exec
INSERT INTO queue_settings(principal, shortcuts) VALUES(?, ?)
ON CONFLICT(principal) DO UPDATE SET shortcuts=excluded.shortcuts;
