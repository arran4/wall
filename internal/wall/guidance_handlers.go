package wall

import "net/http"

func (a *App) guidance(w http.ResponseWriter, r *http.Request, s Session) {
	g, e := a.store.GetGuidance(owner)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.draw(w, r, pageData{Title: "Agent guidance", View: "guidance", CSRF: s.CSRF, Guidance: g})
}

func (a *App) saveGuidance(w http.ResponseWriter, r *http.Request, s Session) {
	if _, e := a.store.SetGuidance(owner, r.FormValue("expected_revision"), r.FormValue("body"), r.FormValue("shared") == "1"); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	http.Redirect(w, r, "/guidance", 303)
}
