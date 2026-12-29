package wall

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type pillData struct {
	Page   pageData
	Card   Card
	Name   string
	Access bool
}

func pillEditor(page pageData, card Card, name string, access bool) pillData {
	return pillData{Page: page, Card: card, Name: name, Access: access}
}
func (p pageData) WithCard(card Card) pageData {
	p.Card = card
	return p
}
func (p pageData) QueuePredicateURL(field, value string, exclude bool) string {
	q, e := addCardSearchTerm(p.Search, field, value, exclude)
	if e != nil {
		return p.QueueSearchURL(p.Search)
	}
	return p.QueueSearchURL(q)
}
func (p pageData) QueueReadStateURL(state string, exclude, all bool) string {
	search := p.Search
	if all {
		search = ""
	}
	q, e := addCardSearchTerm(search, "readstate", state, exclude)
	if e != nil {
		return p.QueueSearchURL(search)
	}
	return p.QueueSearchURL(q)
}
func cardActionDestination(r *http.Request, id string) string {
	if raw := r.PostForm.Get("return_to"); raw != "" {
		dest := loginDestination(raw)
		if parsed, e := url.ParseRequestURI(dest); e == nil && queueReturnPath(parsed) {
			return dest
		}
	}
	return "/cards/" + id
}

// An individual pill is edited using its exact existing value and card revision;
// access grants and workflow labels are independent collections.
func (a *App) editPill(w http.ResponseWriter, r *http.Request, s Session) {
	for _, key := range []string{"expected_revision", "kind", "old", "value", "action"} {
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
	old, value := r.PostForm.Get("old"), strings.TrimSpace(r.PostForm.Get("value"))
	if _, e = tagsValid([]string{old}); e != nil {
		a.browserFail(w, r, e)
		return
	}
	switch r.PostForm.Get("action") {
	case "remove":
		value = ""
	case "change":
		if _, e = tagsValid([]string{value}); e != nil {
			a.browserFail(w, r, e)
			return
		}
	default:
		a.browserFail(w, r, ErrInvalid)
		return
	}
	id := r.PathValue("id")
	thread, e := a.store.Get(owner, id, 0, 1)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	if thread.Card.Revision != revision {
		a.browserFail(w, r, ErrConflict)
		return
	}
	update := Update{ID: id, ExpectedRevision: &revision}
	var existing []string
	switch r.PostForm.Get("kind") {
	case "workflow":
		existing = thread.Card.Labels
	case "access":
		existing = thread.Card.Tags
	default:
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if !contains(existing, old) {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	next := make([]string, 0, len(existing))
	for _, entry := range existing {
		if strings.HasPrefix(entry, "defer:") {
			continue
		}
		if entry == old {
			if value != "" {
				next = append(next, value)
			}
		} else {
			next = append(next, entry)
		}
	}
	if r.PostForm.Get("kind") == "access" {
		update.Tags = &next
	} else {
		update.Labels = &next
	}
	if _, e = a.store.Update(owner, update); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(id)
	http.Redirect(w, r, cardActionDestination(r, id), http.StatusSeeOther)
}
