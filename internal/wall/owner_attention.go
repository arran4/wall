package wall

import "database/sql"

// Notice eligibility is owner-relative, not a new workflow state or a shared
// read receipt. Agents can read explicit public notice metadata but never the
// owner's private per-notice acknowledgments.
func ownerAttentionPredicate(p Principal, value string) (string, []any, error) {
	if !p.Owner {
		return "", nil, ErrScope
	}
	if value != "owner" && value != "me" {
		return "", nil, ErrInvalid
	}
	return "(EXISTS(SELECT 1 FROM posts notice WHERE notice.card_id=c.id AND notice.owner_attention=1 AND notice.owner_attention_ack=0 AND notice.private=0 AND notice.actor!=?))", []any{p.ID}, nil
}

// Acknowledgment is an explicit owner disposition, exact and never a range.
// A retry is handled by the surrounding mutation receipt. An already
// acknowledged or non-visible target requires a fresh review.
func acknowledgeOwnerNotices(tx *sql.Tx, p Principal, id string, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	if !p.Owner {
		return ErrScope
	}
	if len(ids) > 200 {
		return ErrInvalid
	}
	for _, pid := range ids {
		if pid <= 0 {
			return ErrInvalid
		}
		r, e := tx.Exec("UPDATE posts SET owner_attention_ack=1 WHERE id=? AND card_id=? AND owner_attention=1 AND owner_attention_ack=0 AND private=0 AND actor!=?", pid, id, p.ID)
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
	}
	return nil
}
