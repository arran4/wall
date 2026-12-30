package wall

import "net/http"

func (a *App) saveCardLink(w http.ResponseWriter, r *http.Request, s Session) {
	for _, key := range []string{"relationship", "custom_relationship", "featured_present", "featured"} {
		if len(r.PostForm[key]) > 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	kind := r.FormValue("relationship")
	if kind == customReferenceType {
		kind = r.FormValue("custom_relationship")
	}
	in := SetCardLink{CardID: r.PathValue("id"), ID: r.PathValue("link"), Relationship: kind, URL: r.FormValue("url"), Label: r.FormValue("label")}
	// Old forms and clients omit the flag, which must not demote an existing
	// typed reference. The new checkbox's explicit marker distinguishes false.
	if r.PostForm.Has("featured_present") || r.PostForm.Has("featured") {
		if r.PostForm.Get("featured_present") != "1" || (r.PostForm.Has("featured") && r.PostForm.Get("featured") != "1") {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		featured := r.PostForm.Get("featured") == "1"
		in.Featured = &featured
	}
	if in.ID != "" {
		var e error
		in.ExpectedRevision, e = formRevision(r, "expected_revision")
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
	}
	if _, e := a.store.PutLink(owner, in); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(in.CardID)
	destination := "/cards/" + in.CardID + "?tab=links"
	if r.PostForm.Get("return_tab") == "evidence" {
		destination = cardEvidenceURL(in.CardID)
		if o, e := parseQueueOrigin(r.PostForm.Get("origin")); e == nil && o.ID == in.CardID {
			destination = originURL(destination, o.token())
		}
	}
	http.Redirect(w, r, destination, http.StatusSeeOther)
}

func (a *App) removeCardLink(w http.ResponseWriter, r *http.Request, s Session) {
	revision, e := formRevision(r, "expected_revision")
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	in := RemoveCardLink{CardID: r.PathValue("id"), ID: r.PathValue("link"), ExpectedRevision: revision}
	if e = a.store.DeleteLink(owner, in); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(in.CardID)
	http.Redirect(w, r, "/cards/"+in.CardID+"?tab=links", http.StatusSeeOther)
}
