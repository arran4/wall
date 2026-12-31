package wall

import (
	"database/sql"
	"errors"
	"fmt"
)

const (
	NextOwner         = "owner"
	NextAssignedAgent = "assigned_agent"
	NextNone          = "none"
)

func nextActorValid(v string) bool { return v == NextOwner || v == NextAssignedAgent || v == NextNone }

// Valid assignment is independent from a card's visible tags. The stable
// assignee must still hold the selected exact access anchor and write grant.
func actionAssignee(q cardQueryer, id string) (string, bool, error) {
	var agent string
	var eligible bool
	e := q.QueryRow(`SELECT x.agent_id,
   (a.revoked=0 AND COALESCE(g.scope=?,a.can_write) AND EXISTS(
       SELECT 1 FROM agent_tags at JOIN tags t ON t.tag=at.tag
       WHERE at.agent_id=x.agent_id AND at.tag=x.tag AND t.card_id=x.card_id))
   FROM card_assignments x JOIN agents a ON a.id=x.agent_id LEFT JOIN oauth_grants g ON g.id=a.id
   WHERE x.card_id=?`, oauthScope, id).Scan(&agent, &eligible)
	if errors.Is(e, sql.ErrNoRows) {
		return "", false, nil
	}
	return agent, eligible, e
}

// Explicit routing updates are authorized by assignment, not by visibility
// alone. A scoped peer cannot take over or redirect another agent's work.
func validateNextActor(q cardQueryer, p Principal, target Card, desired string) error {
	if !nextActorValid(desired) {
		return ErrInvalid
	}
	agent, valid, e := actionAssignee(q, target.ID)
	if e != nil {
		return e
	}
	if !p.Owner && (!valid || agent != p.ID) {
		return ErrScope
	}
	if desired == NextAssignedAgent && !valid {
		return fmt.Errorf("%w: no eligible assigned writer", ErrConflict)
	}
	return nil
}

// Create an assignment for an authenticated creating agent; the tag is only
// the existing exact-grant anchor, never the identity or a new grant.
func creationAssignment(q cardQueryer, p Principal, tags []string, preferred string) (*CardAssignment, error) {
	if p.Owner {
		return nil, nil
	}
	allowed, e := grants(q, p)
	if e != nil {
		return nil, e
	}
	_, preferred, e = resolveNamespace(q, preferred)
	if e != nil {
		return nil, e
	}
	if preferred != "" && contains(tags, preferred) && contains(allowed, preferred) {
		return &CardAssignment{AgentID: p.ID, Tag: preferred}, nil
	}
	for _, tag := range allowed {
		if contains(tags, tag) {
			return &CardAssignment{AgentID: p.ID, Tag: tag}, nil
		}
	}
	return nil, ErrScope
}

// Current owner work is deliberately conservative: an unresolved legacy or
// unaddressed action remains owner work until explicitly classified/routed.
func pendingOwnerActions(q cardQueryer, id string) (int, error) {
	var n int
	e := q.QueryRow(`SELECT count(*) FROM posts p LEFT JOIN post_done d ON d.post_id=p.id
 WHERE p.card_id=? AND p.private=0 AND d.post_id IS NULL
 AND (p.kind='legacy' OR (p.kind='action' AND (p.intended_actor IS NULL OR p.intended_actor='owner')))`, id).Scan(&n)
	return n, e
}

func actionForPredicate(p Principal, value string, now int64) (string, []any, error) {
	if value == "me" {
		value = NextAssignedAgent
		if p.Owner {
			value = NextOwner
		}
	}
	if !nextActorValid(value) {
		return "", nil, ErrInvalid
	}
	if value == NextNone {
		return "(c.next_actor=? AND NOT EXISTS(SELECT 1 FROM card_claim_offers f WHERE f.card_id=c.id))", []any{value}, nil
	}
	query := "(c.status='inbox' AND c.next_actor=?"
	args := []any{value}
	if value == NextAssignedAgent {
		query += ` AND EXISTS(SELECT 1 FROM card_assignments x JOIN agents a ON a.id=x.agent_id LEFT JOIN oauth_grants g ON g.id=a.id
 WHERE x.card_id=c.id AND a.revoked=0 AND COALESCE(g.scope=?,a.can_write)
 AND EXISTS(SELECT 1 FROM agent_tags at JOIN tags t ON t.tag=at.tag WHERE at.agent_id=x.agent_id AND at.tag=x.tag AND t.card_id=x.card_id)`
		args = append(args, oauthScope)
		if !p.Owner {
			query += " AND x.agent_id=?"
			args = append(args, p.ID)
		}
		query += ")"
	}
	return query + ")", args, nil
}

// A genuine owner reply can hand work back for verification without resolving
// the addressed action. Unknown legacy or multiple owner actions stay parked
// with the owner until they explicitly choose a disposition.
func defaultOwnerReplyDestination(q cardQueryer, p Principal, card Card, meta PostMetadata) (string, error) {
	if !p.Owner || card.Status != "inbox" || card.NextActor != NextOwner || meta.Kind == CommentInformation || meta.Kind == CommentSummary || meta.NextActor != "" {
		return "", nil
	}
	_, valid, e := actionAssignee(q, card.ID)
	if e != nil || !valid {
		return "", e
	}
	n, e := pendingOwnerActions(q, card.ID)
	if e != nil {
		return "", e
	}
	if n == 0 {
		return NextAssignedAgent, nil
	}
	if n != 1 {
		return "", nil
	}
	var addressed int
	e = q.QueryRow(`SELECT count(*) FROM posts p LEFT JOIN post_done d ON d.post_id=p.id WHERE p.card_id=? AND p.private=0 AND p.kind='action' AND p.intended_actor='owner' AND d.post_id IS NULL`, card.ID).Scan(&addressed)
	if e != nil {
		return "", e
	}
	if addressed == 1 {
		return NextAssignedAgent, nil
	}
	return "", nil
}
