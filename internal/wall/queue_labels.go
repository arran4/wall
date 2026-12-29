package wall

import (
	"net/http"
	"net/url"
	"strconv"
)

type queueLabelData struct {
	Page pageData
	Card Card
}

func queueLabelEditor(page pageData, card Card) queueLabelData {
	return queueLabelData{Page: page, Card: card}
}

// Queue labels are a revision-checked workflow-label-only mutation. A
// return URL is constructed from queue state, never accepted from the form.
func (a *App) queueLabels(w http.ResponseWriter, r *http.Request, s Session) {
	for _, key := range []string{"expected_revision", "labels", "return_q", "return_offset"} {
		if len(r.PostForm[key]) != 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	revision, e := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
	if e != nil || revision < 1 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	view, search := r.PostForm.Get("return_view"), r.PostForm.Get("return_q")
	// Legacy rendered forms carried a view; translate it, never keep a
	// hidden secondary filter on the new queue.
	if len(r.PostForm["return_view"]) > 1 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if view != "" {
		q, e := queueViewSearch(view, search)
		if e != nil {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		search = q
	}
	offset, e := strconv.Atoi(r.PostForm.Get("return_offset"))
	if e != nil || offset < 0 || offset > 100000 || len(search) > maxCardSearch {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if _, _, e = compileCardSearch(owner, search, a.store.stamp()); e != nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	returnPath := "/"
	if label := r.PostForm.Get("return_collection"); label != "" {
		if len(r.PostForm["return_collection"]) != 1 || !validCollectionLabel(label) {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		returnPath = collectionURL(label)
	}
	if id := r.PostForm.Get("return_group"); id != "" {
		if len(r.PostForm["return_group"]) != 1 || returnPath != "/" || !loginGroupPath.MatchString("/groups/"+id) {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		if _, e = a.store.getGroup(owner, id); e != nil {
			a.browserFail(w, r, e)
			return
		}
		returnPath = "/groups/" + id
	}
	labels := splitTags(r.PostForm.Get("labels"))
	c, e := a.store.Update(owner, Update{ID: r.PathValue("id"), ExpectedRevision: &revision, Labels: &labels})
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(c.ID)
	q := url.Values{"q": {search}}
	if offset != 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	http.Redirect(w, r, returnPath+"?"+q.Encode(), http.StatusSeeOther)
}
