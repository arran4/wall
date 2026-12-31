-- +goose Up
-- One explicit pending offer is separate from the authoritative assignment.
-- Snapshot candidate identities, not access grants. Claim rechecks live grants.
CREATE TABLE card_claim_offers (
    card_id TEXT PRIMARY KEY REFERENCES cards(id) ON DELETE CASCADE,
    opened_revision INTEGER NOT NULL,
    previous_agent_id TEXT NOT NULL DEFAULT '',
    previous_tag TEXT NOT NULL DEFAULT '',
    previous_pending INTEGER NOT NULL DEFAULT 0 CHECK(previous_pending IN (0,1))
);
CREATE TABLE card_claim_candidates (
    card_id TEXT NOT NULL REFERENCES card_claim_offers(card_id) ON DELETE CASCADE,
    agent_id TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    PRIMARY KEY(card_id,agent_id)
);
CREATE INDEX card_claim_candidate_agent ON card_claim_candidates(agent_id,card_id);

-- +goose Down
-- Refuse to discard pending offers on downgrade.
CREATE TEMP TABLE wall_refuse_claim_offer_downgrade(ok INTEGER NOT NULL CHECK(ok=1));
INSERT INTO wall_refuse_claim_offer_downgrade VALUES(0);
