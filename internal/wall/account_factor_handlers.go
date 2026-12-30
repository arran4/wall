package wall

import "net/http"

func (a *App) beginTOTPForm(w http.ResponseWriter, r *http.Request, s Session) {
	if !a.authForm(w, r) {
		return
	}
	secret, e := a.store.beginTOTP(s, r.PostForm.Get("current"))
	if e != nil {
		a.browserError(w, r, 400, "Unable to start enrollment. Check your password or existing factor.")
		return
	}
	a.draw(w, r, pageData{Title: "Verify authenticator", View: "totp-enroll", CSRF: s.CSRF, TOTPSecret: secret})
}
func (a *App) activateTOTPForm(w http.ResponseWriter, r *http.Request, s Session) {
	if !a.authForm(w, r) {
		return
	}
	tok, codes, e := a.store.activateTOTP(s, r.PostForm.Get("factor"))
	if e != nil {
		a.drawStatus(w, r, pageData{Title: "Verify authenticator", View: "totp-enroll", CSRF: s.CSRF, Error: "Code was not accepted. Try a new code or restart enrollment."}, 400)
		return
	}
	session, e := a.store.Session(tok)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.cookie(w, tok)
	a.draw(w, r, pageData{Title: "Recovery codes", View: "totp-recovery", CSRF: session.CSRF, RecoveryCodes: codes})
}
func (a *App) disableTOTPForm(w http.ResponseWriter, r *http.Request, s Session) {
	if !a.authForm(w, r) {
		return
	}
	tok, e := a.store.disableTOTP(s, r.PostForm.Get("current"), r.PostForm.Get("factor"))
	if e != nil {
		a.browserError(w, r, 400, "Check password and unused authenticator or recovery code.")
		return
	}
	a.cookie(w, tok)
	http.Redirect(w, r, settingsAccountPath, 303)
}
