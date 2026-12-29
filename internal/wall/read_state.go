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

func enrichReadState(q cardQueryer, p Principal, c *Card) error {
	unread, unreadArgs := cardUnreadPredicate(p)
	fresh, freshArgs := cardFreshPredicate(p)
	args := append(unreadArgs, freshArgs...)
	args = append(args, p.ID, p.Owner, p.ID, p.ID, c.ID)
	var unseen bool
	var last *int64
	var acknowledged, manual, firstUnread *int64
	err := q.QueryRow("SELECT "+unread+","+fresh+",r.last_post,r.acknowledged_ms,r.marked_unread_ms,r.first_opened_ms,(SELECT MIN(x.created) FROM posts x WHERE x.card_id=c.id AND x.actor!=? AND (? OR x.private=0 OR x.actor=?) AND x.id>COALESCE(r.last_post,0)) FROM cards c LEFT JOIN reads r ON r.card_id=c.id AND r.actor=? WHERE c.id=?", args...).Scan(&c.Unread, &unseen, &last, &acknowledged, &manual, &c.FirstRecordedOpen, &firstUnread)
	if err != nil {
		return err
	}
	c.ReadRecorded = last != nil
	c.ReadState = "read"
	c.ReadStateSince = acknowledged
	if c.Unread {
		c.ReadState = "unread"
		c.ReadStateSince = firstUnread
		if unseen {
			c.ReadState = "new"
		}
		if last != nil && *last < 0 {
			c.ReadStateSince = manual
		}
	}
	return nil
}
