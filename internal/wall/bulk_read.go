package wall

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

const maxBulkRead = 50

var bulkCardID = regexp.MustCompile(`^[0-9a-f]{32}$`)

type bulkReadSnapshot struct {
	ID      string
	Through int64
}
type bulkReadResult struct{ Processed, StillUnread, StillAttention int }

func (s *Store) bulkReadKey() ([]byte, error) {
	var key []byte
	e := s.db.QueryRow("SELECT secret FROM change_cursor_key WHERE id=1").Scan(&key)
	if e != nil {
		return nil, e
	}
	if len(key) != 32 {
		return nil, ErrInvalid
	}
	return key, nil
}
func bulkReadMAC(key []byte, p Principal, body string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("wall-bulk-read-v1\x00" + p.ID + "\x00" + body))
	return mac.Sum(nil)
}

// The token is bound to this tenant's key, owner, card, and the actually
// rendered watermark. Stable tokens allow keyed HTML updates without churn.
func sealBulkRead(key []byte, p Principal, id string, through int64) string {
	body := id + ":" + strconv.FormatInt(through, 10)
	return body + "." + base64.RawURLEncoding.EncodeToString(bulkReadMAC(key, p, body))
}
func decodeBulkRead(key []byte, p Principal, token string) (bulkReadSnapshot, error) {
	if len(token) > 128 {
		return bulkReadSnapshot{}, ErrInvalid
	}
	body, sig, ok := strings.Cut(token, ".")
	if !ok {
		return bulkReadSnapshot{}, ErrInvalid
	}
	actual, e := base64.RawURLEncoding.DecodeString(sig)
	if e != nil || !hmac.Equal(actual, bulkReadMAC(key, p, body)) {
		return bulkReadSnapshot{}, ErrInvalid
	}
	id, watermark, ok := strings.Cut(body, ":")
	through, e := strconv.ParseInt(watermark, 10, 64)
	if !ok || e != nil || through < 0 || !bulkCardID.MatchString(id) {
		return bulkReadSnapshot{}, ErrInvalid
	}
	return bulkReadSnapshot{id, through}, nil
}
func (s *Store) bulkReadTokens(p Principal, watermarks map[string]int64) (map[string]string, error) {
	if !p.Owner {
		return nil, ErrScope
	}
	if len(watermarks) == 0 {
		return nil, nil
	}
	key, e := s.bulkReadKey()
	if e != nil {
		return nil, e
	}
	out := make(map[string]string, len(watermarks))
	for id, w := range watermarks {
		if bulkCardID.MatchString(id) && w >= 0 {
			out[id] = sealBulkRead(key, p, id, w)
		}
	}
	return out, nil
}
func (s *Store) bulkRead(p Principal, action string, tokens []string) (bulkReadResult, error) {
	var out bulkReadResult
	if !p.Owner {
		return out, ErrScope
	}
	if (action != "read" && action != "unread") || len(tokens) < 1 || len(tokens) > maxBulkRead {
		return out, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key, e := s.bulkReadKey()
	if e != nil {
		return out, e
	}
	seen := map[string]bool{}
	snapshots := make([]bulkReadSnapshot, 0, len(tokens))
	for _, token := range tokens {
		v, e := decodeBulkRead(key, p, token)
		if e != nil || seen[v.ID] {
			return out, ErrInvalid
		}
		seen[v.ID] = true
		snapshots = append(snapshots, v)
	}
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	stamp := s.stamp()
	for _, v := range snapshots {
		if action == "read" {
			e = markReadTx(tx, p, v.ID, v.Through, false, nil, false, stamp)
		} else {
			e = markUnreadDB(tx, p, v.ID, stamp)
		}
		if e != nil {
			return bulkReadResult{}, e
		}
		// Report post-operation state; an arriving post or separate owner notice
		// remains actionable even though the selected visible range was read.
		unread, args := cardUnreadPredicate(p)
		notice, noticeArgs, e := ownerAttentionPredicate(p, "owner")
		if e != nil {
			return bulkReadResult{}, e
		}
		params := append(args, noticeArgs...)
		params = append(params, v.ID)
		var u, n bool
		if e = tx.QueryRow("SELECT "+unread+","+notice+" FROM cards c WHERE c.id=?", params...).Scan(&u, &n); e != nil {
			return bulkReadResult{}, e
		}
		out.Processed++
		if u {
			out.StillUnread++
		}
		if n {
			out.StillAttention++
		}
	}
	if e = tx.Commit(); e != nil {
		return bulkReadResult{}, e
	}
	return out, nil
}
func (a *App) bulkReadHandler(w http.ResponseWriter, r *http.Request, _ Session) {
	result, e := a.store.bulkRead(owner, r.PostForm.Get("read_action"), r.PostForm["selection"])
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if e != nil {
		code := errorStatus(e)
		w.WriteHeader(code)
		message := browserErrorMessage(code)
		if code == http.StatusBadRequest {
			message = "Invalid selection. Choose the visible cards again."
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
		return
	}
	a.changed("")
	_ = json.NewEncoder(w).Encode(result)
}
