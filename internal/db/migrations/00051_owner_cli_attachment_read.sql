-- +goose Up
-- Existing tokens and pending device authorizations keep append-only semantics.
ALTER TABLE owner_cli_tokens ADD COLUMN permission TEXT NOT NULL DEFAULT 'append' CHECK(permission IN ('append','read','append_read'));
ALTER TABLE cli_device_logins ADD COLUMN permission TEXT NOT NULL DEFAULT 'append' CHECK(permission IN ('append','read','append_read'));
-- +goose Down
-- Dropping permission would silently broaden read-only credentials to append.
CREATE TEMP TABLE wall_refuse_cli_permission_downgrade(ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_cli_permission_downgrade VALUES(0);
