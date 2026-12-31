package wall

import (
	"net/http"
	"strconv"
)

func (a *App) resourceCreate(w http.ResponseWriter, r *http.Request, s Session) {
	v, e := readResourceSchedule(r)
	if e != nil {
		a.browserError(w, r, http.StatusBadRequest, "Choose a valid check interval (5–10080 minutes) or five-field cron with an IANA time zone.")
		return
	}
	v.CardID = r.PathValue("id")
	v.Provider = r.FormValue("provider")
	// The navigation token and provider origin are different data.
	if values, ok := r.PostForm["provider_origin"]; ok {
		if len(values) != 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		v.Origin = values[0]
	} else {
		// Older rendered forms used the same name. Skip only a validated
		// navigation token for this card; preserve an explicit provider URL.
		for _, raw := range r.PostForm["origin"] {
			if raw == "" {
				continue
			}
			if o, err := parseQueueOrigin(raw); err == nil && o.ID == v.CardID {
				continue
			}
			if v.Origin != "" {
				a.browserFail(w, r, ErrInvalid)
				return
			}
			v.Origin = raw
		}
	}
	v.Repository = r.FormValue("repository")
	v.Kind = r.FormValue("kind")
	v.Identifier = r.FormValue("identifier")
	v.ParentID = r.FormValue("parent_id")
	v.ExpectedCommit = r.FormValue("expected_commit")
	v.ExpectedBranch = r.FormValue("expected_branch")
	if _, e := a.store.CreateResource(owner, v); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.resourceRedirect(w, r)
}
func (a *App) resourceRoute(r *http.Request) (Resource, error) {
	a.store.mu.Lock()
	defer a.store.mu.Unlock()
	v, e := getResource(a.store.db, owner, r.PathValue("resource"))
	if e != nil {
		return v, e
	}
	if v.CardID != r.PathValue("id") {
		return Resource{}, ErrNotFound
	}
	return v, nil
}
func formRevision(r *http.Request, name string) (int64, error) {
	n, e := strconv.ParseInt(r.FormValue(name), 10, 64)
	if e != nil || n < 1 {
		return 0, ErrInvalid
	}
	return n, nil
}
func (a *App) resourceRedirect(w http.ResponseWriter, r *http.Request) {
	a.changed("")
	http.Redirect(w, r, "/cards/"+r.PathValue("id")+"?tab=external", http.StatusSeeOther)
}
func (a *App) resourceObserve(w http.ResponseWriter, r *http.Request, s Session) {
	v, e := a.resourceRoute(r)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	rev, e := formRevision(r, "expected_revision")
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	in := ObserveResourceInput{ResourceID: v.ID, ExpectedRevision: rev, State: r.FormValue("state"), Blocker: r.FormValue("blocker"), EvidenceURL: r.FormValue("evidence_url"), CommitSHA: r.FormValue("commit_sha"), Branch: r.FormValue("branch")}
	if in.Blocker != "" {
		in.State = ""
	}
	if raw := r.FormValue("provider_updated_ms"); raw != "" {
		in.ProviderUpdatedMS, e = strconv.ParseInt(raw, 10, 64)
		if e != nil {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	if _, e = a.store.ObserveResource(owner, in); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.resourceRedirect(w, r)
}
func (a *App) resourceConfirm(w http.ResponseWriter, r *http.Request, s Session) {
	v, e := a.resourceRoute(r)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	rev, e := formRevision(r, "expected_revision")
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	cardRev, e := formRevision(r, "expected_card_revision")
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	if r.FormValue("confirm") != "1" {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if _, e = a.store.ConfirmResource(owner, v.ID, r.FormValue("observation_id"), rev, cardRev); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.resourceRedirect(w, r)
}
func (a *App) resourceMapping(w http.ResponseWriter, r *http.Request, s Session) {
	v, e := a.resourceRoute(r)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	rev, e := formRevision(r, "expected_revision")
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	m := ResourceMapping{State: r.FormValue("state"), Condition: Condition{Status: r.FormValue("condition_status"), All: splitTags(r.FormValue("all")), None: splitTags(r.FormValue("none")), Any: splitTags(r.FormValue("any"))}, Action: RelationAction{Status: r.FormValue("set_status"), Add: splitTags(r.FormValue("add")), Remove: splitTags(r.FormValue("remove"))}}
	cardRev := int64(0)
	if text := r.FormValue("rule_text"); text != "" {
		m, e = parseResourceRule(text, v)
		if e != nil {
			// The parser emits fixed explanatory strings and line numbers only.
			a.browserError(w, r, http.StatusBadRequest, e.Error())
			return
		}
		cardRev, e = formRevision(r, "expected_card_revision")
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
		if state := r.FormValue("original_state"); state != "" && m.State != state {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	if e = a.store.setResourceMapping(owner, v.ID, rev, cardRev, m); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.resourceRedirect(w, r)
}
func (a *App) resourceRemoveMapping(w http.ResponseWriter, r *http.Request, s Session) {
	v, e := a.resourceRoute(r)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	rev, e := formRevision(r, "expected_revision")
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	if e = a.store.RemoveResourceMapping(owner, v.ID, rev, r.FormValue("state")); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.resourceRedirect(w, r)
}
func (a *App) resourcePause(w http.ResponseWriter, r *http.Request, s Session) {
	v, e := a.resourceRoute(r)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	rev, e := formRevision(r, "expected_revision")
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	switch r.FormValue("paused") {
	case "1", "0":
	default:
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if e = a.store.PauseResource(owner, v.ID, rev, r.FormValue("paused") == "1"); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.resourceRedirect(w, r)
}

func (a *App) resourceSchedule(w http.ResponseWriter, r *http.Request, s Session) {
	v, e := a.resourceRoute(r)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	rev, e := formRevision(r, "expected_revision")
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	choice, e := readResourceSchedule(r)
	if e != nil {
		a.browserError(w, r, http.StatusBadRequest, "Choose a valid check interval (5–10080 minutes) or five-field cron with an IANA time zone.")
		return
	}
	if e = a.store.SetResourceSchedule(owner, v.ID, rev, choice); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.resourceRedirect(w, r)
}
