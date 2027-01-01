package wall

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

const cliTokenPrefix = "wall_cli_"

type cliGrant struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	CardID     string `json:"card_id,omitempty"`
	Created    int64  `json:"created_ms"`
	Expires    int64  `json:"expires_ms"`
	Revoked    bool   `json:"revoked"`
	Permission string `json:"permission"`
}

func scanCLIGrant(q scanner) (v cliGrant, err error) {
	err = q.Scan(&v.ID, &v.Name, &v.CardID, &v.Created, &v.Expires, &v.Revoked, &v.Permission)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrScope
	}
	return
}

const cliColumns = "id,name,COALESCE(card_id,''),created_ms,expires_ms,revoked_ms IS NOT NULL,permission"

// No API request can manufacture a Principal with Owner=true. A narrowly
// scoped, independently revocable credential must be verified here and again
// under the same Store lock/transaction as any owner-authored mutation.
func cliGrantTx(q cardQueryer, token string, now int64) (cliGrant, error) {
	if len(token) != len(cliTokenPrefix)+64 || !strings.HasPrefix(token, cliTokenPrefix) {
		return cliGrant{}, ErrScope
	}
	return scanCLIGrant(q.QueryRow("SELECT "+cliColumns+" FROM owner_cli_tokens WHERE token_hash=? AND revoked_ms IS NULL AND expires_ms>?", hash(token), now))
}

func (s *Store) authenticateCLI(token string) (cliGrant, error) {
	return cliGrantTx(s.db, token, s.stamp())
}

func cliPermission(raw string) string {
	if raw == "" {
		return "append"
	}
	switch raw {
	case "append", "read", "append_read":
		return raw
	}
	return ""
}
func (v cliGrant) canAppend() bool { return v.Permission == "append" || v.Permission == "append_read" }
func (v cliGrant) canRead() bool   { return v.Permission == "read" || v.Permission == "append_read" }
func (v cliGrant) scopes() []string {
	out := []string{}
	if v.canAppend() {
		out = append(out, "post:append")
	}
	if v.canRead() {
		out = append(out, "attachment:read")
	}
	return out
}
func (s *Store) issueCLI(session Session, password, factor, name, card string, all bool, days int, permission string) (cliGrant, string, error) {
	name = strings.TrimSpace(name)
	permission = cliPermission(permission)
	if permission == "" || !validAgentDisplayName(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 || (card == "") != all || (days != 30 && days != 90 && days != 365) {
		return cliGrant{}, "", ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return cliGrant{}, "", err
	}
	defer tx.Rollback()
	if err = s.authenticatedPasswordTx(tx, session, password); err != nil {
		return cliGrant{}, "", err
	}
	if err = s.verifyFactorTx(tx, factor); err != nil {
		return cliGrant{}, "", err
	}
	if card != "" {
		if _, err = getCard(tx, owner, card); err != nil {
			return cliGrant{}, "", err
		}
	}
	id, err := randomID(16)
	if err != nil {
		return cliGrant{}, "", err
	}
	secret, err := randomID(32)
	if err != nil {
		return cliGrant{}, "", err
	}
	tok := cliTokenPrefix + secret
	v := cliGrant{ID: id, Name: name, CardID: card, Permission: permission, Created: s.stamp(), Expires: s.now().Add(time.Duration(days) * 24 * time.Hour).UnixMilli()}
	_, err = tx.Exec("INSERT INTO owner_cli_tokens(id,name,token_hash,card_id,created_ms,expires_ms,permission) VALUES(?,?,?,NULLIF(?,''),?,?,?)", v.ID, v.Name, hash(tok), v.CardID, v.Created, v.Expires, v.Permission)
	if err != nil {
		return cliGrant{}, "", err
	}
	if err = tx.Commit(); err != nil {
		return cliGrant{}, "", err
	}
	return v, tok, nil
}

func (s *Store) listCLI() ([]cliGrant, error) {
	rows, err := s.db.Query("SELECT " + cliColumns + " FROM owner_cli_tokens ORDER BY created_ms DESC,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []cliGrant
	for rows.Next() {
		v, err := scanCLIGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) revokeCLI(session Session, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var active int
	if err = tx.QueryRow("SELECT COUNT(*) FROM sessions WHERE csrf=? AND expires>?", session.CSRF, s.stamp()).Scan(&active); err != nil {
		return err
	}
	if active != 1 {
		return ErrScope
	}
	n, err := tx.Exec("UPDATE owner_cli_tokens SET revoked_ms=COALESCE(revoked_ms,?) WHERE id=?", s.stamp(), id)
	if err != nil {
		return err
	}
	count, err := n.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrNotFound
	}
	return tx.Commit()
}

func (s *Store) revokeCLISelf(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	v, err := cliGrantTx(tx, token, s.stamp())
	if err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE owner_cli_tokens SET revoked_ms=? WHERE id=?", s.stamp(), v.ID); err != nil {
		return err
	}
	return tx.Commit()
}

type cliAppendResult struct {
	ID              int64           `json:"id"`
	CardURL         string          `json:"card_url,omitempty"`
	PostURL         string          `json:"post_url,omitempty"`
	Attachments     []AttachmentRef `json:"attachments,omitempty"`
	Replayed        bool            `json:"replayed"`
	ActivityRenewed bool            `json:"activity_renewed,omitempty"`
}

// CLI credentials can only append informational owner comments with optional
// files. No arbitrary status, agent, closure, action, tag or read mutation is
// accepted. Stable retry receipt and immutable credential provenance are
// committed with the original post and attachment bytes.
func (s *Store) appendCLI(token, card, body, event string, files []FileInput, limits AttachmentLimits) (out cliAppendResult, err error) {
	if event == "" {
		return out, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	v, err := cliGrantTx(tx, token, s.stamp())
	if err != nil {
		return out, err
	}
	if !v.canAppend() || (v.CardID != "" && v.CardID != card) {
		return out, ErrScope
	}
	if _, err = getCard(tx, owner, card); err != nil {
		return out, err
	}
	body = strings.TrimSpace(body)
	digest, err := mutationDigest(event, struct {
		Body  string
		Files []FileInput
	}{body, files})
	if err != nil {
		return out, err
	}
	var prior, raw string
	err = tx.QueryRow("SELECT digest,receipt FROM owner_cli_posts WHERE card_id=? AND event_id=?", card, event).Scan(&prior, &raw)
	if err == nil {
		if prior != digest {
			return out, ErrConflict
		}
		if err = json.Unmarshal([]byte(raw), &out); err != nil {
			return out, err
		}
		out.Replayed = true
		return out, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	var diskRelease func()
	defer func() {
		if diskRelease != nil {
			diskRelease()
		}
	}()
	post, err := s.appendEventMetadataFilesTx(tx, owner, card, body, false, nil, files, event, nil, limits, PostMetadata{Kind: CommentInformation}, false, &diskRelease)
	if err != nil {
		return out, err
	}
	out = cliAppendResult{ID: post.ID, Attachments: post.Attachments}
	encoded, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	_, err = tx.Exec("INSERT INTO owner_cli_posts(post_id,card_id,token_id,event_id,digest,receipt) VALUES(?,?,?,?,?,?)", post.ID, card, v.ID, event, digest, string(encoded))
	if err != nil {
		return out, fmt.Errorf("record CLI provenance: %w", err)
	}
	return out, tx.Commit()
}
