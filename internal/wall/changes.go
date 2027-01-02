package wall

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"errors"
)

// Change identifies durable activity without exposing global database sequence
// numbers, other principals' events, or old private/out-of-scope payloads.
// Read current authorized state using wall_get_card.
type Change struct {
	CardURL string `json:"card_url,omitempty"`
	PostURL string `json:"post_url,omitempty"`
	ID      string `json:"id"`
	CardID  string `json:"card_id"`
	Kind    string `json:"kind"`
	PostID  int64  `json:"post_id,omitempty"`
}
type ChangeFilter struct {
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}
type ChangePage struct {
	Changes        []Change `json:"changes"`
	NextCursor     string   `json:"next_cursor,omitempty"`
	HasMore        bool     `json:"has_more"`
	ResyncRequired bool     `json:"resync_required"`
}
type changeCursor struct {
	after, through, epoch int64
}

func changeAEAD(secret []byte) (cipher.AEAD, error) {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("wall-cursor-key-v1"))
	b, e := aes.NewCipher(mac.Sum(nil))
	if e != nil {
		return nil, e
	}
	return cipher.NewGCM(b)
}
func cursorAAD(p Principal) []byte { return []byte("wall-cursor-v1:" + p.ID) }

func encodeChangeCursor(secret []byte, p Principal, c changeCursor) (string, error) {
	a, e := changeAEAD(secret)
	if e != nil {
		return "", e
	}
	// Fixed length plaintext prevents token length from leaking the number
	// of invisible events or scope transitions.
	b := make([]byte, 24)
	binary.BigEndian.PutUint64(b[0:8], uint64(c.after))
	binary.BigEndian.PutUint64(b[8:16], uint64(c.through))
	binary.BigEndian.PutUint64(b[16:24], uint64(c.epoch))
	nonce := make([]byte, a.NonceSize())
	if _, e = rand.Read(nonce); e != nil {
		return "", e
	}
	return base64.RawURLEncoding.EncodeToString(a.Seal(nonce, nonce, b, cursorAAD(p))), nil
}
func decodeChangeCursor(secret []byte, p Principal, token string) (changeCursor, error) {
	var c changeCursor
	a, e := changeAEAD(secret)
	if e != nil {
		return c, e
	}
	if len(token) > 128 {
		return c, ErrInvalid
	}
	b, e := base64.RawURLEncoding.Strict().DecodeString(token)
	if e != nil || len(b) != a.NonceSize()+24+a.Overhead() {
		return c, ErrInvalid
	}
	v, e := a.Open(nil, b[:a.NonceSize()], b[a.NonceSize():], cursorAAD(p))
	if e != nil {
		return c, ErrInvalid
	}
	c.after = int64(binary.BigEndian.Uint64(v[0:8]))
	c.through = int64(binary.BigEndian.Uint64(v[8:16]))
	c.epoch = int64(binary.BigEndian.Uint64(v[16:24]))
	if c.after < 0 || c.through < 0 || c.epoch < 0 || c.through != 0 && c.after > c.through {
		return c, ErrInvalid
	}
	return c, nil
}
func changeID(secret []byte, p Principal, seq int64) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("wall-change-id-v1:" + p.ID + "\x00"))
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(seq))
	mac.Write(b[:])
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func changeEpoch(q cardQueryer, p Principal) (int64, error) {
	if p.Owner {
		return 0, nil
	}
	var epoch int64
	e := q.QueryRow("SELECT COALESCE(x.epoch,0) FROM agents a LEFT JOIN change_scope_epochs x ON x.agent_id=a.id WHERE a.id=? AND a.revoked=0", p.ID).Scan(&epoch)
	if errors.Is(e, sql.ErrNoRows) {
		return 0, ErrScope
	}
	return epoch, e
}

// ListChanges pages an ascending fixed high-water slice, rechecking both card
// and private-post visibility at every read. Exhausting a slice returns a
// durable checkpoint which can be polled again for later changes.
func (s *Store) ListChanges(p Principal, f ChangeFilter) (ChangePage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := ChangePage{Changes: []Change{}}
	if f.Limit == 0 {
		f.Limit = 50
	}
	if f.Limit < 1 || f.Limit > 100 {
		return out, ErrInvalid
	}
	// Keep authorization, current scope epoch, key, and activity slice in
	// a single database snapshot, including when other store handles exist.
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	epoch, e := changeEpoch(tx, p)
	if e != nil {
		return out, e
	}
	var key []byte
	if e = tx.QueryRow("SELECT secret FROM change_cursor_key WHERE id=1").Scan(&key); e != nil {
		return out, e
	}
	c := changeCursor{epoch: epoch}
	if f.Cursor != "" {
		c, e = decodeChangeCursor(key, p, f.Cursor)
		if e != nil {
			return out, e
		}
		if c.epoch != epoch {
			out.ResyncRequired = true
			return out, nil
		}
	}
	var latest int64
	if e = tx.QueryRow("SELECT COALESCE(MAX(seq),0) FROM card_changes").Scan(&latest); e != nil {
		return out, e
	}
	if latest < c.after || latest < c.through {
		// A restored database may have lost events since the checkpoint.
		out.ResyncRequired = true
		return out, nil
	}
	if c.through == 0 {
		c.through = latest
	}
	q, a := scope(p)
	args := []any{c.after, c.through, p.Owner, p.ID}
	args = append(args, a...)
	args = append(args, a...)
	args = append(args, f.Limit+1)
	rows, e := tx.Query("SELECT x.seq,x.card_id,x.kind,COALESCE(x.post_id,0) FROM card_changes x JOIN cards c ON c.id=x.card_id WHERE x.seq>? AND x.seq<=? AND (? OR x.visible_actor='' OR x.visible_actor=?) AND "+q+" AND (x.related_card_id IS NULL OR EXISTS(SELECT 1 FROM cards c WHERE c.id=x.related_card_id AND "+q+")) ORDER BY x.seq LIMIT ?", args...)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var seq int64
		var v Change
		if e = rows.Scan(&seq, &v.CardID, &v.Kind, &v.PostID); e != nil {
			return out, e
		}
		if len(out.Changes) == f.Limit {
			out.HasMore = true
			break
		}
		v.ID = changeID(key, p, seq)
		out.Changes = append(out.Changes, v)
		c.after = seq
	}
	if e = rows.Err(); e != nil {
		return out, e
	}
	if !out.HasMore {
		c.after, c.through = c.through, 0
	}
	out.NextCursor, e = encodeChangeCursor(key, p, c)
	return out, e
}
func recordChange(tx *sql.Tx, cardID, kind string, postID int64, visibleActor, relatedCardID string) error {
	_, e := tx.Exec("INSERT INTO card_changes(card_id,kind,post_id,visible_actor,related_card_id) VALUES(?,?,NULLIF(?,0),?,NULLIF(?,''))", cardID, kind, postID, visibleActor, relatedCardID)
	if e != nil {
		return e
	}
	return recordOutboundChange(tx, cardID, kind, postID, visibleActor)
}
func scopedAgents(tx *sql.Tx, cardID string) (map[string]bool, error) {
	rows, e := tx.Query("SELECT DISTINCT a.agent_id FROM agent_tags a JOIN agents g ON g.id=a.agent_id AND g.revoked=0 JOIN tags t ON t.tag=a.tag WHERE t.card_id=?", cardID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			return nil, e
		}
		out[id] = true
	}
	return out, rows.Err()
}

// Scope changes invalidate only affected principals' cursors. This avoids
// emitting a tombstone containing a newly inaccessible card ID. A fresh
// baseline contains only currently accessible cards.
func invalidateChangedScopes(tx *sql.Tx, before, after map[string]bool) error {
	bump := func(agentID string) error {
		_, e := tx.Exec("INSERT INTO change_scope_epochs(agent_id,epoch) VALUES(?,1) ON CONFLICT(agent_id) DO UPDATE SET epoch=epoch+1", agentID)
		return e
	}
	for id := range before {
		if !after[id] {
			if e := bump(id); e != nil {
				return e
			}
		}
	}
	for id := range after {
		if !before[id] {
			if e := bump(id); e != nil {
				return e
			}
		}
	}
	return nil
}
