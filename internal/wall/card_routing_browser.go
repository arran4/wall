package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

func enrichAgentPreference(q cardQueryer, p Principal, c *Card) error {
	c.PreferredAgent = ""
	if !p.Owner {
		return nil
	}
	e := q.QueryRow("SELECT preferred_agent FROM card_agent_preferences WHERE card_id=?", c.ID).Scan(&c.PreferredAgent)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	return e
}

// Preference changes only advisory owner metadata. The authoritative assignment,
// pending offer, next actor, visibility grants and lifecycle are unchanged.
func (s *Store) setAgentPreference(id string, revision int64, preferred string) error {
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
	if revision < 1 || c.Revision != revision {
		return ErrConflict
	}
	if e = enrichAgentPreference(tx, owner, &c); e != nil {
		return e
	}
	if preferred == c.PreferredAgent {
		return nil
	}
	if preferred != "" {
		candidates, e := eligibleReplyAgents(tx, id)
		if e != nil {
			return e
		}
		if preferred == firstAvailableAgent {
			if len(candidates) == 0 {
				return fmt.Errorf("%w: first available requires an eligible writer", ErrConflict)
			}
		} else if _, ok := candidates[preferred]; !ok {
			return ErrScope
		}
		if _, e = tx.Exec("INSERT INTO card_agent_preferences(card_id,preferred_agent) VALUES(?,?) ON CONFLICT(card_id) DO UPDATE SET preferred_agent=excluded.preferred_agent", id, preferred); e != nil {
			return e
		}
	} else if _, e = tx.Exec("DELETE FROM card_agent_preferences WHERE card_id=?", id); e != nil {
		return e
	}
	r, e := tx.Exec("UPDATE cards SET revision=revision+1,updated=? WHERE id=? AND revision=?", s.stamp(), id, revision)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrConflict
	}
	if e = recordChange(tx, id, "card_updated", 0, "", ""); e != nil {
		return e
	}
	return tx.Commit()
}

// Direct owner Send uses the same transaction and candidate snapshot as a
// reply-and-send. It does not manufacture a comment or complete the card.
func (s *Store) sendCard(id string, revision int64, destination, agentID string) error {
	if revision < 1 {
		return ErrConflict
	}
	if destination != "agent" && agentID != "" {
		return ErrInvalid
	}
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
	if c.Revision != revision || c.Status != "inbox" {
		return ErrConflict
	}
	if e = enrichCard(tx, owner, &c); e != nil {
		return e
	}
	switch destination {
	case "agent":
		if agentID == "" {
			return ErrInvalid
		}
		e = s.sendReplyToAgent(tx, c, agentID)
	case NextOwner, NextNone:
		e = s.routeOwnerOrNoneTx(tx, c, destination)
	default:
		return ErrInvalid
	}
	if e != nil {
		return e
	}
	return tx.Commit()
}

// routeOwnerOrNoneTx is used by direct header routing, reply and Options.
// A currently selected queue without an outstanding offer is a genuine no-op.
func (s *Store) routeOwnerOrNoneTx(tx *sql.Tx, c Card, destination string) error {
	if destination != NextOwner && destination != NextNone {
		return ErrInvalid
	}
	if c.ClaimPending && destination == NextOwner {
		return s.cancelClaimOfferTx(tx, c)
	}
	if c.NextActor == destination && !c.ClaimPending {
		return nil
	}
	if e := clearClaimOffer(tx, c.ID); e != nil {
		return e
	}
	return s.finishClaimRoute(tx, owner, c, destination)
}

func (a *App) editAgentPreference(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	revision, e := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
	if e != nil || len(r.PostForm["preferred_agent"]) != 1 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if e = a.store.setAgentPreference(id, revision, r.PostForm.Get("preferred_agent")); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(id)
	http.Redirect(w, r, cardActionDestination(r, id), http.StatusSeeOther)
}
func (a *App) sendCardTo(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	revision, e := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
	if e != nil || len(r.PostForm["destination"]) != 1 || len(r.PostForm["send_agent"]) > 1 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if e = a.store.sendCard(id, revision, r.PostForm.Get("destination"), r.PostForm.Get("send_agent")); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(id)
	http.Redirect(w, r, cardActionDestination(r, id), http.StatusSeeOther)
}

func (d pageData) NextDisplay() string {
	c := d.Card
	if c.ClaimPending {
		return "any agent"
	}
	switch c.NextActor {
	case NextOwner:
		return "you"
	case NextAssignedAgent:
		if c.RoutingIssue != "" {
			return "agent not eligible"
		}
		if c.Assignment != nil && c.Assignment.Reachable {
			return c.Assignment.AgentName
		}
		return "agent assignment unavailable"
	default:
		return "no pending action"
	}
}
func (d pageData) QueuePillLabel() string {
	if d.Card.Status != "inbox" {
		return displayCardStatus(d.Card.Status)
	}
	switch d.NextDisplay() {
	case "you":
		return "My queue"
	case "any agent":
		return "Any agent"
	case "no pending action":
		return "No pending action"
	default:
		return d.NextDisplay()
	}
}
func (d pageData) AssignmentAddsContext() bool {
	return d.Card.Assignment != nil && (d.Card.NextActor != NextAssignedAgent || !d.Card.Assignment.Reachable || d.Card.RoutingIssue != "" || d.Card.Status != "inbox")
}
func (d pageData) RouteTooltip() string {
	msg := "Status: " + displayCardStatus(d.Card.Status)
	if !terminalStatus(d.Card.Status) {
		msg += " · Next: " + d.NextDisplay()
	}
	if d.Card.Assignment != nil {
		msg += " · Assigned: " + d.Card.Assignment.AgentName
	}
	return msg
}
func (d pageData) AgentChoiceLabel(c assignmentChoice) string {
	// Multiple grants for the same identity are collapsed by ReplyAgentChoices.
	// Distinct connections sharing a name get a stable short suffix, not a raw
	// access tag (access grants are a separate concept).
	same := 0
	for _, other := range d.ReplyAgentChoices() {
		if other.Name == c.Name {
			same++
		}
	}
	if same > 1 && len(c.AgentID) >= 8 {
		return c.Name + " (" + c.AgentID[:8] + ")"
	}
	return c.Name
}

func (d pageData) CanDirectSend() bool {
	if d.ReplySendReason() != "" {
		return false
	}
	choices := d.ReplyAgentChoices()
	return d.Card.NextActor != NextAssignedAgent || d.Card.Assignment == nil || len(choices) != 1 || choices[0].AgentID != d.Card.Assignment.AgentID
}

func (d pageData) ReplyOwnerQueueLabel() string {
	if d.Card.NextActor == NextOwner && !d.Card.ClaimPending {
		return "Keep in my queue"
	}
	return "Move to my queue"
}
func (d pageData) ReplyNoneQueueLabel() string {
	if d.Card.NextActor == NextNone && !d.Card.ClaimPending {
		return "Keep no pending action"
	}
	return "No pending action"
}
func (d pageData) ReplyAgentQueueLabel() string {
	if d.Card.NextActor == NextAssignedAgent && d.Card.Assignment != nil {
		if !d.CanDirectSend() && d.ReplySendReason() == "" {
			return "Keep in current agent queue"
		}
		return "Send to agent queue (choose recipient)"
	}
	return "Send to agent queue"
}
func (d pageData) ReplyOwnerQueueReason() string {
	if d.Card.Status != "inbox" {
		return "Return the card to an active queue explicitly first."
	}
	return ""
}
