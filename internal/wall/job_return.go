package wall

import (
	"database/sql"
	"errors"
)

// Only the pre-bound eligible issuing agent can receive the card. Run after
// append within the same transaction; on routing conflict preserve evidence.
func (s *Store) applyJobReturn(tx *sql.Tx, p Principal, v JobUploadGrant) (string, error) {
	c, err := getCard(tx, p, v.CardID)
	if err != nil {
		return "", err
	}
	if c.Revision != v.ReturnRevision || c.Status != "inbox" || c.NextActor != NextOwner {
		return "guard_rejected", nil
	}
	if err = validateNextActor(tx, p, c, NextAssignedAgent); err != nil {
		if errors.Is(err, ErrScope) || errors.Is(err, ErrConflict) || errors.Is(err, ErrInvalid) {
			return "guard_rejected", nil
		}
		return "", err
	}
	if err = enrichCard(tx, p, &c); err != nil {
		return "", err
	}
	if _, err = tx.Exec("SAVEPOINT job_return"); err != nil {
		return "", err
	}
	after, changed, err := s.applyWorkflowAction(tx, c, RelationAction{NextActor: NextAssignedAgent}, workflowStatusAuthority{Actor: p, Source: "job-result"})
	if err == nil && changed {
		err = s.applyRelations(tx, p, c, after)
	}
	if err != nil {
		if _, rollback := tx.Exec("ROLLBACK TO job_return"); rollback != nil {
			return "", rollback
		}
		if _, release := tx.Exec("RELEASE job_return"); release != nil {
			return "", release
		}
		if errors.Is(err, ErrScope) || errors.Is(err, ErrConflict) || errors.Is(err, ErrInvalid) {
			return "guard_rejected", nil
		}
		return "", err
	}
	if _, err = tx.Exec("RELEASE job_return"); err != nil {
		return "", err
	}
	return "returned", nil
}
