-- +goose Up
-- The reserved primary relationship remains the single old Card.link slot.
-- Feature flags are independent of ordinary reference type and identity.
ALTER TABLE card_links ADD COLUMN featured INTEGER NOT NULL DEFAULT 0 CHECK(featured IN (0,1));
UPDATE card_links SET featured=1 WHERE relationship='primary';

-- +goose Down
CREATE TEMP TABLE wall_refuse_featured_references_downgrade (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_featured_references_downgrade VALUES(0);
