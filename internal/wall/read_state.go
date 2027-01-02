package wall

// Store actual observations, never infer a timestamp for pre-v32 cursor rows.
// An old watermark cannot move the read cursor backwards or change its date.
const acknowledgeReadSQL = `INSERT INTO reads(card_id,actor,last_post,acknowledged_ms,first_opened_ms)
VALUES(?,?,?,?,?) ON CONFLICT(card_id,actor) DO UPDATE SET
acknowledged_ms=CASE WHEN excluded.last_post>reads.last_post OR reads.acknowledged_ms IS NULL THEN excluded.acknowledged_ms ELSE reads.acknowledged_ms END,
last_post=MAX(reads.last_post,excluded.last_post),
first_opened_ms=COALESCE(reads.first_opened_ms,excluded.first_opened_ms)`

func openedTimestamp(opened bool, stamp int64) *int64 {
	if opened {
		return &stamp
	}
	return nil
}

// The unread age must be the same instant exposed by read_state_since_ms:
// an explicit mark-unread (including unknown legacy dates), otherwise the
// earliest currently unread incoming post visible to this viewer. No read
// acknowledgement, own/private peer post or unrelated card update counts.
// The caller supplies the reads row r for the same viewer (possibly absent).
const unreadSinceSQL = `CASE WHEN r.last_post<0 THEN r.marked_unread_ms ELSE
 (SELECT MIN(x.created) FROM posts x WHERE x.card_id=c.id AND x.actor!=?
  AND (? OR x.private=0 OR x.actor=?) AND x.id>COALESCE(r.last_post,0)) END`

func unreadSinceArgs(p Principal) []any {
	return []any{p.ID, p.Owner, p.ID}
}

func cardUnreadSincePredicate(p Principal, op string, instant int64) (string, []any) {
	// The seed row preserves the same LEFT JOIN semantics as projection even
	// for a brand-new card with no read cursor. Treat unknown timestamps as
	// false, so NOT() remains a genuine complement rather than SQL UNKNOWN.
	expression := "(SELECT " + unreadSinceSQL + " FROM (SELECT 1) seed LEFT JOIN reads r ON r.card_id=c.id AND r.actor=?)"
	args := append(unreadSinceArgs(p), p.ID, instant)
	return "COALESCE(" + expression + op + "?,0)", args
}

func enrichReadState(q cardQueryer, p Principal, c *Card) error {
	unread, unreadArgs := cardUnreadPredicate(p)
	fresh, freshArgs := cardFreshPredicate(p)
	args := append(unreadArgs, freshArgs...)
	args = append(args, unreadSinceArgs(p)...)
	args = append(args, p.ID, c.ID)
	var unseen bool
	var last *int64
	var acknowledged, unreadSince *int64
	err := q.QueryRow("SELECT "+unread+","+fresh+",r.last_post,r.acknowledged_ms,r.first_opened_ms,"+unreadSinceSQL+" FROM cards c LEFT JOIN reads r ON r.card_id=c.id AND r.actor=? WHERE c.id=?", args...).Scan(&c.Unread, &unseen, &last, &acknowledged, &c.FirstRecordedOpen, &unreadSince)
	if err != nil {
		return err
	}
	c.ReadRecorded = last != nil
	c.ReadState = "read"
	c.ReadStateSince = acknowledged
	if c.Unread {
		c.ReadState = "unread"
		c.ReadStateSince = unreadSince
		if unseen {
			c.ReadState = "new"
		}
	}
	return nil
}
