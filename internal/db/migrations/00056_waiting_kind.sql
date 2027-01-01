-- +goose Up
-- Preserve every existing status transition, original reason and receipt. NULL
-- means no explicit manual classification, never infer one from historic prose.
ALTER TABLE card_status_history ADD COLUMN waiting_kind TEXT CHECK(waiting_kind IS NULL OR (to_status='blocked' AND waiting_kind IN ('external_reply','access_or_capability','agent_unavailable','manual_other') AND length(trim(reason))>0));
-- +goose Down
-- A downgrade would discard deliberately classified waiting history.
CREATE TEMP TABLE wall_refuse_waiting_kind_downgrade (ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_waiting_kind_downgrade VALUES(0);
