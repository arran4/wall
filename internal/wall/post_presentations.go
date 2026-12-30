package wall

import (
	"context"
	"database/sql"
	"errors"

	"github.com/arran4/wall/internal/db/sqlc"
)

// MarkPresented is independent of read cursors, resolution and routing. It is
// called for explicit, visible browser presentations, never for fetching a card,
// acknowledging notifications, creating a comment or marking it done.
func (s *Store) MarkPresented(p Principal, cardID string, ids []int64) error {
	if len(ids) == 0 || len(ids) > 200 {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = getCard(tx, p, cardID); e != nil {
		return e
	}
	q := sqlc.New(tx)
	for _, id := range ids {
		if id < 1 {
			return ErrInvalid
		}
		var actual int64
		e = tx.QueryRow("SELECT id FROM posts WHERE id=? AND card_id=? AND (? OR private=0 OR actor=?)", id, cardID, p.Owner, p.ID).Scan(&actual)
		if errors.Is(e, sql.ErrNoRows) {
			return ErrNotFound
		}
		if e != nil {
			return e
		}
		if e = q.RecordPostPresentation(context.Background(), sqlc.RecordPostPresentationParams{PostID: id, Actor: p.ID, PresentedMs: s.stamp()}); e != nil {
			return e
		}
	}
	return tx.Commit()
}
