package wall

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func relationCardID(raw, base string) string {
	raw = strings.TrimSpace(raw)
	if u, e := url.Parse(raw); e == nil && u.IsAbs() {
		if u.Scheme+"://"+u.Host != base || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return ""
		}
		raw = u.Path
	}
	raw = strings.TrimPrefix(raw, "/cards/")
	if raw == "" || strings.ContainsAny(raw, "/?#") {
		return ""
	}
	return raw
}
func (a *App) createRelation(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	other := relationCardID(r.FormValue("other"), a.cfg.BaseURL)
	v := Relation{SourceID: id, TargetID: other, Condition: Condition{Status: r.FormValue("status"), All: splitTags(r.FormValue("all")), None: splitTags(r.FormValue("none")), Any: splitTags(r.FormValue("any"))},
		TargetCondition: Condition{Status: r.FormValue("target_status"), All: splitTags(r.FormValue("target_all")), None: splitTags(r.FormValue("target_none")), Any: splitTags(r.FormValue("target_any"))},
		Action:          RelationAction{Status: r.FormValue("set_status"), Add: splitTags(r.FormValue("add")), Remove: splitTags(r.FormValue("remove"))}}
	if text := r.FormValue("rule_text"); text != "" {
		var invalidation RelationInvalidation
		source, target, action, e := parseRuleDSL(text, &invalidation)
		if e != nil {
			a.browserError(w, r, http.StatusBadRequest, e.Error())
			return
		}
		v.Condition, v.TargetCondition, v.Action, v.Invalidation = source, target, action, &invalidation
	}
	switch r.FormValue("direction") {
	case "outgoing":
	case "incoming":
		v.SourceID, v.TargetID = v.TargetID, v.SourceID
	default:
		a.browserFail(w, r, ErrInvalid)
		return
	}
	saved, e := a.store.CreateRelation(owner, v)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	ruleSaveReceipt(w, r, id, saved.ID)
}
func (a *App) disableRelation(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	rule, e := strconv.ParseInt(r.PathValue("rule"), 10, 64)
	if e != nil || rule < 1 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	revision, _ := strconv.ParseInt(r.FormValue("target_revision"), 10, 64)
	if e = a.store.DisableRelation(owner, rule, id, revision); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	http.Redirect(w, r, "/cards/"+id+"?tab=rules", 303)
}

func (a *App) replaceRelation(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	rule, e := strconv.ParseInt(r.PathValue("rule"), 10, 64)
	if e != nil || rule < 1 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	revision, _ := strconv.ParseInt(r.FormValue("target_revision"), 10, 64)
	saved, e := a.store.ReplaceRelation(owner, rule, id, r.FormValue("rule_text"), revision)
	if e != nil {
		if errors.Is(e, ErrInvalid) {
			a.browserError(w, r, http.StatusBadRequest, e.Error())
			return
		}
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	ruleSaveReceipt(w, r, id, saved.ID)
}

// Native forms retain their redirect fallback; the enhanced editor receives a
// compact committed receipt and can apply the scoped WSS update in-place.
func ruleSaveReceipt(w http.ResponseWriter, r *http.Request, id string, rule int64) {
	dest := "/cards/" + id + "?tab=rules"
	if r.Header.Get("X-Wall-Rule") == "1" {
		w.Header().Set("X-Wall-Rule-Location", dest)
		w.Header().Set("X-Wall-Rule-ID", strconv.FormatInt(rule, 10))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}
