package wall

import (
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"golang.org/x/crypto/argon2"
	"strings"
	"time"
)

const sessionLifetime = 12 * time.Hour
const DefaultRememberDuration = 30 * 24 * time.Hour

// Only return after successful first-factor proof. Preserve ErrInvalid for store callers.
var errLoginFactor = fmt.Errorf("second factor required or invalid: %w", ErrInvalid)

type Session struct{ CSRF string }
type Agent struct {
	ID, Name                         string
	Tags                             []string
	PreferredTag                     string
	Revoked, Write, OAuth, Purgeable bool
	Revision                         int64
}

func (a Agent) HasTag(tag string) bool { return contains(a.Tags, tag) }
func (a Agent) EffectivePrimaryTag() string {
	if a.Revoked {
		return ""
	}
	return effectivePrimaryTag(a.PreferredTag, a.Tags)
}

func passwordHash(pass string) ([]byte, error) {
	salt := make([]byte, 16)
	if _, e := rand.Read(salt); e != nil {
		return nil, e
	}
	return append(salt, argon2.IDKey([]byte(pass), salt, 2, 64*1024, 2, 32)...), nil
}
func verifyPassword(h []byte, pass string) bool {
	if len(h) != 48 || len(pass) > 256 {
		return false
	}
	return subtle.ConstantTimeCompare(argon2.IDKey([]byte(pass), h[:16], 2, 64*1024, 2, 32), h[16:]) == 1
}
func (s *Store) HasOwner() bool {
	var n int
	return s.db.QueryRow("SELECT COUNT(*) FROM owner").Scan(&n) == nil && n == 1
}
func (s *Store) Bootstrap(pass string) error {
	return s.bootstrapAccount("", pass)
}

func (s *Store) BootstrapAccount(username, pass string) error {
	if !validUsername.MatchString(username) {
		return ErrInvalid
	}
	return s.bootstrapAccount(username, pass)
}

func (s *Store) bootstrapAccount(username, pass string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.HasOwner() || len(pass) < 12 || len(pass) > 256 {
		return ErrInvalid
	}
	h, e := passwordHash(pass)
	if e != nil {
		return e
	}
	_, e = s.db.Exec("INSERT INTO owner(id,password,username) VALUES(1,?,?)", h, username)
	return e
}
func (s *Store) Login(pass string) (string, Session, error) {
	return s.LoginAccount("", pass)
}

func (s *Store) LoginAccount(username, pass string) (string, Session, error) {
	return s.loginAccountFor(username, pass, sessionLifetime)
}

func (s *Store) loginAccountFor(username, pass string, lifetime time.Duration) (string, Session, error) {
	return s.loginAccountWithFactor(username, pass, "", lifetime)
}
func (s *Store) loginAccountWithFactor(username, pass, factor string, lifetime time.Duration) (string, Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return "", Session{}, e
	}
	defer tx.Rollback()
	var h []byte
	var name string
	if tx.QueryRow("SELECT username,password FROM owner WHERE id=1").Scan(&name, &h) != nil || !verifyPassword(h, pass) || name != username {
		return "", Session{}, ErrInvalid
	}
	if e = s.verifyFactorTx(tx, factor); e != nil {
		if errors.Is(e, ErrInvalid) {
			e = errLoginFactor
		}
		return "", Session{}, e
	}
	tok, session, e := s.createSessionTx(tx, lifetime)
	if e != nil {
		return "", Session{}, e
	}
	if e = tx.Commit(); e != nil {
		return "", Session{}, e
	}
	return tok, session, nil
}
func (s *Store) createSessionTx(tx *sql.Tx, lifetime time.Duration) (string, Session, error) {
	tok, e := randomID(32)
	if e != nil {
		return "", Session{}, e
	}
	csrf, e := randomID(32)
	if e != nil {
		return "", Session{}, e
	}
	if _, e = tx.Exec("DELETE FROM sessions WHERE expires<=?", s.stamp()); e != nil {
		return "", Session{}, e
	}
	_, e = tx.Exec("INSERT INTO sessions VALUES(?,?,?)", hash(tok), csrf, s.now().Add(lifetime).UnixMilli())
	return tok, Session{csrf}, e
}
func (s *Store) Session(tok string) (Session, error) {
	var v Session
	if len(tok) != 64 {
		return v, ErrInvalid
	}
	e := s.db.QueryRow("SELECT csrf FROM sessions WHERE hash=? AND expires>?", hash(tok), s.stamp()).Scan(&v.CSRF)
	return v, e
}
func (s *Store) Logout(tok string) { _, _ = s.db.Exec("DELETE FROM sessions WHERE hash=?", hash(tok)) }
func (s *Store) AddAgent(name string, tags []string, permission ...bool) (Agent, string, error) {
	write := len(permission) == 0 || permission[0]
	s.mu.Lock()
	defer s.mu.Unlock()
	var a Agent
	name = strings.TrimSpace(name)
	if len(name) == 0 || len(name) > 80 {
		return a, "", ErrInvalid
	}
	ts, e := tagsValid(tags)
	if e != nil || len(ts) == 0 {
		return a, "", ErrInvalid
	}
	id, e := randomID(16)
	if e != nil {
		return a, "", e
	}
	tok, e := randomID(32)
	if e != nil {
		return a, "", e
	}
	tok = "wall_" + tok
	tx, e := s.db.Begin()
	if e != nil {
		return a, "", e
	}
	defer tx.Rollback()
	if e = currentAccessTags(tx, ts); e != nil {
		return a, "", e
	}
	if _, e = tx.Exec("INSERT INTO agents(id,name,token_hash,can_write) VALUES(?,?,?,?)", id, name, hash(tok), write); e != nil {
		return a, "", e
	}
	for _, t := range ts {
		if _, e = tx.Exec("INSERT INTO agent_tags VALUES(?,?)", id, t); e != nil {
			return a, "", e
		}
	}
	if e = tx.Commit(); e != nil {
		return a, "", e
	}
	return Agent{ID: id, Name: name, Tags: ts, Write: write, Revision: 1}, tok, nil
}
func (s *Store) Agents() ([]Agent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, e := s.db.Query("SELECT a.id,a.name,a.revoked,a.revision,COALESCE(g.scope=?,a.can_write),g.id IS NOT NULL,COALESCE(pt.tag,'') FROM agents a LEFT JOIN oauth_grants g ON g.id=a.id LEFT JOIN agent_primary_tags pt ON pt.agent_id=a.id ORDER BY a.name,a.id", oauthScope)
	if e != nil {
		return nil, e
	}
	out := []Agent{}
	for rows.Next() {
		var a Agent
		if e = rows.Scan(&a.ID, &a.Name, &a.Revoked, &a.Revision, &a.Write, &a.OAuth, &a.PreferredTag); e != nil {
			rows.Close()
			return nil, e
		}
		out = append(out, a)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	for i := range out {
		rows, e = s.db.Query("SELECT tag FROM agent_tags WHERE agent_id=? ORDER BY tag", out[i].ID)
		if e != nil {
			return nil, e
		}
		for rows.Next() {
			var t string
			if e = rows.Scan(&t); e != nil {
				rows.Close()
				return nil, e
			}
			out[i].Tags = append(out[i].Tags, t)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return nil, e
		}
		if out[i].Revoked {
			out[i].Purgeable, e = agentUnreferenced(s.db, out[i].ID)
			if e != nil {
				return nil, e
			}
		}
	}
	return out, nil
}
func (s *Store) Revoke(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, e := s.db.Exec("UPDATE agents SET revoked=1,revision=revision+1 WHERE id=?", id)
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
func (s *Store) Authenticate(tok string) (Principal, error) {
	p, _, e := s.authenticateDirect(tok)
	return p, e
}
func (s *Store) authenticateDirect(tok string) (Principal, bool, error) {
	var p Principal
	var write bool
	if len(tok) != 69 || !strings.HasPrefix(tok, "wall_") {
		return p, false, ErrScope
	}
	e := s.db.QueryRow("SELECT id,name,can_write FROM agents WHERE token_hash=? AND revoked=0", hash(tok)).Scan(&p.ID, &p.Name, &write)
	if errors.Is(e, sql.ErrNoRows) {
		e = ErrScope
	}
	return p, write, e
}
