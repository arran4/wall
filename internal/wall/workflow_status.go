package wall

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/arran4/wall/internal/db/sqlc"
	"slices"
	"strings"
)

var ErrWorkflowTransition = errors.New("workflow transition denied")

var workflowStatuses = []string{"inbox", "blocked", "scheduled", "hold", "planned", "backlog", "done", "abandoned", "failed", "skipped"}

func canonicalStatus(v string) string {
	if v == "closed" {
		return "done"
	}
	if v == "deferred" {
		return "hold"
	}
	return v
}
func displayCardStatus(v string) string {
	if canonicalStatus(v) == "done" {
		return "Closed"
	}
	return v
}
func statusValid(v string) bool         { return slices.Contains(workflowStatuses, canonicalStatus(v)) }
func terminalStatus(v string) bool      { return v == "done" || ownerTerminalStatus(v) }
func ownerTerminalStatus(v string) bool { return v == "abandoned" || v == "failed" || v == "skipped" }
func ownerStatus(v string) bool         { return ownerTerminalStatus(v) || canonicalStatus(v) == "hold" }

type workflowStatusAuthority struct {
	Actor           Principal
	Source          string
	OwnerAuthorized bool
	ExplicitReopen  bool
	TimerEditorID   string
	ManagedGroupID  string
	WaitingKind     *string
	Restrictions    []Principal // creators earlier in an automatic rule cascade
}

// State transitions are checked with the initiating actor and the configured
// owner authority. A rule cannot turn an agent report into an owner decision
// unless the owner explicitly authored that rule.
func validateWorkflowStatus(before, after, reason string, auth workflowStatusAuthority) error {
	before, after = canonicalStatus(before), canonicalStatus(after)
	if !statusValid(after) || len(reason) > 2000 {
		return ErrInvalid
	}
	if before == after {
		return nil
	}
	if ownerStatus(after) && !auth.OwnerAuthorized {
		return fmt.Errorf("%w: %w", ErrWorkflowTransition, ErrScope)
	}
	if ownerTerminalStatus(after) && strings.TrimSpace(reason) == "" {
		return fmt.Errorf("%w: %w: a reason is required to abandon, fail or skip a card", ErrWorkflowTransition, ErrInvalid)
	}
	if before == "hold" && (!auth.ExplicitReopen || !auth.Actor.Owner) {
		return fmt.Errorf("%w: %w: on-hold work requires explicit owner resumption", ErrWorkflowTransition, ErrConflict)
	}
	if ownerTerminalStatus(before) && (!auth.ExplicitReopen || !auth.Actor.Owner) {
		return fmt.Errorf("%w: %w: abandoned, failed or skipped work requires explicit owner reopening", ErrWorkflowTransition, ErrConflict)
	}
	if before == "skipped" && after == "done" {
		return fmt.Errorf("%w: %w: reopen skipped work before recording successful completion", ErrWorkflowTransition, ErrConflict)
	}
	if before == "done" && !auth.ExplicitReopen && !(auth.Source == "comment" && after == "inbox") {
		return fmt.Errorf("%w: %w: a completed card requires explicit reopening or a new actionable comment", ErrWorkflowTransition, ErrConflict)
	}
	return nil
}

func recordStatusTransition(tx *sql.Tx, before, after Card, reason string, auth workflowStatusAuthority, stamp int64) error {
	if !auth.Actor.Owner && auth.Source == "manual" && terminalStatus(after.Status) {
		if _, pending, err := getClaimOffer(tx, after.ID); err != nil {
			return err
		} else if pending {
			return fmt.Errorf("%w: claim the offered work before closing it", ErrConflict)
		}
	}
	// A deliberate owner/rule handoff or terminal transition ends any offer.
	// Temporary blocked/scheduled work remains offered but not claimable.
	if after.NextActor != NextNone || terminalStatus(after.Status) {
		if e := clearClaimOffer(tx, after.ID); e != nil {
			return e
		}
	}
	if before.ID != "" && (before.Status != after.Status || before.NextActor != after.NextActor) {
		if e := sqlc.New(tx).OverrideManagedGroup(context.Background(), sqlc.OverrideManagedGroupParams{TargetID: after.ID, OverriddenRevision: sql.NullInt64{Int64: after.Revision, Valid: true}, ID: auth.ManagedGroupID}); e != nil {
			return e
		}
	}
	// A corrected blocker reason is an audited update, not a resolved
	// prerequisite. Other same-status mutations do not add status history.
	kind := effectiveWaitingKind(before, after.Status, auth.WaitingKind)
	blockerChanged := auth.Source == "manual" && (after.Status == "blocked" || after.Status == "hold") && strings.TrimSpace(reason) != "" && (strings.TrimSpace(reason) != before.StatusReason || auth.WaitingKind != nil && kind != before.WaitingKind)
	if before.Status == after.Status && !blockerChanged {
		return nil
	}
	if after.Status == "scheduled" {
		if e := requirePendingTimer(tx, after.ID); e != nil {
			return e
		}
	}
	if before.Status == "scheduled" {
		if e := cancelPendingTimer(tx, after.ID, "status changed", stamp); e != nil {
			return e
		}
	}
	_, e := tx.Exec("INSERT INTO card_status_history(card_id,from_status,to_status,revision,actor,source,reason,created,waiting_kind) VALUES(?,?,?,?,?,?,?,?,NULLIF(?,''))", after.ID, before.Status, after.Status, after.Revision, auth.Actor.ID, auth.Source, strings.TrimSpace(reason), stamp, storedWaitingKind(kind))
	return e
}

type StatusTransition struct {
	From        string `json:"from"`
	To          string `json:"to"`
	Revision    int64  `json:"revision"`
	Actor       string `json:"actor"`
	Source      string `json:"source"`
	Reason      string `json:"reason,omitempty"`
	WaitingKind string `json:"waiting_kind,omitempty"`
	Created     int64  `json:"created_ms"`
}

func (s *Store) StatusHistory(p Principal, id string, limit int) ([]StatusTransition, error) {
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e := relationCard(s.db, p, id); e != nil {
		return nil, e
	}
	rows, e := s.db.Query("SELECT from_status,to_status,revision,actor,source,reason,created,COALESCE(waiting_kind,'') FROM card_status_history WHERE card_id=? ORDER BY revision DESC LIMIT ?", id, limit)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []StatusTransition{}
	for rows.Next() {
		var v StatusTransition
		if e = rows.Scan(&v.From, &v.To, &v.Revision, &v.Actor, &v.Source, &v.Reason, &v.Created, &v.WaitingKind); e != nil {
			return nil, e
		}
		if !p.Owner && v.Actor != p.ID && v.Actor != owner.ID {
			v.Actor = "agent"
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
