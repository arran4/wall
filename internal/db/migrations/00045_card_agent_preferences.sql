-- +goose Up
-- A preference is advisory owner UI metadata, not an assignment, grant or offer.
CREATE TABLE card_agent_preferences(
    card_id TEXT PRIMARY KEY REFERENCES cards(id) ON DELETE CASCADE,
    preferred_agent TEXT NOT NULL CHECK(preferred_agent<>'')
);
-- +goose Down
CREATE TEMP TABLE wall_refuse_agent_preference_downgrade(ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_agent_preference_downgrade VALUES(0);
