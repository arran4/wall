package wall

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const agentCLIPrefix = "wall_agent_cli_"
const agentCLIScope = "post:append"
const agentCLIAudience = "/api/v1/agent-cli"

// This is a Wall-specific signed bearer envelope, not a general JWT. Its
// fixed HMAC algorithm and audience are not negotiable by callers.
type AgentCLIClaims struct {
	ID                 string `json:"jti"`
	Actor              string `json:"sub"`
	CardID             string `json:"card_id"`
	Issuer             string `json:"iss"`
	Audience           string `json:"aud"`
	Scope              string `json:"scope"`
	Issued             int64  `json:"issued_ms"`
	Expires            int64  `json:"expires_ms"`
	ActivityGeneration string `json:"activity_generation,omitempty"`
}
type AgentCLIInput struct {
	CardID             string `json:"card_id"`
	LifetimeMinutes    int    `json:"lifetime_minutes,omitempty"`
	ActivityGeneration string `json:"activity_generation,omitempty"`
}
type AgentCLIGrant struct {
	AgentCLIClaims
	ExpiresUTC string `json:"expires_utc"`
	Revoked    bool   `json:"revoked"`
	Token      string `json:"token,omitempty"`
}

func signedAgentCLI(key string, claims AgentCLIClaims) (string, error) {
	secret, err := hex.DecodeString(key)
	if err != nil || len(secret) != 32 {
		return "", ErrScope
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	data := agentCLIPrefix + base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(data))
	return data + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}
func decodeAgentCLI(q cardQueryer, token string) (AgentCLIClaims, error) {
	var c AgentCLIClaims
	if len(token) > 4096 || !strings.HasPrefix(token, agentCLIPrefix) {
		return c, ErrScope
	}
	data, signature, ok := strings.Cut(token, ".")
	if !ok {
		return c, ErrScope
	}
	enc := strings.TrimPrefix(data, agentCLIPrefix)
	raw, e := base64.RawURLEncoding.Strict().DecodeString(enc)
	if e != nil {
		return c, ErrScope
	}
	if e = json.Unmarshal(raw, &c); e != nil {
		return c, ErrScope
	}
	var key string
	if e = q.QueryRow("SELECT secret FROM agent_cli_signing_key WHERE singleton=1").Scan(&key); e != nil {
		return c, ErrScope
	}
	expected, e := signedAgentCLI(key, c)
	if e != nil || !hmac.Equal([]byte(expected), []byte(data+"."+signature)) {
		return c, ErrScope
	}
	return c, nil
}
func (s *Store) issueAgentCLI(p Principal, issuer, audience string, input AgentCLIInput) (out AgentCLIGrant, err error) {
	if p.Owner || !tenantKeyPattern.MatchString(input.CardID) {
		return out, ErrInvalid
	}
	minutes := input.LifetimeMinutes
	if minutes == 0 {
		minutes = 60
	}
	if minutes < 1 || minutes > 1440 {
		return out, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = requireWrite(tx, p); err != nil {
		return out, err
	}
	if _, err = getCard(tx, p, input.CardID); err != nil {
		return out, err
	}
	if input.ActivityGeneration != "" {
		if !tenantKeyPattern.MatchString(input.ActivityGeneration) {
			return out, ErrInvalid
		}
		ok, e := activityAppendEligible(tx, p, input.CardID, input.ActivityGeneration, s.stamp())
		if e != nil {
			return out, e
		}
		if !ok {
			return out, ErrConflict
		}
	}
	var key string
	err = tx.QueryRow("SELECT secret FROM agent_cli_signing_key WHERE singleton=1").Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		key, err = randomID(32)
		if err != nil {
			return out, err
		}
		_, err = tx.Exec("INSERT INTO agent_cli_signing_key(singleton,secret) VALUES(1,?)", key)
	}
	if err != nil {
		return out, err
	}
	id, err := randomID(16)
	if err != nil {
		return out, err
	}
	now := s.stamp()
	out.AgentCLIClaims = AgentCLIClaims{ID: id, Actor: p.ID, CardID: input.CardID, Issuer: issuer, Audience: audience, Scope: agentCLIScope, Issued: now, Expires: now + int64(minutes)*time.Minute.Milliseconds(), ActivityGeneration: input.ActivityGeneration}
	out.ExpiresUTC = time.UnixMilli(out.Expires).UTC().Format(time.RFC3339Nano)
	out.Token, err = signedAgentCLI(key, out.AgentCLIClaims)
	if err != nil {
		return AgentCLIGrant{}, err
	}
	_, err = tx.Exec("INSERT INTO agent_cli_grants(id,actor,card_id,issued_ms,expires_ms) VALUES(?,?,?,?,?)", id, p.ID, input.CardID, out.Issued, out.Expires)
	if err != nil {
		return AgentCLIGrant{}, err
	}
	if err = tx.Commit(); err != nil {
		return AgentCLIGrant{}, err
	}
	return out, nil
}
func authenticateAgentCLI(q cardQueryer, token, issuer, audience string, now int64) (AgentCLIClaims, Principal, error) {
	var p Principal
	c, e := decodeAgentCLI(q, token)
	if e != nil || c.Issuer != issuer || c.Audience != audience || c.Scope != agentCLIScope || c.Issued > now || c.Expires <= now || c.Expires-c.Issued > 24*time.Hour.Milliseconds() {
		return c, p, ErrScope
	}
	p.ID = c.Actor
	e = q.QueryRow(`SELECT a.name FROM agent_cli_grants g JOIN agents a ON a.id=g.actor
 WHERE g.id=? AND g.actor=? AND g.card_id=? AND g.issued_ms=? AND g.expires_ms=? AND g.revoked_ms IS NULL AND a.revoked=0`, c.ID, c.Actor, c.CardID, c.Issued, c.Expires).Scan(&p.Name)
	if errors.Is(e, sql.ErrNoRows) {
		return c, p, ErrScope
	}
	if e != nil {
		return c, p, e
	}
	if e = requireWrite(q, p); e != nil {
		return c, p, e
	}
	if _, e = getCard(q, p, c.CardID); e != nil {
		return c, p, e
	}
	return c, p, nil
}
func (s *Store) listAgentCLI(p Principal, card, issuer, audience string) ([]AgentCLIGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e := getCard(s.db, p, card); e != nil {
		return nil, e
	}
	rows, e := s.db.Query("SELECT id,actor,card_id,issued_ms,expires_ms,revoked_ms IS NOT NULL FROM agent_cli_grants WHERE actor=? AND card_id=? ORDER BY issued_ms DESC,id LIMIT 200", p.ID, card)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	result := []AgentCLIGrant{}
	for rows.Next() {
		var g AgentCLIGrant
		if e = rows.Scan(&g.ID, &g.Actor, &g.CardID, &g.Issued, &g.Expires, &g.Revoked); e != nil {
			return nil, e
		}
		g.Issuer, g.Audience, g.Scope = issuer, audience, agentCLIScope
		g.ExpiresUTC = time.UnixMilli(g.Expires).UTC().Format(time.RFC3339Nano)
		result = append(result, g)
	}
	return result, rows.Err()
}
func (s *Store) revokeAgentCLI(p Principal, card, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Revocation is deliberately allowed without current write/card scope: an
	// agent can revoke only its own grant, even after access is downgraded.
	r, e := s.db.Exec("UPDATE agent_cli_grants SET revoked_ms=COALESCE(revoked_ms,?) WHERE actor=? AND card_id=? AND id=?", s.stamp(), p.ID, card, id)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrNotFound
	}
	return nil
}
func (s *Store) appendAgentCLI(token, issuer, audience, card, body, event string, files []FileInput, limits AttachmentLimits) (out cliAppendResult, err error) {
	body = strings.TrimSpace(body)
	if !scriptJobID.MatchString(event) || (body == "" && len(files) == 0) {
		return out, ErrInvalid
	}
	digest, err := mutationDigest(event, struct {
		Body  string
		Files []FileInput
	}{body, files})
	if err != nil {
		return out, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	c, p, err := authenticateAgentCLI(tx, token, issuer, audience, s.stamp())
	if err != nil {
		return out, err
	}
	if card != c.CardID {
		return out, ErrScope
	}
	var prior, raw string
	err = tx.QueryRow("SELECT digest,receipt FROM agent_cli_posts WHERE actor=? AND card_id=? AND event_id=?", p.ID, card, event).Scan(&prior, &raw)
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
	noAck := false
	var release func()
	defer func() {
		if release != nil {
			release()
		}
	}()
	post, err := s.appendEventMetadataFilesTx(tx, p, card, body, false, nil, files, event, nil, limits, PostMetadata{Kind: CommentInformation, Labels: []string{"agent-cli"}, Acknowledgement: AppendAcknowledgement{AcknowledgePriorPosts: &noAck}}, false, &release)
	if err != nil {
		return out, err
	}
	out = cliAppendResult{ID: post.ID, Attachments: post.Attachments}
	if c.ActivityGeneration != "" {
		out.ActivityRenewed, err = renewActivityOnAppend(tx, p, card, c.ActivityGeneration, s.stamp())
		if err != nil {
			return out, err
		}
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	_, err = tx.Exec("INSERT INTO agent_cli_posts(post_id,grant_id,actor,card_id,event_id,digest,receipt) VALUES(?,?,?,?,?,?,?)", post.ID, c.ID, p.ID, card, event, digest, string(encoded))
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s *Store) listOwnAccountAgentCLI(issuer, audience string) ([]AgentCLIGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, e := s.db.Query("SELECT id,actor,card_id,issued_ms,expires_ms,revoked_ms IS NOT NULL FROM agent_cli_grants ORDER BY issued_ms DESC,id LIMIT 200")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	result := []AgentCLIGrant{}
	for rows.Next() {
		var g AgentCLIGrant
		if e = rows.Scan(&g.ID, &g.Actor, &g.CardID, &g.Issued, &g.Expires, &g.Revoked); e != nil {
			return nil, e
		}
		g.Issuer, g.Audience, g.Scope = issuer, audience, agentCLIScope
		g.ExpiresUTC = time.UnixMilli(g.Expires).UTC().Format(time.RFC3339Nano)
		result = append(result, g)
	}
	return result, rows.Err()
}
func (s *Store) ownerRevokeAgentCLI(session Session, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var active int
	e = tx.QueryRow("SELECT COUNT(*) FROM sessions WHERE csrf=? AND expires>?", session.CSRF, s.stamp()).Scan(&active)
	if e != nil {
		return e
	}
	if active != 1 {
		return ErrScope
	}
	r, e := tx.Exec("UPDATE agent_cli_grants SET revoked_ms=COALESCE(revoked_ms,?) WHERE id=?", s.stamp(), id)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrNotFound
	}
	return tx.Commit()
}
