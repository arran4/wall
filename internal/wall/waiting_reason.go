package wall

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/arran4/wall/internal/db/sqlc"
)

func waitingReleaseStatus(status string) bool {
	switch canonicalStatus(status) {
	case "inbox", "planned", "backlog":
		return true
	}
	return false
}

func waitingScopeDenied(err error) bool {
	return errors.Is(err, ErrScope) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict) || errors.Is(err, ErrInvalid)
}

// Validate before mutating the card: rule and timer callers can record a
// denied action and commit the initiating transaction. Rejecting after UPDATE
// would leave a partial state change.
func (s *Store) validateWaitingReason(q cardQueryer, before, after Card, reason string, auth workflowStatusAuthority) error {
	if before.Status == after.Status || after.Status != "blocked" && after.Status != "hold" {
		return nil
	}
	if strings.TrimSpace(reason) != "" {
		return nil
	}
	// Existing timer restoration is not a newly authored waiting disposition.
	if auth.Source == "schedule" && before.Status == "scheduled" {
		return nil
	}
	if after.Status == "blocked" && after.ID != "" {
		evidence, err := s.waitingEvidence(q, before, after, auth, true)
		if err != nil {
			return err
		}
		if len(evidence) > 0 {
			return nil
		}
	}
	detail := "status_reason is required for Hold"
	if after.Status == "blocked" {
		detail = "status_reason or an active unsatisfied release prerequisite is required for Blocked"
	}
	return fmt.Errorf("%w: %w: %s", ErrWorkflowTransition, ErrInvalid, detail)
}

// Derive a reason from existing scoped rules, not arbitrary links. A
// prospective status/labels snapshot lets us assess the actual target guard.
func (s *Store) waitingEvidence(q cardQueryer, before, after Card, auth workflowStatusAuthority, changing bool) ([]queueBlocker, error) {
	if after.Status != "blocked" || after.ID == "" {
		return nil, nil
	}
	var out []queueBlocker
	principals := append([]Principal{auth.Actor}, auth.Restrictions...)
	if auth.TimerEditorID != "" {
		principals = append(principals, Principal{ID: auth.TimerEditorID})
	}
	add := func(id, title, status string) {
		for _, b := range out {
			if b.ID == id {
				return
			}
		}
		out = append(out, queueBlocker{ID: id, Title: title, Status: status})
	}
	rules, err := readRelations(q, "target_id=? AND enabled=1 AND group_id IS NULL AND EXISTS(SELECT 1 FROM rule_triggers WHERE relation_id=card_relations.id AND kind='source_becomes_matching')", after.ID)
	if err != nil {
		return nil, err
	}
	for _, r := range rules {
		if r.SourceID == after.ID || !waitingReleaseStatus(r.Action.Status) || !r.TargetCondition.matches(after) || changing && invalidationTransition(r, cardTransition{before, after}) != "" {
			continue
		}
		creator := owner
		if r.CreatorID != "" {
			creator = Principal{ID: r.CreatorID}
		}
		denied := false
		for _, actor := range append(append([]Principal{}, principals...), creator) {
			if err = checkRelationGrant(q, actor, r.SourceID, after.ID); waitingScopeDenied(err) {
				denied = true
				break
			} else if err != nil {
				return nil, err
			}
		}
		if denied {
			continue
		}
		source, err := relationCard(q, auth.Actor, r.SourceID)
		if waitingScopeDenied(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if r.Condition.matches(source) {
			continue
		}
		if r.Action.NextActor != "" {
			if err = validateNextActor(q, creator, after, r.Action.NextActor); waitingScopeDenied(err) {
				continue
			} else if err != nil {
				return nil, err
			}
		}
		add(source.ID, source.Title, source.Status)
	}
	// A manual transition overrides a managed group; only the group compiler
	// itself may rely on the group it is establishing. Presentation can show
	// existing active groups without implying a manual override is permitted.
	if !changing || auth.ManagedGroupID != "" {
		var id string
		err = q.QueryRow("SELECT id FROM relation_groups WHERE target_id=? AND active=1 AND released_revision IS NULL AND overridden_revision IS NULL", after.ID).Scan(&id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil && (!changing || id == auth.ManagedGroupID) {
			g, err := sqlc.New(q).GetRelationGroup(context.Background(), id)
			if err != nil {
				return nil, err
			}
			edges, err := groupMemberEdges(q, id)
			if err != nil {
				return nil, err
			}
			action, err := groupAction(g)
			if err != nil {
				return nil, err
			}
			if waitingReleaseStatus(action.Status) {
				met, err := s.groupSatisfied(q, g, edges, principals)
				if err != nil && !waitingScopeDenied(err) {
					return nil, err
				}
				if err == nil && !met {
					if action.NextActor != "" {
						err = validateNextActor(q, groupActor(g), after, action.NextActor)
					}
					if err != nil && !waitingScopeDenied(err) {
						return nil, err
					}
					if err == nil {
						for _, edge := range edges {
							source, err := relationCard(q, auth.Actor, edge.SourceID)
							if err != nil {
								return nil, err
							}
							if !edge.Condition.matches(source) {
								add(source.ID, source.Title, source.Status)
							}
						}
					}
				}
			}
		}
	}
	// Resource mappings only fire for a newly owner-verified state. An
	// unmapped, paused or already-confirmed state cannot justify a new block.
	rows, err := q.Query("SELECT id FROM resource_links WHERE card_id=? AND paused=0 ORDER BY id", after.ID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		resource, err := getResource(q, auth.Actor, id)
		if waitingScopeDenied(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		prior, _, err := latestVerified(q, id)
		if err != nil {
			return nil, err
		}
		mappings, err := mappingList(q, id)
		if err != nil {
			return nil, err
		}
		for _, m := range mappings {
			if !waitingReleaseStatus(m.Action.Status) || !m.Condition.matches(after) || prior != nil && prior.State == m.State {
				continue
			}
			if m.Action.NextActor != "" {
				if err = validateNextActor(q, owner, after, m.Action.NextActor); waitingScopeDenied(err) {
					continue
				} else if err != nil {
					return nil, err
				}
			}
			// Navigate to the target card's existing resource detail rather than
			// inventing a card ID for an external resource.
			out = append(out, queueBlocker{ID: id, Title: resource.Provider + " " + resource.Repository + " " + resource.Kind + " " + resource.Identifier, Status: "awaiting " + m.State, Resource: true})
			break
		}
	}
	return out, nil
}
