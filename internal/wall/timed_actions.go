package wall

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

const timedDueColumn = "COALESCE((SELECT ta.due_ms FROM timed_actions ta WHERE ta.card_id=c.id AND ta.state IN ('pending','needs_review') ORDER BY ta.created DESC,ta.id DESC LIMIT 1),0)"

type TimedAction struct {
	ID        string         `json:"id"`
	CardID    string         `json:"card_id"`
	Actor     string         `json:"actor"`
	DueMS     int64          `json:"due_ms"`
	Condition Condition      `json:"condition"`
	Action    RelationAction `json:"action"`
	State     string         `json:"state"`
	Outcome   string         `json:"outcome,omitempty"`
	Created   int64          `json:"created_ms"`
	Finished  int64          `json:"finished_ms,omitempty"`
}

// ScheduledCard is the scoped projection of the current timer, not another
// stored copy of card state.
type ScheduledCard struct {
	DueMS        int64  `json:"due_ms"`
	ReturnStatus string `json:"return_status,omitempty"`
	ReturnActor  string `json:"return_actor,omitempty"`
	State        string `json:"state"`
	Issue        string `json:"issue,omitempty"`
}

func currentSchedule(q cardQueryer, cardID string) (*ScheduledCard, error) {
	v, e := scanTimedAction(q.QueryRow("SELECT "+timedCols+" FROM timed_actions WHERE card_id=? AND state IN ('pending','needs_review') ORDER BY created DESC,id DESC LIMIT 1", cardID))
	if errors.Is(e, sql.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	return scheduleProjection(v), nil
}
func scheduleProjection(v TimedAction) *ScheduledCard {
	return &ScheduledCard{DueMS: v.DueMS, ReturnStatus: v.Action.Status, ReturnActor: v.Action.NextActor, State: v.State, Issue: v.Outcome}
}

type ScheduleInput struct {
	CardID           string         `json:"card_id"`
	ExpectedRevision int64          `json:"expected_revision"`
	EventID          string         `json:"event_id"`
	DueMS            int64          `json:"due_ms"`
	Condition        Condition      `json:"condition,omitempty"`
	Action           RelationAction `json:"action"`
}
type ScheduleReceipt struct {
	TimerID string `json:"timer_id"`
	Card    Card   `json:"card"`
}
type TimerAudit struct {
	CardID       string `json:"card_id"`
	CardTitle    string `json:"card_title,omitempty"`
	CardStatus   string `json:"card_status,omitempty"`
	CardExists   bool   `json:"-"`
	TimerID      string `json:"timer_id,omitempty"`
	DueMS        int64  `json:"due_ms,omitempty"`
	State        string `json:"state"`
	Outcome      string `json:"outcome,omitempty"`
	ReturnStatus string `json:"return_status,omitempty"`
	ReturnActor  string `json:"return_actor,omitempty"`
	Issue        string `json:"issue"`
}

const timedCols = "id,card_id,actor,due_ms,condition_json,action_json,state,outcome,created,finished"

func scanTimedAction(row scanner) (TimedAction, error) {
	var v TimedAction
	var c, a string
	e := row.Scan(&v.ID, &v.CardID, &v.Actor, &v.DueMS, &c, &a, &v.State, &v.Outcome, &v.Created, &v.Finished)
	if e != nil {
		return v, e
	}
	if e = json.Unmarshal([]byte(c), &v.Condition); e != nil {
		return v, e
	}
	e = json.Unmarshal([]byte(a), &v.Action)
	return v, e
}
func appendTimer(tx *sql.Tx, p Principal, cardID string, due, now int64, c Condition, a RelationAction) (string, error) {
	id, e := randomID(16)
	if e != nil {
		return "", e
	}
	cj, _ := json.Marshal(c)
	aj, _ := json.Marshal(a)
	_, e = tx.Exec("INSERT INTO timed_actions(id,card_id,actor,due_ms,condition_json,action_json,state,created) VALUES(?,?,?,?,?,?,'pending',?)", id, cardID, p.ID, due, string(cj), string(aj), now)
	return id, e
}
func cancelPendingTimer(tx *sql.Tx, cardID, outcome string, now int64) error {
	_, e := tx.Exec("UPDATE timed_actions SET state='cancelled',outcome=?,finished=? WHERE card_id=? AND state IN ('pending','needs_review')", outcome, now, cardID)
	return e
}
func pendingTimer(tx *sql.Tx, cardID string) (TimedAction, error) {
	v, e := scanTimedAction(tx.QueryRow("SELECT "+timedCols+" FROM timed_actions WHERE card_id=? AND state='pending'", cardID))
	return v, e
}
func checkScheduleAuthority(p Principal, a RelationAction) error {
	if a.Status == "" || a.Status == "scheduled" || terminalStatus(a.Status) {
		return ErrInvalid
	}
	if !p.Owner && ownerStatus(a.Status) {
		return ErrScope
	}
	return a.validate()
}
func (s *Store) ScheduleCard(p Principal, in ScheduleInput) (ScheduleReceipt, error) {
	return s.scheduleCard(p, in, nil)
}

func (s *Store) scheduleCard(p Principal, in ScheduleInput, guard func(*sql.Tx) error) (ScheduleReceipt, error) {
	var out ScheduleReceipt
	if in.ExpectedRevision < 1 || in.EventID == "" {
		return out, ErrInvalid
	}
	if e := in.Condition.validate(); e != nil {
		return out, e
	}
	if e := checkScheduleAuthority(p, in.Action); e != nil {
		return out, e
	}
	digest, e := mutationDigest(in.EventID, in)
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
	if e = requireWrite(tx, p); e != nil {
		return out, e
	}
	before, e := relationCard(tx, p, in.CardID)
	if e != nil {
		return out, e
	}
	if found, e := lookupMutation(tx, p, in.CardID, "schedule", in.EventID, digest, &out); found || e != nil {
		return out, e
	}
	if guard != nil {
		if e = guard(tx); e != nil {
			return out, e
		}
	}
	out, e = s.scheduleCardTx(tx, p, before, in)
	if e != nil {
		return out, e
	}
	if e = recordMutation(tx, p, before.ID, "schedule", in.EventID, digest, out); e != nil {
		return out, e
	}
	return out, tx.Commit()
}

// The append and standalone schedule paths share the same transition.
func (s *Store) scheduleCardTx(tx *sql.Tx, p Principal, before Card, in ScheduleInput) (out ScheduleReceipt, e error) {
	if e = in.Condition.validate(); e != nil {
		return out, e
	}
	if e = checkScheduleAuthority(p, in.Action); e != nil {
		return out, e
	}
	if in.DueMS <= s.stamp() {
		return out, ErrInvalid
	}
	if before.Revision != in.ExpectedRevision {
		return out, ErrConflict
	}
	if terminalStatus(before.Status) || before.Status == "hold" && !p.Owner || before.Status == "blocked" && in.Action.Status != "blocked" {
		return out, ErrConflict
	}
	// Rescheduling does not erase a blocked prerequisite just because the
	// visible state is currently scheduled rather than blocked.
	if before.Status == "scheduled" && before.Schedule != nil && before.Schedule.ReturnStatus == "blocked" && in.Action.Status != "blocked" {
		return out, ErrConflict
	}
	if in.Action.NextActor == "" {
		in.Action.NextActor = before.NextActor
	}
	if in.Action.Status == "blocked" && before.Status == "blocked" {
		// A timer does not assert that an independent prerequisite succeeded.
		in.Action.NextActor = before.NextActor
	}
	if in.Action.Status == "blocked" && in.Action.StatusReason == "" {
		if before.Status == "blocked" {
			in.Action.StatusReason = before.StatusReason
		} else if before.Status == "scheduled" && before.Schedule != nil && before.Schedule.ReturnStatus == "blocked" {
			prior, err := scanTimedAction(tx.QueryRow("SELECT "+timedCols+" FROM timed_actions WHERE card_id=? AND state IN ('pending','needs_review') ORDER BY created DESC,id DESC LIMIT 1", before.ID))
			if err != nil {
				return out, err
			}
			in.Action.StatusReason = prior.Action.StatusReason
		}
	}
	if e = validateTimerReturnActor(tx, p, before, in.Action.NextActor); e != nil {
		return out, e
	}
	if e = cancelPendingTimer(tx, before.ID, "rescheduled", s.stamp()); e != nil {
		return out, e
	}
	id, e := appendTimer(tx, p, before.ID, in.DueMS, s.stamp(), in.Condition, in.Action)
	if e != nil {
		return out, e
	}
	next, changed, e := s.applyWorkflowAction(tx, before, RelationAction{Status: "scheduled"}, workflowStatusAuthority{Actor: p, Source: "schedule", OwnerAuthorized: p.Owner, ExplicitReopen: p.Owner && before.Status == "hold"})
	if e != nil {
		return out, e
	}
	if !changed {
		next, e = s.touchTimedCard(tx, before)
		if e != nil {
			return out, e
		}
	}
	next.DeferUntil = in.DueMS
	next.Schedule = &ScheduledCard{DueMS: in.DueMS, ReturnStatus: in.Action.Status, ReturnActor: in.Action.NextActor, State: "pending"}
	if changed {
		if e = s.applyRelations(tx, p, before, next); e != nil {
			return out, e
		}
	}
	// Workflow relations use an owner projection internally. Never return or
	// persist that projection in a scoped mutation receipt.
	next, e = relationCard(tx, p, before.ID)
	if e != nil {
		return out, e
	}
	out = ScheduleReceipt{TimerID: id, Card: next}
	return out, nil
}

// A timer is a scoped write, not an assignment. Preserving its current route
// needs no assignment authority; a changed destination remains subject to the
// ordinary routing rules. A genuinely unassigned legacy card may return to
// the owner rather than acquire an implicit assignee.
func validateTimerReturnActor(q cardQueryer, p Principal, card Card, desired string) error {
	if !nextActorValid(desired) {
		return ErrInvalid
	}
	assigned, eligible, e := actionAssignee(q, card.ID)
	if e != nil {
		return e
	}
	if desired == NextAssignedAgent && !eligible {
		return fmt.Errorf("%w: no eligible assigned writer", ErrConflict)
	}
	if desired == card.NextActor || desired == NextOwner && assigned == "" {
		return nil
	}
	return validateNextActor(q, p, card, desired)
}

func (s *Store) touchTimedCard(tx *sql.Tx, before Card) (Card, error) {
	res, e := tx.Exec("UPDATE cards SET updated=?,revision=revision+1 WHERE id=? AND revision=?", s.stamp(), before.ID, before.Revision)
	if e != nil {
		return before, e
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		if e != nil {
			return before, e
		}
		return before, ErrConflict
	}
	before.Revision++
	before.Updated = s.stamp()
	if e = recordChange(tx, before.ID, "card_updated", 0, "", ""); e != nil {
		return before, e
	}
	return before, nil
}

type CancelScheduleInput struct {
	CardID           string         `json:"card_id"`
	ExpectedRevision int64          `json:"expected_revision"`
	EventID          string         `json:"event_id"`
	Action           RelationAction `json:"action"`
	ReturnNow        bool           `json:"return_now,omitempty"`
}

func (s *Store) CancelSchedule(p Principal, in CancelScheduleInput) (Card, error) {
	var out Card
	if in.ExpectedRevision < 1 || in.EventID == "" {
		return out, ErrInvalid
	}
	if in.Action.Status != "" {
		if e := checkScheduleAuthority(p, in.Action); e != nil {
			return out, e
		}
	}
	digest, e := mutationDigest(in.EventID, in)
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
	if e = requireWrite(tx, p); e != nil {
		return out, e
	}
	before, e := relationCard(tx, p, in.CardID)
	if e != nil {
		return out, e
	}
	if found, e := lookupMutation(tx, p, in.CardID, "cancel_schedule", in.EventID, digest, &out); found || e != nil {
		return out, e
	}
	if before.Status != "scheduled" || before.Revision != in.ExpectedRevision {
		return out, ErrConflict
	}
	timer, timerErr := scanTimedAction(tx.QueryRow("SELECT "+timedCols+" FROM timed_actions WHERE card_id=? AND state IN ('pending','needs_review') ORDER BY created DESC,id DESC LIMIT 1", before.ID))
	if timerErr != nil {
		return out, timerErr
	}
	if timer.State == "needs_review" && in.Action.Status == "" {
		return out, ErrConflict
	}
	if in.Action.Status == "" {
		if timer.Action.Status == "" || !timer.Condition.matches(before) {
			return out, ErrConflict
		}
		in.Action = timer.Action
	} else if timer.State == "pending" && timer.Action.Status != "" {
		if in.Action.NextActor == "" {
			in.Action.NextActor = timer.Action.NextActor
		}
		// Cancelling a valid timer cannot quietly change its intended action.
		got, _ := json.Marshal(in.Action)
		want, _ := json.Marshal(timer.Action)
		if string(got) != string(want) || !timer.Condition.matches(before) {
			return out, ErrConflict
		}
	}
	if !p.Owner && timer.Action.Status == "blocked" && in.Action.Status != "blocked" {
		return out, ErrConflict
	}
	if in.Action.NextActor == "" {
		in.Action.NextActor = before.NextActor
	}
	if e = validateTimerReturnActor(tx, p, before, in.Action.NextActor); e != nil {
		return out, e
	}
	if e = checkScheduleAuthority(p, in.Action); e != nil {
		return out, e
	}
	outcome := "cancelled by actor"
	if in.ReturnNow {
		outcome = "returned now by actor"
	} else {
		// Cancelling the timer restores its guarded return destination but
		// must not perform the scheduled additions/removals.
		in.Action.Add = nil
		in.Action.Remove = nil
	}
	if e = cancelPendingTimer(tx, before.ID, outcome, s.stamp()); e != nil {
		return out, e
	}
	next, changed, e := s.applyWorkflowAction(tx, before, in.Action, workflowStatusAuthority{Actor: p, Source: "schedule", OwnerAuthorized: p.Owner, ExplicitReopen: true})
	if e != nil {
		return out, e
	}
	if !changed {
		return out, ErrConflict
	}
	next.DeferUntil = 0
	next.Schedule = nil
	if e = s.applyRelations(tx, p, before, next); e != nil {
		return out, e
	}
	next, e = relationCard(tx, p, before.ID)
	if e != nil {
		return out, e
	}
	if e = recordMutation(tx, p, before.ID, "cancel_schedule", in.EventID, digest, next); e != nil {
		return out, e
	}
	return next, tx.Commit()
}

// Due processing is bounded and resumes after a restart. A timer never
// becomes authority by itself: use the creator's current scoped grant. The
// outcome and card state commit in the same transaction.
func (s *Store) ProcessDueTimers(limit int) ([]string, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, e := s.db.Query("SELECT id FROM timed_actions WHERE state='pending' AND due_ms<=? ORDER BY due_ms,id LIMIT ?", s.stamp(), limit)
	if e != nil {
		return nil, e
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return nil, e
		}
		ids = append(ids, id)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	changed := []string{}
	for _, id := range ids {
		card, e := s.processDueTimer(id)
		if e != nil {
			return changed, e
		}
		if card != "" {
			changed = append(changed, card)
		}
	}
	return changed, nil
}
func (s *Store) processDueTimer(id string) (string, error) {
	tx, e := s.db.Begin()
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	timer, e := scanTimedAction(tx.QueryRow("SELECT "+timedCols+" FROM timed_actions WHERE id=? AND state='pending' AND due_ms<=?", id, s.stamp()))
	if errors.Is(e, sql.ErrNoRows) {
		return "", nil
	}
	if e != nil {
		return "", e
	}
	before, e := relationCard(tx, owner, timer.CardID)
	if e != nil {
		return "", e
	}
	actor := Principal{ID: timer.Actor}
	if timer.Actor == owner.ID {
		actor = owner
	}
	outcome := ""
	if before.Status != "scheduled" {
		outcome = "card no longer scheduled"
	}
	if outcome == "" {
		if e = requireWrite(tx, actor); e != nil {
			if errors.Is(e, ErrScope) {
				outcome = "creator write grant unavailable"
			} else {
				return "", e
			}
		}
		if outcome == "" {
			if _, e = relationCard(tx, actor, before.ID); e != nil {
				if errors.Is(e, ErrNotFound) || errors.Is(e, ErrScope) {
					outcome = "creator scope unavailable"
				} else {
					return "", e
				}
			}
		}
	}
	if outcome == "" && !timer.Condition.matches(before) {
		outcome = "target condition not met"
	}
	if outcome == "" {
		if e = checkScheduleAuthority(actor, timer.Action); e != nil {
			outcome = "invalid or unauthorized target action"
		}
	}
	if outcome == "" {
		// Consume first in the same transaction; return/rollback on any
		// unexpected error, and no cancellation path can consume it twice.
		if _, e = tx.Exec("UPDATE timed_actions SET state='applied',outcome='applied',finished=? WHERE id=? AND state='pending'", s.stamp(), id); e != nil {
			return "", e
		}
		next, ok, e := s.applyWorkflowAction(tx, before, timer.Action, workflowStatusAuthority{Actor: actor, Source: "schedule", OwnerAuthorized: actor.Owner})
		if e == nil && ok {
			if e = s.applyRelations(tx, actor, before, next); e != nil {
				return "", e
			}
			return before.ID, tx.Commit()
		}
		if e != nil && !errors.Is(e, ErrWorkflowTransition) && !errors.Is(e, ErrOpenActions) && !errors.Is(e, ErrInvalid) && !errors.Is(e, ErrConflict) && !errors.Is(e, ErrScope) {
			return "", e
		}
		outcome = "target action blocked"
	}
	if _, e = tx.Exec("UPDATE timed_actions SET state='needs_review',outcome=?,finished=? WHERE id=?", outcome, s.stamp(), id); e != nil {
		return "", e
	}
	if _, e = s.touchTimedCard(tx, before); e != nil {
		return "", e
	}
	return before.ID, tx.Commit()
}
func (s *Store) TimerAudit(p Principal, limit int) ([]TimerAudit, error) {
	if !p.Owner {
		return nil, ErrScope
	}
	if limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, e := s.db.Query(`SELECT c.id,c.title,c.status,1,'',0,'missing_timer','','','scheduled without pending timer' FROM cards c WHERE c.status='scheduled' AND NOT EXISTS(SELECT 1 FROM timed_actions t WHERE t.card_id=c.id AND t.state IN ('pending','needs_review'))
 UNION ALL SELECT t.card_id,COALESCE(c.title,''),COALESCE(c.status,''),c.id IS NOT NULL,t.id,t.due_ms,t.state,t.outcome,t.action_json,CASE WHEN t.state='needs_review' THEN t.outcome WHEN c.id IS NULL THEN 'pending timer without card' ELSE 'pending timer on non-scheduled card' END FROM timed_actions t LEFT JOIN cards c ON c.id=t.card_id WHERE t.state='needs_review' OR (t.state='pending' AND (c.id IS NULL OR c.status!='scheduled')) ORDER BY 1,5 LIMIT ?`, limit)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []TimerAudit{}
	for rows.Next() {
		var a TimerAudit
		var actionJSON string
		if e = rows.Scan(&a.CardID, &a.CardTitle, &a.CardStatus, &a.CardExists, &a.TimerID, &a.DueMS, &a.State, &a.Outcome, &actionJSON, &a.Issue); e != nil {
			return nil, e
		}
		if a.TimerID != "" {
			var action RelationAction
			if e = json.Unmarshal([]byte(actionJSON), &action); e != nil {
				a.Issue += "; stored return action is invalid"
			} else {
				a.ReturnStatus, a.ReturnActor = action.Status, action.NextActor
				if a.Outcome == "legacy destination unknown" {
					a.Issue = "Legacy scheduled timestamp preserved; return status and next actor were not recorded"
				} else if a.ReturnStatus == "" || a.ReturnActor == "" {
					a.Issue += "; return " + a.missingDestination() + " not recorded"
				}
			}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func requirePendingTimer(tx *sql.Tx, id string) error {
	_, e := pendingTimer(tx, id)
	if errors.Is(e, sql.ErrNoRows) {
		return fmt.Errorf("%w: scheduled requires a timed action", ErrInvalid)
	}
	return e
}

func (s *Store) ListTimedActions(p Principal, id string, limit int) ([]TimedAction, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e := relationCard(s.db, p, id); e != nil {
		return nil, e
	}
	rows, e := s.db.Query("SELECT "+timedCols+" FROM timed_actions WHERE card_id=? ORDER BY created DESC,id DESC LIMIT ?", id, limit)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []TimedAction{}
	for rows.Next() {
		a, e := scanTimedAction(rows)
		if e != nil {
			return nil, e
		}
		if !p.Owner && a.Actor != p.ID && a.Actor != owner.ID {
			a.Actor = "agent"
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// RunTimedActions catches up on startup and periodically refreshes the same
// durable due index. No external wake callback is required or attempted.
func (i *Installation) RunTimedActions(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	audit := time.NewTicker(time.Hour)
	defer audit.Stop()
	process := func() {
		i.mu.Lock()
		boundary := i.boundary
		i.mu.Unlock()
		for a := range boundary.handlers {
			ids, e := a.store.ProcessDueTimers(100)
			for _, id := range ids {
				a.changed(id)
			}
			if e != nil {
				slog.Error("Timed action processing failed")
			}
		}
	}
	check := func() {
		i.mu.Lock()
		boundary := i.boundary
		i.mu.Unlock()
		for a := range boundary.handlers {
			issues, e := a.store.TimerAudit(owner, 100)
			if e != nil {
				slog.Error("Timed action integrity check failed")
				continue
			}
			if len(issues) > 0 {
				slog.Warn("Timed action integrity review needed", "count_at_least", len(issues))
			}
		}
	}
	process()
	check()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			process()
		case <-audit.C:
			check()
		}
	}
}
