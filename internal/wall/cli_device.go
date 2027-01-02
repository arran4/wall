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

// Device requests grant only the existing owner CLI operations. "read" is
// attachment read, not general card data; "append" is immutable information.
// Agent impersonation and metadata/status write are deliberately unsupported.
type cliDeviceDetails struct {
	Scope      string `json:"scope"`
	CardID     string `json:"card_id,omitempty"`
	Name       string `json:"name"`
	Permission string `json:"permission"`
	Minutes    int    `json:"lifetime_minutes"`
}
type cliDeviceReview struct {
	Code                   string
	Requested              *cliDeviceDetails
	Effective              cliDeviceDetails
	CardTitle              string
	CodeExpires            int64
	RequestedDurationLabel string
}
type cliDeviceDuration struct {
	Minutes int
	Label   string
	StepUp  bool
}

var cliDeviceDurations = []cliDeviceDuration{
	{15, "15 minutes (short)", false}, {60, "1 hour (short)", false},
	{240, "4 hours (short)", false}, {720, "12 hours (short)", false},
	{1440, "24 hours (mid)", true}, {10080, "7 days (mid)", true},
	{43200, "30 days (mid)", true}, {129600, "90 days (long)", true},
	{525600, "365 days (long)", true},
}

func validCLIDeviceDetails(v cliDeviceDetails) bool {
	if !validAgentDisplayName(v.Name) || strings.IndexFunc(v.Name, unicode.IsControl) >= 0 ||
		(v.Scope != "card" && v.Scope != "all") || (v.Scope == "card" && !tenantKeyPattern.MatchString(v.CardID)) ||
		(v.Scope == "all" && v.CardID != "") || v.Permission == "" || cliPermission(v.Permission) == "" {
		return false
	}
	for _, d := range cliDeviceDurations {
		if v.Minutes == d.Minutes {
			return true
		}
	}
	return false
}
func cliDeviceNarrower(request, effective cliDeviceDetails) bool {
	if request.Scope == "card" && (effective.Scope != "card" || effective.CardID != request.CardID) {
		return false
	}
	if effective.Minutes > request.Minutes {
		return false
	}
	return request.Permission == "append_read" || request.Permission == effective.Permission
}
func (s *Store) beginCLIDevice() (string, string, int64, error) {
	return s.beginRequestedCLIDevice(nil)
}
func (s *Store) beginRequestedCLIDevice(request *cliDeviceDetails) (code, verifier string, expires int64, err error) {
	var details string
	if request != nil {
		if !validCLIDeviceDetails(*request) {
			return "", "", 0, ErrInvalid
		}
		b, e := json.Marshal(request)
		if e != nil {
			return "", "", 0, e
		}
		details = string(b)
	}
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
	if _, err = tx.Exec("INSERT INTO cli_device_logins(verifier_hash,code_hash,expires_ms,requested_json) VALUES(?,?,?,?)", hash(verifier), hash(code), expires, details); err != nil {
		return "", "", 0, err
	}
	err = tx.Commit()
	return
}
func (a *App) cliDeviceStart(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Request *cliDeviceDetails `json:"request,omitempty"`
	}
	if !a.cliDeviceRequest(w, r, &input) {
		return
	}
	if input.Request != nil && input.Request.Scope == "card" && !tenantKeyPattern.MatchString(input.Request.CardID) {
		u, e := url.Parse(input.Request.CardID)
		origin, e2 := url.Parse(a.cfg.BaseURL)
		if e != nil || e2 != nil || u.User != nil || u.Scheme != origin.Scheme || u.Host != origin.Host || u.RawPath != "" {
			cliAPIError(w, 400, "invalid_request")
			return
		}
		id, ok := strings.CutPrefix(u.Path, "/cards/")
		if !ok || !tenantKeyPattern.MatchString(id) {
			cliAPIError(w, 400, "invalid_request")
			return
		}
		input.Request.CardID = id
	}
	code, v, expires, err := a.store.beginRequestedCLIDevice(input.Request)
	if err != nil {
		cliAPIStoreError(w, err)
		return
	}
	oauthJSON(w, 201, map[string]any{"user_code": code, "device_verifier": v, "expires_ms": expires, "verification_url": a.issuerURL() + "/cli-login", "tenant_id": a.cfg.TenantID, "interval_seconds": 3})
}
func (s *Store) reviewCLIDevice(session Session, rawCode string) (cliDeviceReview, error) {
	var out cliDeviceReview
	code := strings.ToLower(strings.TrimSpace(rawCode))
	if !cliDeviceCode.MatchString(code) {
		return out, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if e = cliDeviceSession(tx, session, s.stamp()); e != nil {
		return out, e
	}
	var raw, decision string
	if e = tx.QueryRow("SELECT requested_json,decision,expires_ms FROM cli_device_logins WHERE code_hash=? AND expires_ms>?", hash(code), s.stamp()).Scan(&raw, &decision, &out.CodeExpires); e != nil || decision != "pending" {
		return out, ErrInvalid
	}
	out.Code = code
	if raw != "" {
		var v cliDeviceDetails
		if e = json.Unmarshal([]byte(raw), &v); e != nil || !validCLIDeviceDetails(v) {
			return out, ErrInvalid
		}
		for _, duration := range cliDeviceDurations {
			if duration.Minutes == v.Minutes {
				out.RequestedDurationLabel = duration.Label
				break
			}
		}
		out.Requested = &v
		out.Effective = v
		if v.CardID != "" {
			c, err := getCard(tx, owner, v.CardID)
			if err != nil {
				return out, ErrInvalid
			}
			out.CardTitle = c.Title
		}
	}
	if _, e = tx.Exec("UPDATE cli_device_logins SET review_session_hash=? WHERE code_hash=?", hash(session.CSRF), hash(code)); e != nil {
		return out, e
	}
	return out, tx.Commit()
}
func cliDeviceSession(tx *sql.Tx, session Session, now int64) error {
	var n int
	if e := tx.QueryRow("SELECT COUNT(*) FROM sessions WHERE csrf=? AND expires>?", session.CSRF, now).Scan(&n); e != nil {
		return e
	}
	if n != 1 {
		return ErrScope
	}
	return nil
}

// Compatibility for internal callers/tests; browser always requires a reviewed lookup.
func (s *Store) consentCLIDevice(session Session, code, decision, password, factor, name, card, scope string, days int, permission string) error {
	if _, e := s.reviewCLIDevice(session, code); e != nil {
		return e
	}
	return s.consentReviewedCLIDevice(session, code, decision, password, factor, cliDeviceDetails{Scope: scope, CardID: card, Name: name, Permission: cliPermission(permission), Minutes: days * 1440})
}
func (s *Store) consentReviewedCLIDevice(session Session, rawCode, decision, password, factor string, v cliDeviceDetails) error {
	code := strings.ToLower(strings.TrimSpace(rawCode))
	if !cliDeviceCode.MatchString(code) || (decision != "approve" && decision != "deny") {
		return ErrInvalid
	}
	v.Name = strings.TrimSpace(v.Name)
	v.CardID = strings.TrimSpace(v.CardID)
	if decision == "approve" && !validCLIDeviceDetails(v) {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = cliDeviceSession(tx, session, s.stamp()); e != nil {
		return e
	}
	var pending, raw, reviewHash string
	if e = tx.QueryRow("SELECT decision,requested_json,review_session_hash FROM cli_device_logins WHERE code_hash=? AND expires_ms>?", hash(code), s.stamp()).Scan(&pending, &raw, &reviewHash); e != nil || pending != "pending" || reviewHash != hash(session.CSRF) {
		return ErrInvalid
	}
	if decision == "approve" {
		if raw != "" {
			var requested cliDeviceDetails
			if e = json.Unmarshal([]byte(raw), &requested); e != nil || !validCLIDeviceDetails(requested) || !cliDeviceNarrower(requested, v) {
				return ErrInvalid
			}
		}
		// Short and exact-card only: an active signed-in session is sufficient.
		// Any all-card or mid/long grant requires the existing password + factor.
		if v.Scope == "all" || v.Minutes > 720 {
			if e = s.authenticatedPasswordTx(tx, session, password); e != nil {
				return e
			}
			if e = s.verifyFactorTx(tx, factor); e != nil {
				return e
			}
		}
		if v.CardID != "" {
			if _, e = getCard(tx, owner, v.CardID); e != nil {
				return e
			}
		}
		_, e = tx.Exec("UPDATE cli_device_logins SET decision='approved',name=?,card_id=?,days=0,permission=?,approved_minutes=? WHERE code_hash=?", v.Name, v.CardID, v.Permission, v.Minutes, hash(code))
	} else {
		_, e = tx.Exec("UPDATE cli_device_logins SET decision='denied' WHERE code_hash=?", hash(code))
	}
	if e != nil {
		return e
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
	code, decision := r.PostForm.Get("code"), r.PostForm.Get("decision")
	if decision == "lookup" {
		review, e := a.store.reviewCLIDevice(s, code)
		if e != nil {
			a.drawStatus(w, r, pageData{Title: "Authorize Wall CLI", View: "cli-device", CSRF: s.CSRF, Error: "Code not accepted. Check the terminal and try again."}, 400)
			return
		}
		a.draw(w, r, pageData{Title: "Review Wall CLI request", View: "cli-device", CSRF: s.CSRF, CLIDeviceReview: &review})
		return
	}
	if !a.passkeyThrottle(w) {
		return
	}
	minutes, _ := strconv.Atoi(r.PostForm.Get("lifetime_minutes"))
	// Existing browser forms may provide days, but must complete lookup first.
	if minutes == 0 && r.PostForm.Get("lifetime_minutes") == "" {
		days, _ := strconv.Atoi(r.PostForm.Get("days"))
		if days == 30 || days == 90 || days == 365 {
			minutes = days * 1440
		}
	}
	v := cliDeviceDetails{Scope: r.PostForm.Get("scope"), CardID: r.PostForm.Get("card_id"), Name: r.PostForm.Get("name"), Permission: r.PostForm.Get("permission"), Minutes: minutes}
	e := a.store.consentReviewedCLIDevice(s, code, decision, r.PostForm.Get("current"), r.PostForm.Get("factor"), v)
	if e != nil {
		// A failed approval does not bind a new review to this session.
		a.drawStatus(w, r, pageData{Title: "Authorize Wall CLI", View: "cli-device", CSRF: s.CSRF, Error: "Code, credentials or selected scope were not accepted. Look up the code again to review."}, 400)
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
	var days, minutes int
	err = tx.QueryRow("SELECT decision,name,card_id,days,expires_ms,permission,approved_minutes FROM cli_device_logins WHERE verifier_hash=?", hash(v)).Scan(&decision, &name, &card, &days, &expires, &permission, &minutes)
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
	if minutes == 0 {
		minutes = days * 1440
	}
	if !validCLIDeviceDetails(cliDeviceDetails{Scope: map[bool]string{true: "all", false: "card"}[card == ""], CardID: card, Name: name, Permission: permission, Minutes: minutes}) {
		return "", "", ErrInvalid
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
	if _, err = tx.Exec("INSERT INTO owner_cli_tokens(id,name,token_hash,card_id,created_ms,expires_ms,permission) VALUES(?,?,?,NULLIF(?,''),?,?,?)", id, name, hash(token), card, s.stamp(), s.now().Add(time.Duration(minutes)*time.Minute).UnixMilli(), permission); err != nil {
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
