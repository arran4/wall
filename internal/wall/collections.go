package wall

import (
	"database/sql"
	_ "embed"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

//go:embed schema-collection-notes.sql
var schemaCollectionNotes string

type LabelCollection struct {
	Label     string `json:"label"`
	URL       string `json:"url"`
	CardCount int    `json:"card_count"`
}
type CollectionFilter struct {
	Prefix string `json:"prefix,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
}
type CollectionPage struct {
	Collections []LabelCollection `json:"collections"`
	NextOffset  *int              `json:"next_offset,omitempty"`
}
type CollectionNote struct {
	Revision int64
	Body     string
	Updated  int64
}

func validCollectionLabel(label string) bool {
	return tagRE.MatchString(label) && !strings.HasPrefix(label, "defer:")
}
func collectionURL(label string) string {
	return "/collections/" + url.PathEscape(label)
}

func (s *Store) ListCollections(p Principal, f CollectionFilter) (CollectionPage, error) {
	out := CollectionPage{Collections: []LabelCollection{}}
	if f.Prefix == "" {
		f.Prefix = "project:"
	}
	if !validCollectionLabel(f.Prefix) || f.Offset < 0 || f.Offset > 100000 || f.Limit < 0 || f.Limit > 100 {
		return out, ErrInvalid
	}
	if f.Limit == 0 {
		f.Limit = 50
	}
	predicate, args := scope(p)
	args = append([]any{f.Prefix, f.Prefix}, args...)
	args = append(args, f.Limit+1, f.Offset)
	rows, e := s.db.Query("SELECT l.label,count(*) FROM card_labels l JOIN cards c ON c.id=l.card_id WHERE substr(l.label,1,length(?))=? AND "+predicate+" GROUP BY l.label ORDER BY l.label LIMIT ? OFFSET ?", args...)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var c LabelCollection
		if e = rows.Scan(&c.Label, &c.CardCount); e != nil {
			return out, e
		}
		c.URL = collectionURL(c.Label)
		out.Collections = append(out.Collections, c)
	}
	if e = rows.Err(); e != nil {
		return out, e
	}
	if len(out.Collections) > f.Limit {
		out.Collections = out.Collections[:f.Limit]
		next := f.Offset + f.Limit
		out.NextOffset = &next
	}
	return out, nil
}

func getCollection(q cardQueryer, p Principal, label string) (LabelCollection, error) {
	if !validCollectionLabel(label) {
		return LabelCollection{}, ErrInvalid
	}
	out := LabelCollection{Label: label, URL: collectionURL(label)}
	predicate, args := scope(p)
	args = append([]any{label}, args...)
	e := q.QueryRow("SELECT count(*) FROM card_labels l JOIN cards c ON c.id=l.card_id WHERE l.label=? AND "+predicate, args...).Scan(&out.CardCount)
	if e != nil {
		return LabelCollection{}, e
	}
	if out.CardCount == 0 {
		return LabelCollection{}, ErrNotFound
	}
	return out, nil
}

func (s *Store) collectionNotes(p Principal, label string) ([]CollectionNote, error) {
	if !p.Owner {
		return nil, ErrScope
	}
	if _, e := getCollection(s.db, p, label); e != nil {
		return nil, e
	}
	rows, e := s.db.Query("SELECT revision,body,updated FROM collection_note_revisions WHERE principal=? AND label=? ORDER BY revision DESC LIMIT 20", p.ID, label)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []CollectionNote{}
	for rows.Next() {
		var n CollectionNote
		if e = rows.Scan(&n.Revision, &n.Body, &n.Updated); e != nil {
			return nil, e
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) saveCollectionNote(p Principal, label, body string, expected int64) error {
	if !p.Owner {
		return ErrScope
	}
	if expected < 0 || len(body) > 24000 {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = getCollection(tx, p, label); e != nil {
		return e
	}
	var old CollectionNote
	e = tx.QueryRow("SELECT revision,body FROM collection_note_revisions WHERE principal=? AND label=? ORDER BY revision DESC LIMIT 1", p.ID, label).Scan(&old.Revision, &old.Body)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	if old.Revision != expected {
		return ErrConflict
	}
	if old.Body == body {
		return nil
	}
	_, e = tx.Exec("INSERT INTO collection_note_revisions(principal,label,revision,body,updated) VALUES(?,?,?,?,?)", p.ID, label, expected+1, body, s.stamp())
	if e != nil {
		return e
	}
	return tx.Commit()
}

func (a *App) projects(w http.ResponseWriter, r *http.Request, s Session) {
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	x, e := a.store.ListCollections(owner, CollectionFilter{Offset: offset})
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.draw(w, r, pageData{Title: "Projects", View: "projects", CSRF: s.CSRF, Collections: x.Collections, NextOffset: x.NextOffset})
}

func (a *App) collection(w http.ResponseWriter, r *http.Request, s Session) {
	x, e := getCollection(a.store.db, owner, r.PathValue("label"))
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	notes, e := a.store.collectionNotes(owner, x.Label)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	var latest CollectionNote
	if len(notes) > 0 {
		latest = notes[0]
		notes = notes[1:]
	}
	q := r.URL.Query()
	view := q.Get("view")
	if view == "" {
		view = "all"
	}
	search := q.Get("q")
	combined, e := combineLegacySearch(search, "", strconv.Quote(x.Label))
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	f := Filter{Status: view, Search: combined, Limit: 50, Offset: offset}
	switch view {
	case "unread":
		f.Status = "all"
		f.Unread = true
	case "deferred":
		f.Status = "all"
		f.Deferred = true
	case "triage":
		f.Status = "all"
		f.TriagePending = true
	}
	page, e := a.store.List(owner, f)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.draw(w, r, pageData{Title: x.Label, View: "collection", CSRF: s.CSRF, Collection: &x, CollectionView: view, Search: search, CollectionSearch: combined, CollectionNote: latest, CollectionHistory: notes, Cards: page.Cards, NextOffset: page.NextOffset})
}

func (a *App) editCollectionNote(w http.ResponseWriter, r *http.Request, s Session) {
	revision, e := strconv.ParseInt(r.FormValue("expected_revision"), 10, 64)
	if e != nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	label := r.PathValue("label")
	if e = a.store.saveCollectionNote(owner, label, r.FormValue("body"), revision); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	http.Redirect(w, r, collectionURL(label), http.StatusSeeOther)
}
