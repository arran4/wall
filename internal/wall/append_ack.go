package wall

import "database/sql"

// AppendAcknowledgement applies only to the posting agent's own read cursor.
// Nil AcknowledgePriorPosts is true for agents; a nil waterline uses the
// visible prior-post boundary of the locked append transaction.
type AppendAcknowledgement struct {
	AcknowledgePriorPosts *bool
	ReadThroughPost       *int64
}

func (v AppendAcknowledgement) enabled(p Principal) bool {
	return !p.Owner && (v.AcknowledgePriorPosts == nil || *v.AcknowledgePriorPosts)
}
func (v AppendAcknowledgement) validate(p Principal) error {
	if v.ReadThroughPost != nil && (!v.enabled(p) || *v.ReadThroughPost < 0) {
		return ErrInvalid
	}
	return nil
}

// An explicit watermark must identify a prior post visible to this agent on
// this exact card. A zero watermark intentionally acknowledges nothing.
func (s *Store) checkAcknowledgement(p Principal, cardID string, v AppendAcknowledgement) error {
	return checkAcknowledgement(s.db, p, cardID, v)
}
func checkAcknowledgement(q cardQueryer, p Principal, cardID string, v AppendAcknowledgement) error {
	if e := v.validate(p); e != nil {
		return e
	}
	if v.enabled(p) && v.ReadThroughPost != nil && *v.ReadThroughPost != 0 {
		_, e := visiblePost(q, p, cardID, *v.ReadThroughPost)
		return e
	}
	return nil
}

// Call only in the new post transaction, after the post ID exists. Receipt
// replay returns before this function and therefore cannot acknowledge
// intervening posts. No owner cursor or other agent's cursor is mutated.
func acknowledgePriorPosts(tx *sql.Tx, p Principal, cardID string, postID int64, v AppendAcknowledgement) (*int64, error) {
	if !v.enabled(p) {
		return nil, nil
	}
	var through int64
	if v.ReadThroughPost != nil {
		through = *v.ReadThroughPost
		if through >= postID {
			return nil, ErrInvalid
		}
	} else if e := tx.QueryRow("SELECT COALESCE(MAX(id),0) FROM posts WHERE card_id=? AND id<? AND (private=0 OR actor=?)", cardID, postID, p.ID).Scan(&through); e != nil {
		return nil, e
	}
	if through > 0 {
		if _, e := tx.Exec("INSERT INTO reads(card_id,actor,last_post) VALUES(?,?,?) ON CONFLICT(card_id,actor) DO UPDATE SET last_post=MAX(last_post,excluded.last_post)", cardID, p.ID, through); e != nil {
			return nil, e
		}
	}
	return &through, nil
}
