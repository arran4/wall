package wall

import (
	"errors"
	"net/http"
	"regexp"
	"time"
)

var validUsername = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,79}$`)

func (s *Store) AccountName() string {
	var name string
	_ = s.db.QueryRow("SELECT username FROM owner WHERE id=1").Scan(&name)
	return name
}

// ChangeAccount replaces the legacy password or rotates named credentials and
// sessions in one transaction. Failure leaves the previous login usable.
func (s *Store) ChangeAccount(session Session, current, username, password, confirmation string) (string, error) {
	return s.changeAccountWithFactor(session, current, username, password, confirmation, "")
}
func (s *Store) changeAccountWithFactor(session Session, current, username, password, confirmation, factor string) (string, error) {
	if !validUsername.MatchString(username) || len(password) < 12 || len(password) > 256 || password != confirmation {
		return "", ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	var active int
	if e = tx.QueryRow("SELECT COUNT(*) FROM sessions WHERE csrf=? AND expires>?", session.CSRF, s.stamp()).Scan(&active); e != nil {
		return "", e
	}
	if active != 1 {
		return "", ErrScope
	}
	var previous []byte
	var oldName string
	if e = tx.QueryRow("SELECT username,password FROM owner WHERE id=1").Scan(&oldName, &previous); e != nil {
		return "", e
	}
	if !verifyPassword(previous, current) || (oldName == "" && password == current) || (oldName == username && password == current) {
		return "", ErrInvalid
	}
	if e = s.verifyFactorTx(tx, factor); e != nil {
		return "", e
	}
	h, e := passwordHash(password)
	if e != nil {
		return "", e
	}
	if !verifyPassword(h, password) {
		return "", ErrInvalid
	}
	if _, e = tx.Exec("UPDATE owner SET username=?,password=? WHERE id=1", username, h); e != nil {
		return "", e
	}
	tok, e := randomID(32)
	if e != nil {
		return "", e
	}
	csrf, e := randomID(32)
	if e != nil {
		return "", e
	}
	if _, e = tx.Exec("DELETE FROM account_totp_pending; DELETE FROM account_passkey_challenges; DELETE FROM sessions"); e != nil {
		return "", e
	}
	if _, e = tx.Exec("INSERT INTO sessions VALUES(?,?,?)", hash(tok), csrf, s.now().Add(sessionLifetime).UnixMilli()); e != nil {
		return "", e
	}
	if e = tx.Commit(); e != nil {
		return "", e
	}
	return tok, nil
}

func (a *App) accountPage(w http.ResponseWriter, r *http.Request, s Session) {
	a.draw(w, r, pageData{Title: "Account", View: "account", CSRF: s.CSRF, AccountName: a.store.AccountName()})
}

func (a *App) updateAccount(w http.ResponseWriter, r *http.Request, s Session) {
	// Share the login rate limit with other password-verifying browser requests.
	a.loginMu.Lock()
	now := time.Now()
	if now.Before(a.nextLogin) {
		a.loginMu.Unlock()
		w.Header().Set("Retry-After", "1")
		a.browserError(w, r, http.StatusTooManyRequests, "")
		return
	}
	a.nextLogin = now.Add(time.Second)
	a.loginMu.Unlock()
	tok, e := a.store.changeAccountWithFactor(s, r.FormValue("current"), r.FormValue("username"), r.FormValue("password"), r.FormValue("confirm"), r.FormValue("factor"))
	if errors.Is(e, ErrInvalid) {
		a.drawStatus(w, r, pageData{Title: "Account", View: "account", CSRF: s.CSRF, AccountName: a.store.AccountName(), Error: "Check your current password and factor (if enabled), choose a valid username and a password of at least 12 characters (different from your legacy password), and repeat it exactly."}, http.StatusBadRequest)
		return
	}
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.cookie(w, tok)
	// Navigate with a fresh session and CSRF token.
	http.Redirect(w, r, settingsAccountPath, http.StatusSeeOther)
}
