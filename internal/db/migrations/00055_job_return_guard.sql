-- +goose Up
-- NULL preserves the legacy append-only capability; only a new explicit grant
-- may carry the pre-authorized routing revision.
ALTER TABLE job_upload_grants ADD COLUMN return_revision INTEGER CHECK(return_revision > 0);

-- +goose Down
-- Refuse to silently broaden or discard a capability's recorded scope.
CREATE TEMP TABLE wall_refuse_job_return_downgrade(ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_job_return_downgrade VALUES(0);
