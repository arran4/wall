package wall

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/arran4/wall/internal/db/sqlc"
)

// Only a sole current grant can be inferred. A preference doesn't authorize
// anything; the grant remains the authority and its deletion cascades.
func effectivePrimaryTag(preferred string, grants []string) string {
	if preferred != "" && contains(grants, preferred) {
		return preferred
	}
	if len(grants) == 1 {
		return grants[0]
	}
	return ""
}

func agentPrimaryTag(q cardQueryer, p Principal, grants []string) (string, error) {
	if p.Owner {
		return "", nil
	}
	preferred, e := sqlc.New(q).GetAgentPrimaryTag(context.Background(), p.ID)
	if errors.Is(e, sql.ErrNoRows) {
		e = nil
	}
	if e != nil {
		return "", e
	}
	return effectivePrimaryTag(preferred, grants), nil
}

// SetAgentPrimaryTag is an owner administration operation, independent of
// display name, access grants, assignment and OAuth authentication.
func (s *Store) SetAgentPrimaryTag(id, tag string, expected int64) error {
	if expected < 1 {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var revision int64
	var revoked bool
	e = tx.QueryRow("SELECT revision,revoked FROM agents WHERE id=?", id).Scan(&revision, &revoked)
	if errors.Is(e, sql.ErrNoRows) {
		return ErrNotFound
	}
	if e != nil {
		return e
	}
	if revoked || revision != expected {
		return ErrConflict
	}
	q := sqlc.New(tx)
	if tag == "" {
		e = q.DeleteAgentPrimaryTag(context.Background(), id)
	} else {
		allowed, e := grants(tx, Principal{ID: id})
		if e != nil {
			return e
		}
		if !contains(allowed, tag) {
			return fmt.Errorf("%w: primary tag must be a current exact grant", ErrInvalid)
		}
		if e = q.UpsertAgentPrimaryTag(context.Background(), sqlc.UpsertAgentPrimaryTagParams{AgentID: id, Tag: tag}); e != nil {
			return e
		}
	}
	if e != nil {
		return e
	}
	if _, e = tx.Exec("UPDATE agents SET revision=revision+1 WHERE id=?", id); e != nil {
		return e
	}
	return tx.Commit()
}
