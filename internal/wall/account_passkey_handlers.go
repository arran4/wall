package wall

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

const passkeyCookie = "wall_passkey_challenge"

func (a *App) passkeyForm(w http.ResponseWriter, r *http.Request, session *Session) bool {
	w.Header().Set("Cache-Control", "no-store")
	if !a.sameOrigin(r) {
		http.Error(w, "Invalid origin", 403)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if e := r.ParseForm(); e != nil {
		http.Error(w, "Invalid request", 400)
		return false
	}
	if session != nil && subtle.ConstantTimeCompare([]byte(session.CSRF), []byte(r.PostForm.Get("csrf"))) != 1 {
		http.Error(w, "Invalid security token", 403)
		return false
	}
	return true
}
func (a *App) passkeyThrottle(w http.ResponseWriter) bool {
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	now := time.Now()
	if now.Before(a.nextLogin) {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "Try again shortly", 429)
		return false
	}
	a.nextLogin = now.Add(time.Second)
	return true
}
func passkeyReply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}
func passkeyError(w http.ResponseWriter) {
	http.Error(w, "Passkey operation was not accepted. Check your credentials and start again.", 400)
}
func credentialRequest(r *http.Request) *http.Request {
	next := r.Clone(r.Context())
	next.Body = io.NopCloser(bytes.NewReader([]byte(r.PostForm.Get("credential"))))
	next.Header = next.Header.Clone()
	next.Header.Set("Content-Type", "application/json")
	return next
}
func (a *App) passkeyRegistrationBegin(w http.ResponseWriter, r *http.Request) {
	s, e := a.session(r)
	if e != nil {
		http.Error(w, "Sign in required", 401)
		return
	}
	if !a.passkeyForm(w, r, &s) || !a.passkeyThrottle(w) {
		return
	}
	rp, e := passkeyRP(a.cfg.BaseURL)
	if e != nil {
		passkeyError(w)
		return
	}
	opts, id, e := a.store.beginPasskeyRegister(rp, s, r.PostForm.Get("current"), r.PostForm.Get("factor"), r.PostForm.Get("name"))
	if e != nil {
		passkeyError(w)
		return
	}
	passkeyReply(w, map[string]any{"options": opts, "challenge": id, "finish": "/account/passkeys/finish"})
}
func (a *App) passkeyRegistrationFinish(w http.ResponseWriter, r *http.Request) {
	s, e := a.session(r)
	if e != nil {
		http.Error(w, "Sign in required", 401)
		return
	}
	if !a.passkeyForm(w, r, &s) {
		return
	}
	rp, e := passkeyRP(a.cfg.BaseURL)
	if e != nil {
		passkeyError(w)
		return
	}
	token, e := a.store.finishPasskeyRegister(rp, s, r.PostForm.Get("challenge"), credentialRequest(r))
	if e != nil {
		passkeyError(w)
		return
	}
	a.cookie(w, token)
	passkeyReply(w, map[string]string{"redirect": settingsAccountPath})
}
func (a *App) passkeyRevoke(w http.ResponseWriter, r *http.Request) {
	s, e := a.session(r)
	if e != nil {
		http.Error(w, "Sign in required", 401)
		return
	}
	if !a.passkeyForm(w, r, &s) || !a.passkeyThrottle(w) {
		return
	}
	token, e := a.store.revokePasskey(s, r.PostForm.Get("id"), r.PostForm.Get("current"), r.PostForm.Get("factor"))
	if e != nil {
		passkeyError(w)
		return
	}
	a.cookie(w, token)
	http.Redirect(w, r, settingsAccountPath, 303)
}
func (a *App) passkeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	if !a.passkeyForm(w, r, nil) || !a.passkeyThrottle(w) {
		return
	}
	rp, e := passkeyRP(a.cfg.BaseURL)
	if e != nil {
		passkeyError(w)
		return
	}
	binding, e := randomID(32)
	if e != nil {
		passkeyError(w)
		return
	}
	options, id, e := a.store.beginPasskeyLogin(rp, r.PostForm.Get("username"), binding)
	if e != nil {
		passkeyError(w)
		return
	}
	path := a.protocolPrefix() + "/login/passkey/"
	http.SetCookie(w, &http.Cookie{Name: passkeyCookie, Value: binding, Path: path, SameSite: http.SameSiteStrictMode, HttpOnly: true, Secure: a.cfg.CookieSecure, MaxAge: 300})
	passkeyReply(w, map[string]any{"options": options, "challenge": id, "finish": path + "finish"})
}
func (a *App) passkeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	if !a.passkeyForm(w, r, nil) || !a.passkeyThrottle(w) {
		return
	}
	c, e := r.Cookie(passkeyCookie)
	if e != nil || len(c.Value) != 64 {
		passkeyError(w)
		return
	}
	rp, e := passkeyRP(a.cfg.BaseURL)
	if e != nil {
		passkeyError(w)
		return
	}
	lifetime := sessionLifetime
	if r.PostForm.Get("remember") == "1" {
		lifetime = a.cfg.RememberDuration
	}
	token, e := a.store.finishPasskeyLogin(rp, r.PostForm.Get("username"), c.Value, r.PostForm.Get("challenge"), r.PostForm.Get("factor"), lifetime, credentialRequest(r))
	if e != nil {
		if errors.Is(e, errLoginFactor) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnprocessableEntity)
			passkeyReply(w, map[string]bool{"factor_required": true})
			return
		}
		passkeyError(w)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: passkeyCookie, Path: a.protocolPrefix() + "/login/passkey/", MaxAge: -1, SameSite: http.SameSiteStrictMode, HttpOnly: true, Secure: a.cfg.CookieSecure})
	a.cookieFor(w, token, lifetime)
	destination := loginDestination(r.PostForm.Get("next"))
	if oauth := a.oauthLoginRequest(r.PostForm.Get("oauth")); oauth != "" {
		destination = a.protocolPrefix() + "/oauth/consent?request=" + oauth
	}
	passkeyReply(w, map[string]string{"redirect": destination})
}
func passkeyLoginRoute(path string) bool {
	return path == "/login/passkey/begin" || path == "/login/passkey/finish"
}
func tenantPasskeyLoginRoute(path string) bool {
	if !strings.HasPrefix(path, "/t/") {
		return false
	}
	_, rest, ok := strings.Cut(strings.TrimPrefix(path, "/t/"), "/")
	return ok && passkeyLoginRoute("/"+rest)
}
