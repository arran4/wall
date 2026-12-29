package wall

import (
	"crypto/subtle"
	"database/sql"
	_ "embed"
	"errors"
	"time"

	"github.com/pquerna/otp/totp"
)

//go:embed schema-account-factors.sql
var schemaAccountFactors string

func (s *Store) hasTOTP() bool {
	var n int
	return s.db.QueryRow("SELECT COUNT(*) FROM account_totp").Scan(&n) == nil && n == 1
}

// Matching is windowed at most one step, and the matching counter must
// strictly increase. The counter update and authorization commit together.
func totpStep(secret, code string, now time.Time, last int64) (int64, error) {
	if len(code) != 6 {
		return 0, ErrInvalid
	}
	step := now.Unix() / 30
	for _, v := range []int64{step, step - 1, step + 1} {
		if v <= last {
			continue
		}
		generated, e := totp.GenerateCode(secret, time.Unix(v*30, 0))
		if e != nil {
			return 0, e
		}
		if subtle.ConstantTimeCompare([]byte(generated), []byte(code)) == 1 {
			return v, nil
		}
	}
	return 0, ErrInvalid
}

func (s *Store) verifyFactorTx(tx *sql.Tx, code string) error {
	var secret string
	var last int64
	e := tx.QueryRow("SELECT secret,last_step FROM account_totp WHERE id=1").Scan(&secret, &last)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	if len(code) == 32 {
		result, e := tx.Exec("DELETE FROM account_recovery_codes WHERE hash=?", hash(code))
		if e != nil {
			return e
		}
		n, e := result.RowsAffected()
		if e != nil {
			return e
		}
		if n == 1 {
			return nil
		}
		return ErrInvalid
	}
	v, e := totpStep(secret, code, s.now(), last)
	if e != nil {
		return e
	}
	_, e = tx.Exec("UPDATE account_totp SET last_step=? WHERE id=1", v)
	return e
}

func (s *Store) authenticatedPasswordTx(tx *sql.Tx, session Session, password string) error {
	var n int
	if e := tx.QueryRow("SELECT COUNT(*) FROM sessions WHERE csrf=? AND expires>?", session.CSRF, s.stamp()).Scan(&n); e != nil {
		return e
	}
	if n != 1 {
		return ErrScope
	}
	var h []byte
	if e := tx.QueryRow("SELECT password FROM owner WHERE id=1").Scan(&h); e != nil {
		return e
	}
	if !verifyPassword(h, password) {
		return ErrInvalid
	}
	return nil
}

func (s *Store) beginTOTP(session Session, password string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	if e = s.authenticatedPasswordTx(tx, session, password); e != nil {
		return "", e
	}
	var n int
	if e = tx.QueryRow("SELECT COUNT(*) FROM account_totp").Scan(&n); e != nil {
		return "", e
	}
	if n != 0 {
		return "", ErrConflict
	}
	var name string
	if e = tx.QueryRow("SELECT username FROM owner WHERE id=1").Scan(&name); e != nil {
		return "", e
	}
	if name == "" {
		return "", ErrInvalid
	}
	key, e := totp.Generate(totp.GenerateOpts{Issuer: "Wall", AccountName: name})
	if e != nil {
		return "", e
	}
	if _, e = tx.Exec("INSERT INTO account_totp_pending VALUES(1,?,?,?) ON CONFLICT(id) DO UPDATE SET secret=excluded.secret,session_hash=excluded.session_hash,expires=excluded.expires", key.Secret(), hash(session.CSRF), s.now().Add(10*time.Minute).UnixMilli()); e != nil {
		return "", e
	}
	if e = tx.Commit(); e != nil {
		return "", e
	}
	return key.Secret(), nil
}

func (s *Store) activateTOTP(session Session, code string) (string, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return "", nil, e
	}
	defer tx.Rollback()
	var n int
	if e = tx.QueryRow("SELECT COUNT(*) FROM sessions WHERE csrf=? AND expires>?", session.CSRF, s.stamp()).Scan(&n); e != nil {
		return "", nil, e
	}
	if n != 1 {
		return "", nil, ErrScope
	}
	var secret string
	if e = tx.QueryRow("SELECT secret FROM account_totp_pending WHERE id=1 AND session_hash=? AND expires>?", hash(session.CSRF), s.stamp()).Scan(&secret); e != nil {
		return "", nil, ErrInvalid
	}
	step, e := totpStep(secret, code, s.now(), -1)
	if e != nil {
		return "", nil, e
	}
	if _, e = tx.Exec("INSERT INTO account_totp VALUES(1,?,?)", secret, step); e != nil {
		return "", nil, e
	}
	if _, e = tx.Exec("DELETE FROM account_totp_pending; DELETE FROM account_recovery_codes;"); e != nil {
		return "", nil, e
	}
	var codes []string
	for range 10 {
		code, e := randomID(16)
		if e != nil {
			return "", nil, e
		}
		if _, e = tx.Exec("INSERT INTO account_recovery_codes VALUES(?)", hash(code)); e != nil {
			return "", nil, e
		}
		codes = append(codes, code)
	}
	if _, e = tx.Exec("DELETE FROM account_passkey_challenges; DELETE FROM sessions"); e != nil {
		return "", nil, e
	}
	token, _, e := s.createSessionTx(tx, sessionLifetime)
	if e != nil {
		return "", nil, e
	}
	if e = tx.Commit(); e != nil {
		return "", nil, e
	}
	return token, codes, nil
}

func (s *Store) disableTOTP(session Session, password, code string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	if e = s.authenticatedPasswordTx(tx, session, password); e != nil {
		return "", e
	}
	if e = s.verifyFactorTx(tx, code); e != nil {
		return "", e
	}
	if _, e = tx.Exec("DELETE FROM account_totp; DELETE FROM account_totp_pending; DELETE FROM account_recovery_codes; DELETE FROM account_passkey_challenges; DELETE FROM sessions"); e != nil {
		return "", e
	}
	token, _, e := s.createSessionTx(tx, sessionLifetime)
	if e != nil {
		return "", e
	}
	return token, tx.Commit()
}
