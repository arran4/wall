-- +goose Up
ALTER TABLE cli_device_logins ADD COLUMN requested_json TEXT NOT NULL DEFAULT '';
ALTER TABLE cli_device_logins ADD COLUMN review_session_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE cli_device_logins ADD COLUMN approved_minutes INTEGER NOT NULL DEFAULT 0;
-- +goose Down
-- Old pending device approvals are ephemeral. Recreate the prior schema on downgrade.
ALTER TABLE cli_device_logins DROP COLUMN approved_minutes;
ALTER TABLE cli_device_logins DROP COLUMN review_session_hash;
ALTER TABLE cli_device_logins DROP COLUMN requested_json;
