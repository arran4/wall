-- +goose Up
-- Existing cursor rows have no reliable timestamp. Do not backfill them.
ALTER TABLE reads ADD COLUMN acknowledged_ms INTEGER;
ALTER TABLE reads ADD COLUMN marked_unread_ms INTEGER;
ALTER TABLE reads ADD COLUMN first_opened_ms INTEGER;

-- +goose Down
-- Restore the pre-upgrade database to preserve recorded timestamps.
CREATE TEMP TABLE wall_refuse_read_timestamps_downgrade (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_read_timestamps_downgrade VALUES(0);
