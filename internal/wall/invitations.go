package wall

import (
	"crypto/subtle"
	"net/http"
	"time"
)

func (i *Installation) invitesPage(w http.ResponseWriter, r *http.Request, s Session) {
	i.showInvites(w, r, s, "", "")
}
func (i *Installation) showInvites(w http.ResponseWriter, r *http.Request, s Session, link, message string) {
	if i.first.store.AccountName() == "" {
		i.first.browserError(w, r, 403, "Choose a named owner account before inviting.")
		return
	}
	v, e := i.registry.invites()
	if e != nil {
		i.first.browserFail(w, r, e)
		return
	}
	i.first.draw(w, r, pageData{Title: "Invitations", View: "invitations", CSRF: s.CSRF, Invites: v, InviteLink: link, Error: message})
}
func (i *Installation) createInvite(w http.ResponseWriter, r *http.Request, s Session) {
	if i.first.store.AccountName() == "" {
		i.first.browserError(w, r, 403, "Choose a named owner account before inviting.")
		return
	}
	_, token, e := i.registry.createInvite(24 * time.Hour)
	if e != nil {
		i.first.browserFail(w, r, e)
		return
	}
	// Fragment is never sent to the HTTP server or reverse proxy.
	i.showInvites(w, r, s, i.first.cfg.BaseURL+"/invite#"+token, "")
}
func (i *Installation) revokeInvite(w http.ResponseWriter, r *http.Request, s Session) {
	if e := i.registry.revokeInvite(r.PostForm.Get("id")); e != nil {
		i.first.browserFail(w, r, e)
		return
	}
	http.Redirect(w, r, "/invitations", 303)
}
func (i *Installation) enrollPage(w http.ResponseWriter, r *http.Request) {
	csrf, e := randomID(32)
	if e != nil {
		i.first.browserFail(w, r, e)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "wall_invite_csrf", Value: csrf, Path: "/invite", Secure: i.first.cfg.CookieSecure, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 600})
	// Link token is a URL fragment and never appears in a referrer.
	i.first.draw(w, r, pageData{Title: "Create your account", View: "invite", InviteCSRF: csrf})
}
func (i *Installation) enroll(w http.ResponseWriter, r *http.Request) {
	if !i.first.sameOrigin(r) {
		i.first.browserError(w, r, 403, "Invalid origin.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if e := r.ParseForm(); e != nil {
		i.first.browserFormError(w, r, e)
		return
	}
	c, e := r.Cookie("wall_invite_csrf")
	if e != nil || len(c.Value) != 64 || subtle.ConstantTimeCompare([]byte(c.Value), []byte(r.PostForm.Get("invite_csrf"))) != 1 {
		i.first.browserError(w, r, 403, "Reload the invitation before trying again.")
		return
	}
	if _, e = i.boundary.selectSession(r); e == nil {
		i.first.browserError(w, r, 409, "Sign out of your existing account before accepting an invitation.")
		return
	}
	if r.PostForm.Get("password") != r.PostForm.Get("confirm") {
		i.first.browserError(w, r, 400, "Passwords do not match.")
		return
	}
	id, store, e := i.registry.redeem(r.PostForm.Get("token"), r.PostForm.Get("username"), r.PostForm.Get("password"), func(name string) bool { return i.available(name, nil) })
	if e != nil {
		i.first.browserError(w, r, 400, "Unable to accept this invitation. Check the invitation, username and password.")
		return
	}
	cfg := i.first.cfg
	cfg.TenantID = id
	cfg.BootstrapToken = ""
	store.disk = i.first.store.disk
	app, e := NewApp(store, cfg)
	if e != nil {
		store.Close()
		i.first.browserError(w, r, 500, "Account recorded. Restart the installation before signing in.")
		return
	}
	if e = store.prepareBrowserSessions(cfg.Version); e != nil {
		store.Close()
		i.first.browserError(w, r, 500, "Account recorded. Restart the installation before signing in.")
		return
	}
	apps := map[string]*App{id: app}
	for key, a := range i.boundary.apps {
		apps[key] = a
	}
	// Publish only after the catalog has committed. Restart can recover
	// an accepted account even if this process stops before publication.
	b, e := newTenantBoundary(i.first, apps)
	if e != nil {
		store.Close()
		i.first.browserError(w, r, 500, "Account recorded. Restart the installation before signing in.")
		return
	}
	i.boundary = b
	tok, _, e := store.LoginAccount(r.PostForm.Get("username"), r.PostForm.Get("password"))
	if e != nil {
		i.first.browserError(w, r, 500, "Account created. Sign in with your chosen credentials.")
		return
	}
	app.cookie(w, tok)
	http.SetCookie(w, &http.Cookie{Name: "wall_invite_csrf", Path: "/invite", MaxAge: -1, Secure: i.first.cfg.CookieSecure, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/", 303)
}
