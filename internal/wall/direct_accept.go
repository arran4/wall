package wall

// DirectAcceptInput is an explicit acceptance of work the owner just directed
// to the authenticated agent by card URL. It is not a discovery or grant API.
type DirectAcceptInput struct {
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expected_revision"`
	EventID          string `json:"event_id"`
}

type DirectAcceptReceipt struct {
	Card                Card  `json:"card"`
	AcceptedRevision    int64 `json:"accepted_revision"`
	CurrentOwnership    bool  `json:"current_ownership"`
	Queued              bool  `json:"queued"`
	OwnerActionsPending int   `json:"owner_actions_pending"`
	Replayed            bool  `json:"replayed"`
}

func (s *Store) AcceptCard(p Principal, v DirectAcceptInput) (out DirectAcceptReceipt, err error) {
	if p.Owner {
		return out, ErrScope
	}
	if v.ExpectedRevision < 1 || v.EventID == "" {
		return out, ErrInvalid
	}
	digest, err := mutationDigest(v.EventID, struct {
		Operation string
		Input     DirectAcceptInput
	}{"accept_card", v})
	if err != nil {
		return out, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	c, err := getCard(tx, p, v.ID)
	if err != nil {
		return out, err
	}
	if err = requireWrite(tx, p); err != nil {
		return out, err
	}
	if err = enrichCard(tx, p, &c); err != nil {
		return out, err
	}
	assigned, eligible, err := actionAssignee(tx, c.ID)
	if err != nil {
		return out, err
	}
	pending, err := pendingOwnerActions(tx, c.ID)
	if err != nil {
		return out, err
	}
	current := func(revision int64) bool {
		return eligible && assigned == p.ID && c.Revision == revision && c.Status == "inbox" && c.Schedule == nil
	}
	if found, er := lookupMutation(tx, p, c.ID, "update", v.EventID, digest, &out); found || er != nil {
		if er != nil {
			return out, er
		}
		out.Card, out.Replayed, out.OwnerActionsPending = c, true, pending
		out.CurrentOwnership = current(out.AcceptedRevision)
		out.Queued = out.CurrentOwnership && c.NextActor == NextAssignedAgent
		return out, nil
	}
	if c.Revision != v.ExpectedRevision || c.Status != "inbox" || c.Schedule != nil {
		return out, ErrConflict
	}
	// Hidden or unreachable assignments still belong to someone. Never treat
	// missing assignment display data as an available card.
	if assigned != "" && (assigned != p.ID || !eligible) {
		return out, ErrScope
	}
	if _, offered, er := getClaimOffer(tx, c.ID); er != nil {
		return out, er
	} else if offered {
		return out, ErrConflict
	}
	// Use only one already-shared exact grant. No new tags or permission.
	created := assigned == ""
	if created {
		allowed, er := eligibleReplyAgents(tx, c.ID)
		if er != nil {
			return out, er
		}
		tag, ok := allowed[p.ID]
		if !ok {
			return out, ErrScope
		}
		if _, er = tx.Exec("INSERT INTO card_assignments(card_id,agent_id,tag,pending) VALUES(?,?,?,0)", c.ID, p.ID, tag); er != nil {
			return out, er
		}
	}
	// Do not silently hide a still-open owner action, unknown legacy action,
	// or an explicitly directed notice. Owner notices have their own cursor.
	next := c.NextActor
	if pending == 0 {
		next = NextAssignedAgent
	}
	if created || next != c.NextActor {
		if err = s.finishClaimRoute(tx, p, c, next); err != nil {
			return out, err
		}
		c, err = getCard(tx, p, c.ID)
		if err != nil {
			return out, err
		}
		if err = enrichCard(tx, p, &c); err != nil {
			return out, err
		}
	}
	assigned, eligible, err = actionAssignee(tx, c.ID)
	if err != nil {
		return out, err
	}
	out = DirectAcceptReceipt{Card: c, AcceptedRevision: c.Revision, CurrentOwnership: current(c.Revision), OwnerActionsPending: pending}
	out.Queued = out.CurrentOwnership && c.NextActor == NextAssignedAgent
	if err = recordMutation(tx, p, c.ID, "update", v.EventID, digest, out); err != nil {
		return DirectAcceptReceipt{}, err
	}
	return out, tx.Commit()
}
