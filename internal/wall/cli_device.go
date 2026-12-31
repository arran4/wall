package wall

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const cliDeviceLifetime = 10 * time.Minute

var cliDeviceCode = regexp.MustCompile("^[a-f0-9]{12}$")
var cliDeviceVerifier = regexp.MustCompile("^[a-f0-9]{64}$")

func (a *App) cliDeviceRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /api/v1/cli/device/start", a.cliDeviceStart)
	m.HandleFunc("POST /api/v1/cli/device/exchange", a.cliDeviceExchange)
	m.HandleFunc("POST /api/v1/cli/device/cancel", a.cliDeviceCancel)
	m.HandleFunc("GET /cli-login", a.cliDevicePage)
	m.HandleFunc("POST /cli-login", a.action(a.cliDeviceConsent))
}
func (a *App) cliDeviceRequest(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.Header.Get("Origin") != "" || r.URL.RawQuery != "" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		cliAPIError(w, 400, "invalid_request")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		cliAPIError(w, 400, "invalid_request")
		return false
	}
	return true
}
func (s *Store) beginCLIDevice() (code, verifier string, expires int64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return "", "", 0, err
	}
	defer tx.Rollback()
	now := s.stamp()
	if _, err = tx.Exec("DELETE FROM cli_device_logins WHERE expires_ms<=?", now); err != nil {
		return "", "", 0, err
	}
	var active int
	if err = tx.QueryRow("SELECT count(*) FROM cli_device_logins").Scan(&active); err != nil {
		return "", "", 0, err
	}
	if active >= 128 {
		return "", "", 0, ErrConflict
	}
	code, err = randomID(6)
	if err != nil {
		return "", "", 0, err
	}
	verifier, err = randomID(32)
	if err != nil {
		return "", "", 0, err
	}
	expires = s.now().Add(cliDeviceLifetime).UnixMilli()
	if _, err = tx.Exec("INSERT INTO cli_device_logins(verifier_hash,code_hash,expires_ms) VALUES(?,?,?)", hash(verifier), hash(code), expires); err != nil {
		return "", "", 0, err
	}
	err = tx.Commit()
	return
}
func (a *App) cliDeviceStart(w http.ResponseWriter, r *http.Request) {
	var input struct{}
	if !a.cliDeviceRequest(w, r, &input) {
		return
	}
	code, v, expires, err := a.store.beginCLIDevice()
	if err != nil {
		cliAPIStoreError(w, err)
		return
	}
	oauthJSON(w, 201, map[string]any{"user_code": code, "device_verifier": v, "expires_ms": expires, "verification_url": a.issuerURL() + "/cli-login", "tenant_id": a.cfg.TenantID, "interval_seconds": 3})
}
func (s *Store) consentCLIDevice(session Session, code, decision, password, factor, name, card, scope string, days int, permission string) error {
	code = strings.ToLower(strings.TrimSpace(code))
	if !cliDeviceCode.MatchString(code) || (decision != "approve" && decision != "deny") {
		return ErrInvalid
	}
	name = strings.TrimSpace(name)
	card = strings.TrimSpace(card)
	permission = cliPermission(permission)
	if decision == "approve" && (permission == "" || !validAgentDisplayName(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 || (scope != "all" && scope != "card") || (card == "") != (scope == "all") || (days != 30 && days != 90 && days != 365)) {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var pending string
	if err = tx.QueryRow("SELECT decision FROM cli_device_logins WHERE code_hash=? AND expires_ms>?", hash(code), s.stamp()).Scan(&pending); err != nil || pending != "pending" {
		return ErrInvalid
	}
	if decision == "approve" {
		if err = s.authenticatedPasswordTx(tx, session, password); err != nil {
			return err
		}
		if err = s.verifyFactorTx(tx, factor); err != nil {
			return err
		}
		if card != "" {
			if _, err = getCard(tx, owner, card); err != nil {
				return err
			}
		}
		_, err = tx.Exec("UPDATE cli_device_logins SET decision='approved',name=?,card_id=?,days=?,permission=? WHERE code_hash=?", name, card, days, permission, hash(code))
	} else {
		// action wrapper requires live browser session and same-origin CSRF.
		_, err = tx.Exec("UPDATE cli_device_logins SET decision='denied' WHERE code_hash=?", hash(code))
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (a *App) cliDevicePage(w http.ResponseWriter, r *http.Request) {
	session, err := a.session(r)
	if err != nil {
		http.Redirect(w, r, a.protocolPrefix()+"/login?next="+url.QueryEscape(a.protocolPrefix()+"/cli-login"), 303)
		return
	}
	a.draw(w, r, pageData{Title: "Authorize Wall CLI", View: "cli-device", CSRF: session.CSRF})
}
func (a *App) cliDeviceConsent(w http.ResponseWriter, r *http.Request, s Session) {
	if !a.passkeyThrottle(w) {
		return
	}
	days, _ := strconv.Atoi(r.PostForm.Get("days"))
	err := a.store.consentCLIDevice(s, r.PostForm.Get("code"), r.PostForm.Get("decision"), r.PostForm.Get("current"), r.PostForm.Get("factor"), r.PostForm.Get("name"), r.PostForm.Get("card_id"), r.PostForm.Get("scope"), days, r.PostForm.Get("permission"))
	if err != nil {
		a.drawStatus(w, r, pageData{Title: "Authorize Wall CLI", View: "cli-device", CSRF: s.CSRF, Error: "Code, credentials or selected scope were not accepted. Review and try again."}, 400)
		return
	}
	a.draw(w, r, pageData{Title: "Wall CLI decision recorded", View: "cli-device-complete", CSRF: s.CSRF})
}
func (s *Store) exchangeCLIDevice(v string) (string, string, error) {
	if !cliDeviceVerifier.MatchString(v) {
		return "", "invalid_request", nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()
	var decision, name, card, permission string
	var expires int64
	var days int
	err = tx.QueryRow("SELECT decision,name,card_id,days,expires_ms,permission FROM cli_device_logins WHERE verifier_hash=?", hash(v)).Scan(&decision, &name, &card, &days, &expires, &permission)
	if errors.Is(err, sql.ErrNoRows) || err == nil && expires <= s.stamp() {
		return "", "expired", nil
	}
	if err != nil {
		return "", "", err
	}
	if decision == "pending" {
		return "", "pending", nil
	}
	if _, err = tx.Exec("DELETE FROM cli_device_logins WHERE verifier_hash=?", hash(v)); err != nil {
		return "", "", err
	}
	if decision == "denied" {
		return "", "denied", tx.Commit()
	}
	if card != "" {
		if _, err = getCard(tx, owner, card); err != nil {
			return "", "", err
		}
	}
	id, err := randomID(16)
	if err != nil {
		return "", "", err
	}
	secret, err := randomID(32)
	if err != nil {
		return "", "", err
	}
	token := cliTokenPrefix + secret
	if _, err = tx.Exec("INSERT INTO owner_cli_tokens(id,name,token_hash,card_id,created_ms,expires_ms,permission) VALUES(?,?,?,NULLIF(?,''),?,?,?)", id, name, hash(token), card, s.stamp(), s.now().Add(time.Duration(days)*24*time.Hour).UnixMilli(), permission); err != nil {
		return "", "", err
	}
	if err = tx.Commit(); err != nil {
		return "", "", err
	}
	return token, "approved", nil
}
func (a *App) cliDeviceExchange(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Verifier string `json:"device_verifier"`
	}
	if !a.cliDeviceRequest(w, r, &input) {
		return
	}
	tok, state, err := a.store.exchangeCLIDevice(input.Verifier)
	if err != nil {
		cliAPIStoreError(w, err)
		return
	}
	oauthJSON(w, 200, map[string]string{"state": state, "token": tok, "tenant_id": a.cfg.TenantID})
}
func (a *App) cliDeviceCancel(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Verifier string `json:"device_verifier"`
	}
	if !a.cliDeviceRequest(w, r, &input) {
		return
	}
	if !cliDeviceVerifier.MatchString(input.Verifier) {
		cliAPIError(w, 400, "invalid_request")
		return
	}
	a.store.mu.Lock()
	defer a.store.mu.Unlock()
	if _, err := a.store.db.Exec("DELETE FROM cli_device_logins WHERE verifier_hash=?", hash(input.Verifier)); err != nil {
		cliAPIStoreError(w, err)
		return
	}
	oauthJSON(w, 200, map[string]bool{"cancelled": true})
}
