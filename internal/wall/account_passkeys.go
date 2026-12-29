package wall

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

type passkeyUser struct {
	handle      []byte
	username    string
	credentials []webauthn.Credential
}

func (u passkeyUser) WebAuthnID() []byte                         { return u.handle }
func (u passkeyUser) WebAuthnName() string                       { return u.username }
func (u passkeyUser) WebAuthnDisplayName() string                { return u.username }
func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

type passkeyInfo struct {
	ID, Name string
	Created  int64
}

func (s *Store) passkeys() ([]passkeyInfo, error) {
	rows, e := s.db.Query("SELECT id,name,created FROM account_passkeys ORDER BY created,id")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []passkeyInfo
	for rows.Next() {
		var v passkeyInfo
		if e = rows.Scan(&v.ID, &v.Name, &v.Created); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func passkeyRP(origin string) (*webauthn.WebAuthn, error) {
	u, e := url.Parse(origin)
	if e != nil || u.Hostname() == "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))) {
		return nil, ErrInvalid
	}
	return webauthn.New(&webauthn.Config{RPID: u.Hostname(), RPDisplayName: "Wall", RPOrigins: []string{origin}, AuthenticatorSelection: protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired, UserVerification: protocol.VerificationRequired}, AttestationPreference: protocol.PreferNoAttestation, Timeouts: webauthn.TimeoutsConfig{Login: webauthn.TimeoutConfig{Enforce: true, Timeout: 5 * time.Minute}, Registration: webauthn.TimeoutConfig{Enforce: true, Timeout: 5 * time.Minute}}})
}
func passkeyUserTx(tx *sql.Tx, create bool) (passkeyUser, error) {
	var u passkeyUser
	if e := tx.QueryRow("SELECT username FROM owner WHERE id=1").Scan(&u.username); e != nil {
		return u, e
	}
	if u.username == "" {
		return u, ErrInvalid
	}
	e := tx.QueryRow("SELECT handle FROM account_passkey_user WHERE id=1").Scan(&u.handle)
	if errors.Is(e, sql.ErrNoRows) && create {
		id, e := randomID(32)
		if e != nil {
			return u, e
		}
		u.handle = []byte(id)
		if _, e = tx.Exec("INSERT INTO account_passkey_user VALUES(1,?)", u.handle); e != nil {
			return u, e
		}
	} else if e != nil {
		return u, e
	}
	rows, e := tx.Query("SELECT credential FROM account_passkeys")
	if e != nil {
		return u, e
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		var c webauthn.Credential
		if e = rows.Scan(&data); e != nil {
			return u, e
		}
		if e = json.Unmarshal(data, &c); e != nil {
			return u, e
		}
		u.credentials = append(u.credentials, c)
	}
	return u, rows.Err()
}
func (s *Store) savePasskeyChallenge(tx *sql.Tx, kind, binding, name, username string, data *webauthn.SessionData) (string, error) {
	encoded, e := json.Marshal(data)
	if e != nil {
		return "", e
	}
	id, e := randomID(32)
	if e != nil {
		return "", e
	}
	if _, e = tx.Exec("DELETE FROM account_passkey_challenges WHERE expires<=? OR (kind=? AND binding=?)", s.stamp(), kind, binding); e != nil {
		return "", e
	}
	var n int
	if e = tx.QueryRow("SELECT COUNT(*) FROM account_passkey_challenges").Scan(&n); e != nil {
		return "", e
	}
	if n >= 64 {
		return "", ErrConflict
	}
	_, e = tx.Exec("INSERT INTO account_passkey_challenges VALUES(?,?,?,?,?,?,?)", hash(id), kind, binding, name, username, s.now().Add(5*time.Minute).UnixMilli(), encoded)
	return id, e
}
func (s *Store) getPasskeyChallenge(tx *sql.Tx, id, kind, binding, username string) (webauthn.SessionData, string, error) {
	var v webauthn.SessionData
	var data []byte
	var name string
	if len(id) != 64 {
		return v, "", ErrInvalid
	}
	e := tx.QueryRow("SELECT data,name FROM account_passkey_challenges WHERE id=? AND kind=? AND binding=? AND username=? AND expires>?", hash(id), kind, binding, username, s.stamp()).Scan(&data, &name)
	if e != nil {
		return v, "", ErrInvalid
	}
	e = json.Unmarshal(data, &v)
	return v, name, e
}
func (s *Store) beginPasskeyRegister(rp *webauthn.WebAuthn, session Session, password, factor, name string) (*protocol.CredentialCreation, string, error) {
	name = strings.TrimSpace(name)
	if len(name) == 0 || len(name) > 80 {
		return nil, "", ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return nil, "", e
	}
	defer tx.Rollback()
	if e = s.authenticatedPasswordTx(tx, session, password); e != nil {
		return nil, "", e
	}
	if e = s.verifyFactorTx(tx, factor); e != nil {
		return nil, "", e
	}
	u, e := passkeyUserTx(tx, true)
	if e != nil {
		return nil, "", e
	}
	if len(u.credentials) >= 32 {
		return nil, "", ErrConflict
	}
	ex := make([]protocol.CredentialDescriptor, 0, len(u.credentials))
	for _, c := range u.credentials {
		ex = append(ex, c.Descriptor())
	}
	options, data, e := rp.BeginRegistration(u, webauthn.WithExclusions(ex))
	if e != nil {
		return nil, "", e
	}
	id, e := s.savePasskeyChallenge(tx, "register", hash(session.CSRF), name, u.username, data)
	if e != nil {
		return nil, "", e
	}
	return options, id, tx.Commit()
}
func (s *Store) finishPasskeyRegister(rp *webauthn.WebAuthn, session Session, id string, request *http.Request) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	var n int
	if e = tx.QueryRow("SELECT COUNT(*) FROM sessions WHERE csrf=? AND expires>?", session.CSRF, s.stamp()).Scan(&n); e != nil {
		return "", e
	}
	if n != 1 {
		return "", ErrScope
	}
	u, e := passkeyUserTx(tx, false)
	if e != nil {
		return "", ErrInvalid
	}
	v, name, e := s.getPasskeyChallenge(tx, id, "register", hash(session.CSRF), u.username)
	if e != nil {
		return "", e
	}
	cred, e := rp.FinishRegistration(u, v, request)
	if e != nil || !cred.Flags.UserVerified {
		return "", ErrInvalid
	}
	raw, e := json.Marshal(cred)
	if e != nil {
		return "", e
	}
	if _, e = tx.Exec("INSERT INTO account_passkeys VALUES(?,?,?,?)", base64.RawURLEncoding.EncodeToString(cred.ID), name, raw, s.stamp()); e != nil {
		return "", e
	}
	if _, e = tx.Exec("DELETE FROM account_passkey_challenges; DELETE FROM sessions"); e != nil {
		return "", e
	}
	token, _, e := s.createSessionTx(tx, sessionLifetime)
	if e != nil {
		return "", e
	}
	return token, tx.Commit()
}
func (s *Store) beginPasskeyLogin(rp *webauthn.WebAuthn, username, binding string) (*protocol.CredentialAssertion, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return nil, "", e
	}
	defer tx.Rollback()
	u, e := passkeyUserTx(tx, false)
	if e != nil || u.username != username || len(u.credentials) == 0 {
		return nil, "", ErrInvalid
	}
	options, data, e := rp.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if e != nil {
		return nil, "", e
	}
	id, e := s.savePasskeyChallenge(tx, "login", hash(binding), "", u.username, data)
	if e != nil {
		return nil, "", e
	}
	return options, id, tx.Commit()
}
func (s *Store) finishPasskeyLogin(rp *webauthn.WebAuthn, username, binding, id, factor string, lifetime time.Duration, request *http.Request) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	u, e := passkeyUserTx(tx, false)
	if e != nil || u.username != username {
		return "", ErrInvalid
	}
	v, _, e := s.getPasskeyChallenge(tx, id, "login", hash(binding), username)
	if e != nil {
		return "", e
	}
	lookup := func(rawID, handle []byte) (webauthn.User, error) {
		if !bytes.Equal(handle, u.handle) {
			return nil, ErrScope
		}
		for _, c := range u.credentials {
			if bytes.Equal(rawID, c.ID) {
				return u, nil
			}
		}
		return nil, ErrScope
	}
	cred, e := rp.FinishDiscoverableLogin(lookup, v, request)
	if e != nil || !cred.Flags.UserVerified || cred.Authenticator.CloneWarning {
		return "", ErrInvalid
	}
	if e = s.verifyFactorTx(tx, factor); e != nil {
		return "", e
	}
	raw, e := json.Marshal(cred)
	if e != nil {
		return "", e
	}
	if _, e = tx.Exec("UPDATE account_passkeys SET credential=? WHERE id=?", raw, base64.RawURLEncoding.EncodeToString(cred.ID)); e != nil {
		return "", e
	}
	if _, e = tx.Exec("DELETE FROM account_passkey_challenges WHERE id=?", hash(id)); e != nil {
		return "", e
	}
	token, _, e := s.createSessionTx(tx, lifetime)
	if e != nil {
		return "", e
	}
	return token, tx.Commit()
}
func (s *Store) revokePasskey(session Session, id, password, factor string) (string, error) {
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
	if e = s.verifyFactorTx(tx, factor); e != nil {
		return "", e
	}
	result, e := tx.Exec("DELETE FROM account_passkeys WHERE id=?", id)
	if e != nil {
		return "", e
	}
	n, e := result.RowsAffected()
	if e != nil || n != 1 {
		return "", ErrInvalid
	}
	if _, e = tx.Exec("DELETE FROM account_passkey_challenges; DELETE FROM sessions"); e != nil {
		return "", e
	}
	token, _, e := s.createSessionTx(tx, sessionLifetime)
	if e != nil {
		return "", e
	}
	return token, tx.Commit()
}
