-- +goose Up
-- Due hints are durable; retain the exact legacy interval schedule and report
-- ordering. No existing resource becomes scheduled at a different time.
ALTER TABLE resource_links ADD COLUMN schedule_mode TEXT NOT NULL DEFAULT 'interval' CHECK(schedule_mode IN ('interval','cron'));
ALTER TABLE resource_links ADD COLUMN schedule_cron TEXT NOT NULL DEFAULT '';
ALTER TABLE resource_links ADD COLUMN schedule_zone TEXT NOT NULL DEFAULT '';
ALTER TABLE resource_links ADD COLUMN next_due_ms INTEGER NOT NULL DEFAULT 0;
UPDATE resource_links SET next_due_ms=COALESCE((SELECT MAX(o.checked_ms)+resource_links.check_minutes*60000 FROM resource_observations o WHERE o.resource_id=resource_links.id),0);
CREATE INDEX resource_due_hints ON resource_links(paused,next_due_ms,id);
-- +goose Down
-- Cron schedules cannot safely be represented as an old numeric interval.
CREATE TEMP TABLE wall_refuse_resource_schedule_downgrade(ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_resource_schedule_downgrade VALUES(0);
