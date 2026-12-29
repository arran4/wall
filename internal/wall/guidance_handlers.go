package wall

import "net/http"

func (a *App) guidance(w http.ResponseWriter, r *http.Request, s Session) {
	g, e := a.store.GetGuidance(owner)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	proposals, e := a.store.GuidanceProposals(owner)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.draw(w, r, pageData{GuidanceProposals: proposals, Title: "Agent guidance", View: "guidance", CSRF: s.CSRF, Guidance: g})
}

func (a *App) saveGuidance(w http.ResponseWriter, r *http.Request, s Session) {
	if decision := r.FormValue("decision"); decision != "" {
		if e := a.store.DecideGuidanceProposal(owner, r.FormValue("proposal_id"), decision); e != nil {
			a.browserFail(w, r, e)
			return
		}
	} else {
		current, e := a.store.GetGuidance(owner)
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
		if current.Owner != nil && !current.Owner.Shared && r.FormValue("publish_legacy") != "1" {
			a.browserFail(w, r, ErrConflict)
			return
		}
		if _, e = a.store.SetGuidance(owner, r.FormValue("expected_revision"), r.FormValue("body"), true); e != nil {
			a.browserFail(w, r, e)
			return
		}
	}
	a.changed("")
	http.Redirect(w, r, settingsGuidancePath, 303)
}
