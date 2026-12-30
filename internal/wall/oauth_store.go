package wall

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const oauthRead = "wall:read"
const oauthWrite = "wall:write"
const oauthScope = oauthRead + " " + oauthWrite

type oauthRequest struct {
	ID, Client, Name, Redirect, Challenge, State, Resource, Scope string
	ConsentAccess, ConsentNewTag                                  string
	ConsentTags                                                   []string
	ConsentWrite                                                  bool
}
type oauthTokens struct {
	Access  string `json:"access_token"`
	Type    string `json:"token_type"`
	Expires int    `json:"expires_in"`
	Refresh string `json:"refresh_token"`
	Scope   string `json:"scope"`
}

func validScope(v string) (string, error) {
	if v == "" {
		return oauthRead, nil
	}
	var read, write bool
	for _, x := range strings.Fields(v) {
		switch x {
		case oauthRead, "mcp":
			read = true
		case "offline_access":
			// Compatibility request, not a permission or an identity scope.
		case oauthWrite:
			write = true
		default:
			return "", ErrInvalid
		}
	}
	if !read && write {
		return "", ErrInvalid
	}
	if write {
		return oauthScope, nil
	}
	return oauthRead, nil
}
func (s *Store) oauthRegister(name string, redirects []string, provider, method, secretHash string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	now := s.stamp()
	if _, e = tx.Exec("DELETE FROM oauth_requests WHERE expires<=?", now); e != nil {
		return "", e
	}
	if _, e = tx.Exec("DELETE FROM oauth_clients WHERE created<? AND NOT EXISTS(SELECT 1 FROM oauth_grants WHERE client=oauth_clients.id) AND NOT EXISTS(SELECT 1 FROM oauth_requests WHERE client=oauth_clients.id)", now-int64((24*time.Hour)/time.Millisecond)); e != nil {
		return "", e
	}
	var count int
	if e = tx.QueryRow("SELECT count(*) FROM oauth_clients WHERE created>?", now-int64(time.Minute/time.Millisecond)).Scan(&count); e != nil {
		return "", e
	}
	if count >= 20 {
		return "", ErrConflict
	}
	id, e := randomID(32)
	if e != nil {
		return "", e
	}
	b, e := json.Marshal(redirects)
	if e != nil {
		return "", e
	}
	if _, e = tx.Exec("INSERT INTO oauth_clients(id,name,redirects,created,provider,auth_method,secret_hash) VALUES(?,?,?,?,?,?,?)", id, name, string(b), now, provider, method, secretHash); e != nil {
		return "", e
	}
	return id, tx.Commit()
}
func (s *Store) oauthClientAuth(id, secret, suppliedMethod string) (string, error) {
	var provider, method, digest string
	if len(id) != 64 || s.db.QueryRow("SELECT provider,auth_method,secret_hash FROM oauth_clients WHERE id=?", id).Scan(&provider, &method, &digest) != nil || suppliedMethod != method {
		return "", ErrInvalid
	}
	if method == "none" && secret == "" {
		return provider, nil
	}
	if (method == "client_secret_post" || method == "client_secret_basic") && len(secret) == 64 && subtle.ConstantTimeCompare([]byte(digest), []byte(hash(secret))) == 1 {
		return provider, nil
	}
	return "", ErrInvalid
}

// The provider label comes from the already-validated callback, not an
// arbitrary display name asserted during dynamic registration.
func (v oauthRequest) DisplayName() string {
	switch v.DefaultTag() {
	case "agent:gemini":
		return "Gemini"
	case "agent:chatgpt":
		return "ChatGPT"
	case "agent:muse":
		return "Muse"
	}
	return v.Name
}

func (v oauthRequest) DefaultTag() string {
	if googleOAuthRedirect(v.Redirect) {
		return "agent:gemini"
	}
	if chatGPTOAuthRedirect(v.Redirect) {
		return "agent:chatgpt"
	}
	if museOAuthRedirect(v.Redirect) {
		return "agent:muse"
	}
	return ""
}
func (s *Store) oauthClient(id, redirect string) (string, error) {
	var name, raw string
	if e := s.db.QueryRow("SELECT name,redirects FROM oauth_clients WHERE id=?", id).Scan(&name, &raw); e != nil {
		return "", ErrInvalid
	}
	var redirects []string
	if json.Unmarshal([]byte(raw), &redirects) != nil || !contains(redirects, redirect) {
		return "", ErrInvalid
	}
	return name, nil
}
func (s *Store) oauthRequest(v oauthRequest) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("DELETE FROM oauth_requests WHERE expires<=?", s.stamp()); e != nil {
		return "", e
	}
	var n int
	if e = tx.QueryRow("SELECT count(*) FROM oauth_requests").Scan(&n); e != nil {
		return "", e
	}
	if n >= 512 {
		return "", ErrConflict
	}
	id, e := randomID(32)
	if e != nil {
		return "", e
	}
	if _, e = tx.Exec("INSERT INTO oauth_requests VALUES(?,?,?,?,?,?,?,?)", id, v.Client, v.Redirect, v.Challenge, v.State, v.Resource, v.Scope, s.now().Add(10*time.Minute).UnixMilli()); e != nil {
		return "", e
	}
	return id, tx.Commit()
}

type oauthQuery interface{ QueryRow(string, ...any) *sql.Row }

func getOAuthRequest(q oauthQuery, id string, now int64) (oauthRequest, error) {
	var v oauthRequest
	e := q.QueryRow("SELECT r.id,r.client,c.name,r.redirect,r.challenge,r.state,r.resource,r.scope FROM oauth_requests r JOIN oauth_clients c ON c.id=r.client WHERE r.id=? AND r.expires>?", id, now).Scan(&v.ID, &v.Client, &v.Name, &v.Redirect, &v.Challenge, &v.State, &v.Resource, &v.Scope)
	if errors.Is(e, sql.ErrNoRows) {
		e = ErrInvalid
	}
	return v, e
}
func (s *Store) oauthTags() ([]string, error) {
	rows, e := s.db.Query("SELECT tag FROM tags UNION SELECT tag FROM agent_tags ORDER BY tag")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if e = rows.Scan(&t); e != nil {
			return nil, e
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
func (s *Store) oauthConsent(id string, tags []string, newTag string, create, write, deny bool) (oauthRequest, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return oauthRequest{}, "", e
	}
	defer tx.Rollback()
	v, e := getOAuthRequest(tx, id, s.stamp())
	if e != nil {
		return v, "", e
	}
	if _, e = tx.Exec("DELETE FROM oauth_requests WHERE id=?", id); e != nil {
		return v, "", e
	}
	if deny {
		return v, "", tx.Commit()
	}
	// A new access tag starts empty. The agent_tags row is its durable
	// grant-scoped definition, as with directly registered agents.
	// Collision checks are in this transaction so a newly selected tag
	// cannot accidentally grant access to an existing scope.
	if create {
		if len(tags) != 0 {
			return v, "", ErrInvalid
		}
		tags = []string{newTag}
	} else if newTag != "" {
		return v, "", ErrInvalid
	}
	tags, e = tagsValid(tags)
	if e != nil || len(tags) == 0 {
		return v, "", ErrInvalid
	}
	if e = currentAccessTags(tx, tags); e != nil {
		return v, "", e
	}
	for _, tag := range tags {
		var n int
		if e = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM tags WHERE tag=? UNION SELECT 1 FROM agent_tags WHERE tag=?)", tag, tag).Scan(&n); e != nil {
			return v, "", e
		}
		if (create && n != 0) || (!create && n == 0) {
			return v, "", ErrInvalid
		}
	}
	scope := oauthRead
	if write {
		if v.Scope != oauthScope {
			return v, "", ErrInvalid
		}
		scope = oauthScope
	}
	agent, e := randomID(16)
	if e != nil {
		return v, "", e
	}
	sentinel, e := randomID(32)
	if e != nil {
		return v, "", e
	}
	if _, e = tx.Exec("INSERT INTO agents(id,name,token_hash) VALUES(?,?,?)", agent, "OAuth: "+v.DisplayName(), hash(sentinel)); e != nil {
		return v, "", e
	}
	for _, tag := range tags {
		if _, e = tx.Exec("INSERT INTO agent_tags VALUES(?,?)", agent, tag); e != nil {
			return v, "", e
		}
	}
	if _, e = tx.Exec("INSERT INTO oauth_grants VALUES(?,?,?,?)", agent, v.Client, v.Resource, scope); e != nil {
		return v, "", e
	}
	code, e := randomID(32)
	if e != nil {
		return v, "", e
	}
	if _, e = tx.Exec("INSERT INTO oauth_codes(hash,grant_id,redirect,challenge,expires) VALUES(?,?,?,?,?)", hash(code), agent, v.Redirect, v.Challenge, s.now().Add(5*time.Minute).UnixMilli()); e != nil {
		return v, "", e
	}
	return v, code, tx.Commit()
}
func (s *Store) issueOAuthTokens(tx *sql.Tx, grant, scope string) (oauthTokens, error) {
	var v oauthTokens
	at, e := randomID(32)
	if e != nil {
		return v, e
	}
	rt, e := randomID(32)
	if e != nil {
		return v, e
	}
	v = oauthTokens{"wall_at_" + at, "Bearer", 3600, "wall_rt_" + rt, scope}
	if _, e = tx.Exec("INSERT INTO oauth_tokens(hash,grant_id,kind,expires) VALUES(?,?,?,?),(?,?,?,?)", hash(v.Access), grant, "access", s.now().Add(time.Hour).UnixMilli(), hash(v.Refresh), grant, "refresh", s.now().Add(30*24*time.Hour).UnixMilli()); e != nil {
		return oauthTokens{}, e
	}
	return v, nil
}
func pkce(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}
func (s *Store) exchangeOAuth(code, client, redirect, verifier, resource string) (oauthTokens, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return oauthTokens{}, e
	}
	defer tx.Rollback()
	var grant, challenge, scope string
	var used, revoked bool
	var expires int64
	e = tx.QueryRow("SELECT c.grant_id,c.challenge,g.scope,c.used,a.revoked,c.expires FROM oauth_codes c JOIN oauth_grants g ON g.id=c.grant_id JOIN agents a ON a.id=g.id WHERE c.hash=? AND g.client=? AND c.redirect=? AND g.resource=?", hash(code), client, redirect, resource).Scan(&grant, &challenge, &scope, &used, &revoked, &expires)
	if e != nil || revoked || expires <= s.stamp() || subtle.ConstantTimeCompare([]byte(challenge), []byte(pkce(verifier))) != 1 {
		return oauthTokens{}, ErrInvalid
	}
	if used {
		if _, e = tx.Exec("UPDATE agents SET revoked=1 WHERE id=?", grant); e != nil {
			return oauthTokens{}, e
		}
		if e = tx.Commit(); e != nil {
			return oauthTokens{}, e
		}
		return oauthTokens{}, ErrInvalid
	}
	if _, e = tx.Exec("UPDATE oauth_codes SET used=1 WHERE hash=?", hash(code)); e != nil {
		return oauthTokens{}, e
	}
	v, e := s.issueOAuthTokens(tx, grant, scope)
	if e != nil {
		return v, e
	}
	return v, tx.Commit()
}
func (s *Store) refreshOAuth(token, client, resource, requested string, persistent bool) (oauthTokens, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return oauthTokens{}, e
	}
	defer tx.Rollback()
	var grant, scope string
	var used, revoked bool
	var expires int64
	e = tx.QueryRow("SELECT t.grant_id,g.scope,t.used,a.revoked,t.expires FROM oauth_tokens t JOIN oauth_grants g ON g.id=t.grant_id JOIN agents a ON a.id=g.id WHERE t.hash=? AND t.kind='refresh' AND g.client=? AND g.resource=?", hash(token), client, resource).Scan(&grant, &scope, &used, &revoked, &expires)
	if e != nil || revoked || expires <= s.stamp() {
		return oauthTokens{}, ErrInvalid
	}
	if used {
		if _, e = tx.Exec("UPDATE agents SET revoked=1 WHERE id=?", grant); e != nil {
			return oauthTokens{}, e
		}
		if e = tx.Commit(); e != nil {
			return oauthTokens{}, e
		}
		return oauthTokens{}, ErrInvalid
	}
	if requested != "" && requested != scope {
		if requested != oauthRead || scope != oauthScope {
			return oauthTokens{}, ErrScope
		}
		scope = requested
		if _, e = tx.Exec("UPDATE oauth_grants SET scope=? WHERE id=?", scope, grant); e != nil {
			return oauthTokens{}, e
		}
	}
	if persistent {
		// Confidential Google linking authenticates the client on every refresh.
		// Keep the same refresh credential, extend its lifetime and revoke old access.
		access, e := randomID(32)
		if e != nil {
			return oauthTokens{}, e
		}
		access = "wall_at_" + access
		if _, e = tx.Exec("UPDATE oauth_tokens SET used=1 WHERE grant_id=? AND kind='access'", grant); e != nil {
			return oauthTokens{}, e
		}
		if _, e = tx.Exec("UPDATE oauth_tokens SET expires=? WHERE hash=?", s.now().Add(30*24*time.Hour).UnixMilli(), hash(token)); e != nil {
			return oauthTokens{}, e
		}
		if _, e = tx.Exec("INSERT INTO oauth_tokens(hash,grant_id,kind,expires) VALUES(?,?,?,?)", hash(access), grant, "access", s.now().Add(time.Hour).UnixMilli()); e != nil {
			return oauthTokens{}, e
		}
		return oauthTokens{access, "Bearer", 3600, token, scope}, tx.Commit()
	}
	if _, e = tx.Exec("UPDATE oauth_tokens SET used=1 WHERE grant_id=? AND (kind='access' OR hash=?)", grant, hash(token)); e != nil {
		return oauthTokens{}, e
	}
	v, e := s.issueOAuthTokens(tx, grant, scope)
	if e != nil {
		return v, e
	}
	return v, tx.Commit()
}
func (s *Store) authenticateOAuth(token, resource string) (Principal, bool, error) {
	var p Principal
	var scope string
	if len(token) != 72 || !strings.HasPrefix(token, "wall_at_") {
		return p, false, ErrScope
	}
	e := s.db.QueryRow("SELECT a.id,a.name,g.scope FROM oauth_tokens t JOIN oauth_grants g ON g.id=t.grant_id JOIN agents a ON a.id=g.id WHERE t.hash=? AND t.kind='access' AND t.used=0 AND t.expires>? AND a.revoked=0 AND g.resource=?", hash(token), s.stamp(), resource).Scan(&p.ID, &p.Name, &scope)
	if e != nil {
		return p, false, ErrScope
	}
	return p, scope == oauthScope, nil
}
func (s *Store) revokeOAuth(token, client, resource string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, e := s.db.Exec("UPDATE agents SET revoked=1 WHERE id IN (SELECT t.grant_id FROM oauth_tokens t JOIN oauth_grants g ON g.id=t.grant_id WHERE t.hash=? AND g.client=? AND g.resource=?)", hash(token), client, resource)
	return e
}
