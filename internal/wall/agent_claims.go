package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

// An offer records the candidate identities selected by an owner at send time.
// Eligibility is checked against current writer grants and the card's existing
// tags at claim time; it never grants or changes visibility.
const firstAvailableAgent = "first_available"

type claimOffer struct {
	PreviousAgent   string
	PreviousTag     string
	PreviousPending bool
}

func getClaimOffer(q cardQueryer, id string) (claimOffer, bool, error) {
	var v claimOffer
	e := q.QueryRow("SELECT previous_agent_id,previous_tag,previous_pending FROM card_claim_offers WHERE card_id=?", id).Scan(&v.PreviousAgent, &v.PreviousTag, &v.PreviousPending)
	if errors.Is(e, sql.ErrNoRows) {
		return v, false, nil
	}
	return v, e == nil, e
}

func eligibleReplyAgents(q cardQueryer, id string) (map[string]string, error) {
	rows, e := q.Query(`SELECT a.id,t.tag FROM agents a JOIN agent_tags t ON t.agent_id=a.id JOIN tags ct ON ct.tag=t.tag
 LEFT JOIN oauth_grants o ON o.id=a.id WHERE ct.card_id=? AND a.revoked=0 AND COALESCE(o.scope=?,a.can_write)
 ORDER BY a.id,t.tag`, id, oauthScope)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var id, tag string
		if e = rows.Scan(&id, &tag); e != nil {
			return nil, e
		}
		if _, ok := result[id]; !ok {
			result[id] = tag
		}
	}
	return result, rows.Err()
}

func eligibleClaimCandidate(q cardQueryer, id, agentID string) (string, error) {
	var tag string
	e := q.QueryRow(`SELECT t.tag FROM card_claim_candidates cc JOIN agents a ON a.id=cc.agent_id
 JOIN agent_tags t ON t.agent_id=a.id JOIN tags ct ON ct.tag=t.tag AND ct.card_id=cc.card_id
 LEFT JOIN oauth_grants o ON o.id=a.id
 WHERE cc.card_id=? AND cc.agent_id=? AND a.revoked=0 AND COALESCE(o.scope=?,a.can_write) ORDER BY t.tag LIMIT 1`, id, agentID, oauthScope).Scan(&tag)
	if errors.Is(e, sql.ErrNoRows) {
		return "", ErrScope
	}
	return tag, e
}

// The claimable query is deliberately different from ActionFor(me). Owner
// sees every outstanding offer even when no writer remains or it is dormant.
func claimablePredicate(p Principal) (string, []any) {
	if p.Owner {
		return "EXISTS(SELECT 1 FROM card_claim_offers f WHERE f.card_id=c.id)", nil
	}
	return `(c.status='inbox' AND c.next_actor='none' AND NOT EXISTS(SELECT 1 FROM card_assignments x WHERE x.card_id=c.id)
 AND EXISTS(SELECT 1 FROM card_claim_candidates cc JOIN agents a ON a.id=cc.agent_id LEFT JOIN oauth_grants o ON o.id=a.id
 WHERE cc.card_id=c.id AND cc.agent_id=? AND a.revoked=0 AND COALESCE(o.scope=?,a.can_write)
 AND EXISTS(SELECT 1 FROM agent_tags t JOIN tags ct ON ct.tag=t.tag WHERE t.agent_id=a.id AND ct.card_id=c.id)))`, []any{p.ID, oauthScope}
}

func enrichClaimOffer(q cardQueryer, p Principal, c *Card) error {
	c.ClaimPending, c.CanClaim = false, false
	if p.Owner {
		_, ok, e := getClaimOffer(q, c.ID)
		c.ClaimPending = ok
		return e
	}
	if c.Status != "inbox" || c.NextActor != NextNone || c.Assignment != nil {
		return nil
	}
	_, e := eligibleClaimCandidate(q, c.ID, p.ID)
	if errors.Is(e, ErrScope) {
		return nil
	}
	if e != nil {
		return e
	}
	c.ClaimPending, c.CanClaim = true, true
	return nil
}

func clearClaimOffer(tx *sql.Tx, id string) error {
	_, e := tx.Exec("DELETE FROM card_claim_offers WHERE card_id=?", id)
	return e
}

func (s *Store) openClaimOffer(tx *sql.Tx, before Card) error {
	if e := prepareClaimOffer(tx, before); e != nil {
		return e
	}
	return s.finishClaimRoute(tx, owner, before, NextNone)
}

// Prepare assignment metadata only; timer wake commits the final lifecycle
// and route in the same shared workflow transition.
func prepareClaimOffer(tx *sql.Tx, before Card) error {
	candidates, e := eligibleReplyAgents(tx, before.ID)
	if e != nil {
		return e
	}
	if len(candidates) < 2 {
		return fmt.Errorf("%w: First available requires two eligible agents", ErrConflict)
	}
	prior, ok, e := getClaimOffer(tx, before.ID)
	if e != nil {
		return e
	}
	if !ok && before.Assignment != nil {
		prior = claimOffer{before.Assignment.AgentID, before.Assignment.Tag, before.Assignment.Pending}
	}
	if e = clearClaimOffer(tx, before.ID); e != nil {
		return e
	}
	if _, e = tx.Exec("DELETE FROM card_assignments WHERE card_id=?", before.ID); e != nil {
		return e
	}
	if _, e = tx.Exec("INSERT INTO card_claim_offers(card_id,opened_revision,previous_agent_id,previous_tag,previous_pending) VALUES(?,?,?,?,?)", before.ID, before.Revision+1, prior.PreviousAgent, prior.PreviousTag, prior.PreviousPending); e != nil {
		return e
	}
	for agent := range candidates {
		if _, e = tx.Exec("INSERT INTO card_claim_candidates(card_id,agent_id) VALUES(?,?)", before.ID, agent); e != nil {
			return e
		}
	}
	return nil
}

// Revise once even if the visible next actor did not change (assignment or
// offer state changed). Existing workflow and dependency override audit applies.
func (s *Store) finishClaimRoute(tx *sql.Tx, p Principal, before Card, nextActor string) error {
	after := before
	after.NextActor = nextActor
	after.Revision++
	after.Updated = s.stamp()
	res, e := tx.Exec("UPDATE cards SET next_actor=?,revision=revision+1,updated=? WHERE id=? AND revision=?", nextActor, after.Updated, before.ID, before.Revision)
	if e != nil {
		return e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrConflict
	}
	if e = recordStatusTransition(tx, before, after, "", workflowStatusAuthority{Actor: p, Source: "manual", OwnerAuthorized: p.Owner}, after.Updated); e != nil {
		return e
	}
	// Even a same-actor reassignment or repeated offer is a manual override of
	// a managed group, as with owner SetAssignment.
	if _, e = tx.Exec("UPDATE relation_groups SET overridden_revision=? WHERE target_id=? AND active=1 AND released_revision IS NULL AND overridden_revision IS NULL", after.Revision, before.ID); e != nil {
		return e
	}
	if e = recordChange(tx, before.ID, "card_updated", 0, "", ""); e != nil {
		return e
	}
	if e = enrichCard(tx, owner, &after); e != nil {
		return e
	}
	return s.applyRelations(tx, p, before, after)
}

func (s *Store) sendReplyToAgent(tx *sql.Tx, before Card, agentID string) error {
	agents, e := eligibleReplyAgents(tx, before.ID)
	if e != nil {
		return e
	}
	if agentID == firstAvailableAgent {
		switch len(agents) {
		case 0:
			return fmt.Errorf("%w: First available requires an eligible agent", ErrConflict)
		case 1:
			for id := range agents {
				agentID = id
			}
		default:
			return s.openClaimOffer(tx, before)
		}
	}
	tag, ok := agents[agentID]
	if !ok {
		return fmt.Errorf("%w: selected agent is no longer eligible", ErrConflict)
	}
	if before.NextActor == NextAssignedAgent && before.Assignment != nil && before.Assignment.AgentID == agentID && !before.ClaimPending {
		return nil
	}
	if e := prepareNamedReplyAssignment(tx, before, agentID, tag); e != nil {
		return e
	}
	return s.finishClaimRoute(tx, owner, before, NextAssignedAgent)
}

func prepareNamedReplyAssignment(tx *sql.Tx, before Card, agentID, tag string) error {
	var e error
	pending := false
	if before.Assignment != nil && before.Assignment.AgentID == agentID {
		// Keep the existing valid access anchor, and its triage state.
		var valid bool
		if e = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM tags ct JOIN agent_tags t ON t.tag=ct.tag WHERE ct.card_id=? AND t.agent_id=? AND t.tag=?)", before.ID, agentID, before.Assignment.Tag).Scan(&valid); e != nil {
			return e
		}
		if valid {
			tag = before.Assignment.Tag
		}
		pending = before.Assignment.Pending
	}
	if e = clearClaimOffer(tx, before.ID); e != nil {
		return e
	}
	if _, e = tx.Exec("INSERT INTO card_assignments(card_id,agent_id,tag,pending) VALUES(?,?,?,?) ON CONFLICT(card_id) DO UPDATE SET agent_id=excluded.agent_id,tag=excluded.tag,pending=excluded.pending", before.ID, agentID, tag, pending); e != nil {
		return e
	}
	return nil
}

type ClaimCardInput struct {
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expected_revision"`
	EventID          string `json:"event_id"`
}

type ClaimReceipt struct {
	Card             Card  `json:"card"`
	ClaimedRevision  int64 `json:"claimed_revision"`
	CurrentOwnership bool  `json:"current_ownership"`
}

func (s *Store) ClaimCard(p Principal, v ClaimCardInput) (ClaimReceipt, error) {
	var out ClaimReceipt
	if p.Owner {
		return out, ErrScope
	}
	if v.ExpectedRevision < 1 || v.EventID == "" {
		return out, ErrInvalid
	}
	digest, e := mutationDigest(v.EventID, struct {
		Operation string
		Input     ClaimCardInput
	}{"claim_card", v})
	if e != nil {
		return out, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	c, e := getCard(tx, p, v.ID)
	if e != nil {
		return out, e
	}
	if e = requireWrite(tx, p); e != nil {
		return out, e
	}
	// Existing typed update receipt, with a distinct typed digest. An exact
	// retry does not reassign a card, even after an explicit owner override.
	if found, err := lookupMutation(tx, p, v.ID, "update", v.EventID, digest, &out); found || err != nil {
		if err != nil {
			return out, err
		}
		if e = enrichCard(tx, p, &c); e != nil {
			return out, e
		}
		out.Card = c
		assigned, valid, err := actionAssignee(tx, c.ID)
		out.CurrentOwnership = err == nil && valid && assigned == p.ID && c.NextActor == NextAssignedAgent && c.Status == "inbox" && c.Revision == out.ClaimedRevision
		return out, err
	}
	if c.Revision != v.ExpectedRevision || c.Status != "inbox" || c.NextActor != NextNone {
		return out, ErrConflict
	}
	tag, e := eligibleClaimCandidate(tx, c.ID, p.ID)
	if e != nil {
		return out, e
	}
	if e = enrichCard(tx, p, &c); e != nil {
		return out, e
	}
	// The unique card assignment row is a second line of defence.
	if _, e = tx.Exec("INSERT INTO card_assignments(card_id,agent_id,tag,pending) VALUES(?,?,?,0)", c.ID, p.ID, tag); e != nil {
		return out, e
	}
	if e = clearClaimOffer(tx, c.ID); e != nil {
		return out, e
	}
	if e = s.finishClaimRoute(tx, p, c, NextAssignedAgent); e != nil {
		return out, e
	}
	after, e := getCard(tx, p, c.ID)
	if e != nil {
		return out, e
	}
	if e = enrichCard(tx, p, &after); e != nil {
		return out, e
	}
	out = ClaimReceipt{after, c.Revision + 1, after.NextActor == NextAssignedAgent && after.Status == "inbox" && after.Assignment != nil && after.Assignment.AgentID == p.ID}
	if e = recordMutation(tx, p, c.ID, "update", v.EventID, digest, out); e != nil {
		return ClaimReceipt{}, e
	}
	return out, tx.Commit()
}

func (s *Store) cancelClaimOffer(id string, revision int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	c, e := getCard(tx, owner, id)
	if e != nil {
		return e
	}
	if revision < 1 || c.Revision != revision || terminalStatus(c.Status) {
		return ErrConflict
	}
	if e = enrichCard(tx, owner, &c); e != nil {
		return e
	}
	if e = s.cancelClaimOfferTx(tx, c); e != nil {
		return e
	}
	return tx.Commit()
}

// Shared transactional cancellation, including restoration of an eligible prior assignee.
func (s *Store) cancelClaimOfferTx(tx *sql.Tx, c Card) error {
	id := c.ID
	prior, ok, e := getClaimOffer(tx, id)
	if e != nil {
		return e
	}
	if !ok {
		return ErrConflict
	}
	// A previous assignee remains optional metadata only if still eligible.
	if prior.PreviousAgent != "" {
		agents, e := eligibleReplyAgents(tx, id)
		if e != nil {
			return e
		}
		if tag, ok := agents[prior.PreviousAgent]; ok {
			var valid bool
			if e = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM tags ct JOIN agent_tags t ON t.tag=ct.tag WHERE ct.card_id=? AND t.agent_id=? AND t.tag=?)", id, prior.PreviousAgent, prior.PreviousTag).Scan(&valid); e != nil {
				return e
			}
			if valid {
				tag = prior.PreviousTag
			}
			if _, e = tx.Exec("INSERT INTO card_assignments(card_id,agent_id,tag,pending) VALUES(?,?,?,?)", id, prior.PreviousAgent, tag, prior.PreviousPending); e != nil {
				return e
			}
		}
	}
	if e = clearClaimOffer(tx, id); e != nil {
		return e
	}
	return s.finishClaimRoute(tx, owner, c, NextOwner)
}
func (a *App) cancelAgentClaim(w http.ResponseWriter, r *http.Request, s Session) {
	revision, e := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
	if e != nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	id := r.PathValue("id")
	if e = a.store.cancelClaimOffer(id, revision); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(id)
	http.Redirect(w, r, cardActionDestination(r, id), http.StatusSeeOther)
}
