package wall

import (
	"database/sql"
	"fmt"
)

// A named or first-available destination is an explicit owner authorization to
// route at wake time, not a grant, current assignment, or active queue entry.
func validateTimerDestination(q cardQueryer, p Principal, card Card, action RelationAction, recipient string) error {
	if recipient == "" {
		return validateTimerReturnActor(q, p, card, action.NextActor)
	}
	if !p.Owner {
		return ErrScope
	}
	if action.Status != "inbox" || action.NextActor != NextAssignedAgent || len(recipient) > 160 {
		return ErrInvalid
	}
	agents, e := eligibleReplyAgents(q, card.ID)
	if e != nil {
		return e
	}
	if recipient == firstAvailableAgent {
		if len(agents) > 0 {
			return nil
		}
	} else if _, ok := agents[recipient]; ok {
		return nil
	}
	return fmt.Errorf("%w: scheduled recipient is not an eligible writer", ErrConflict)
}

// Set only assignment metadata before the single guarded status/route
// transition. A due timer uses a savepoint; cancellation uses its own
// transaction. No intermediate Inbox or claim is visible or triggers rules.
func (s *Store) applyTimerDestination(tx *sql.Tx, before Card, action RelationAction, recipient string, auth workflowStatusAuthority) (Card, bool, error) {
	if recipient != "" {
		if e := validateTimerDestination(tx, auth.Actor, before, action, recipient); e != nil {
			return before, false, e
		}
		agents, e := eligibleReplyAgents(tx, before.ID)
		if e != nil {
			return before, false, e
		}
		if recipient == firstAvailableAgent {
			if len(agents) > 1 {
				if e = prepareClaimOffer(tx, before); e != nil {
					return before, false, e
				}
				action.NextActor = NextNone
			} else {
				for id := range agents {
					recipient = id
				}
			}
		}
		if action.NextActor == NextAssignedAgent {
			if e = prepareNamedReplyAssignment(tx, before, recipient, agents[recipient]); e != nil {
				return before, false, e
			}
		}
	}
	return s.applyWorkflowAction(tx, before, action, auth)
}
