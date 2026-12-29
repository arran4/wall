package wall

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type LabelCollection struct {
	Label     string `json:"label"`
	URL       string `json:"url"`
	CardCount int    `json:"card_count"`
}
type CollectionFilter struct {
	Prefix string `json:"prefix,omitempty"`
	Search string `json:"search,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
}
type CollectionPage struct {
	Collections []LabelCollection `json:"collections"`
	NextOffset  *int              `json:"next_offset,omitempty"`
}
type CollectionNote struct {
	Revision       int64  `json:"revision"`
	Body           string `json:"body"`
	Updated        int64  `json:"updated_ms"`
	Author         string `json:"author"`
	ShareTag       string `json:"share_tag,omitempty"`
	SourceURL      string `json:"source_url,omitempty"`
	SourceRevision string `json:"source_revision,omitempty"`
}
type CollectionNoteInput struct {
	Label            string `json:"label"`
	Body             string `json:"body"`
	ExpectedRevision int64  `json:"expected_revision"`
	EventID          string `json:"event_id"`
}
type CollectionNoteReceipt struct {
	Label    string `json:"label"`
	URL      string `json:"url"`
	Revision int64  `json:"revision"`
}

func validCollectionLabel(label string) bool {
	return tagRE.MatchString(label) && !strings.HasPrefix(label, "defer:")
}
func collectionPathLabel(u *url.URL) (string, bool) {
	label, ok := strings.CutPrefix(u.Path, "/collections/")
	return label, ok && validCollectionLabel(label) && u.EscapedPath() == collectionURL(label)
}
func queueReturnPath(u *url.URL) bool {
	if u.Path == "/" && u.RawPath == "" {
		return true
	}
	_, ok := collectionPathLabel(u)
	if ok {
		return true
	}
	_, ok = groupPathID(u)
	return ok
}
func collectionURL(label string) string {
	return "/collections/" + url.PathEscape(label)
}

func (s *Store) ListCollections(p Principal, f CollectionFilter) (CollectionPage, error) {
	return s.listCollections(p, f, false)
}
func (s *Store) listCollections(p Principal, f CollectionFilter, allLabels bool) (CollectionPage, error) {
	out := CollectionPage{Collections: []LabelCollection{}}
	if f.Prefix == "" && !allLabels {
		f.Prefix = "project:"
	}
	if (f.Prefix != "" && !validCollectionLabel(f.Prefix)) || len(f.Search) > 512 || f.Offset < 0 || f.Offset > 100000 || f.Limit < 0 || f.Limit > 100 {
		return out, ErrInvalid
	}
	if f.Limit == 0 {
		f.Limit = 50
	}
	scopeSQL, args := scope(p)
	args = append(args, p.Owner, owner.ID, f.Prefix, f.Prefix)
	predicate := "substr(l.label,1,length(?))=?"
	if f.Search != "" {
		// Only current authorized note text participates, never a historical private draft.
		predicate += ` AND (instr(lower(l.label),lower(?))>0 OR EXISTS(SELECT 1 FROM collection_note_revisions n
            WHERE n.principal=? AND n.label=l.label AND n.revision=(SELECT MAX(n2.revision) FROM collection_note_revisions n2 WHERE n2.principal=n.principal AND n2.label=n.label)
            AND (? OR EXISTS(SELECT 1 FROM agent_tags t JOIN agents g ON g.id=t.agent_id WHERE t.tag=n.share_tag AND t.agent_id=? AND g.revoked=0))
            AND (instr(lower(n.body),lower(?))>0 OR instr(lower(n.source_url),lower(?))>0)))`
		args = append(args, f.Search, owner.ID, p.Owner, p.ID, f.Search, f.Search)
	}
	args = append(args, f.Limit+1, f.Offset)
	rows, e := s.db.Query(`WITH visible AS (SELECT l.label,count(*) AS card_count FROM card_labels l JOIN cards c ON c.id=l.card_id WHERE `+scopeSQL+` GROUP BY l.label),
		entries AS (SELECT label,card_count FROM visible UNION ALL SELECT n.label,0 FROM collection_note_revisions n WHERE ? AND n.principal=? AND NOT EXISTS(SELECT 1 FROM visible v WHERE v.label=n.label) GROUP BY n.label)
		SELECT l.label,l.card_count FROM entries l WHERE `+predicate+" ORDER BY l.label LIMIT ? OFFSET ?", args...)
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
	if out.CardCount == 0 && !p.Owner {
		return LabelCollection{}, ErrNotFound
	}
	return out, nil
}

const collectionNoteCols = "revision,body,updated,author,share_tag,source_url,source_revision"

func latestCollectionNote(q cardQueryer, label string) (CollectionNote, error) {
	var n CollectionNote
	e := q.QueryRow("SELECT "+collectionNoteCols+" FROM collection_note_revisions WHERE principal=? AND label=? ORDER BY revision DESC LIMIT 1", owner.ID, label).Scan(&n.Revision, &n.Body, &n.Updated, &n.Author, &n.ShareTag, &n.SourceURL, &n.SourceRevision)
	if errors.Is(e, sql.ErrNoRows) {
		return n, nil
	}
	return n, e
}
func checkCollectionNoteScope(q cardQueryer, p Principal, label string, n CollectionNote, write bool) error {
	if p.Owner {
		return nil
	}
	if n.ShareTag == "" {
		return ErrScope
	}
	if _, e := getCollection(q, p, label); e != nil {
		return e
	}
	var allowed bool
	e := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM agent_tags t JOIN agents a ON a.id=t.agent_id LEFT JOIN oauth_grants g ON g.id=a.id
        WHERE a.id=? AND a.revoked=0 AND t.tag=? AND (?=0 OR COALESCE(g.scope=?,a.can_write)))`, p.ID, n.ShareTag, write, oauthScope).Scan(&allowed)
	if e != nil {
		return e
	}
	if !allowed {
		return ErrScope
	}
	return nil
}

func (s *Store) collectionNotes(p Principal, label string) ([]CollectionNote, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e := getCollection(s.db, p, label); e != nil {
		return nil, e
	}
	latest, e := latestCollectionNote(s.db, label)
	if e != nil {
		return nil, e
	}
	if !p.Owner {
		if e = checkCollectionNoteScope(s.db, p, label, latest, false); e != nil {
			return nil, e
		}
		// Sharing a current revision does not disclose an earlier private draft.
		latest.ShareTag = ""
		if latest.Author != owner.ID && latest.Author != p.ID {
			latest.Author = "agent"
		}
		return []CollectionNote{latest}, nil
	}
	rows, e := s.db.Query("SELECT "+collectionNoteCols+" FROM collection_note_revisions WHERE principal=? AND label=? ORDER BY revision DESC LIMIT 20", owner.ID, label)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []CollectionNote{}
	for rows.Next() {
		var n CollectionNote
		if e = rows.Scan(&n.Revision, &n.Body, &n.Updated, &n.Author, &n.ShareTag, &n.SourceURL, &n.SourceRevision); e != nil {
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
	_, e := s.updateCollectionNote(p, CollectionNoteInput{Label: label, Body: body, ExpectedRevision: expected}, "", "", "")
	return e
}
func (s *Store) updateCollectionNote(p Principal, in CollectionNoteInput, shareTag, sourceURL, sourceRevision string) (CollectionNoteReceipt, error) {
	var result CollectionNoteReceipt
	if in.ExpectedRevision < 0 || len(in.Body) > 24000 || len(in.EventID) > 128 || (!p.Owner && in.EventID == "") {
		return result, ErrInvalid
	}
	if p.Owner && (shareTag != "" && !validCollectionLabel(shareTag) || sourceURL != "" && !linkValid(sourceURL) || len(sourceRevision) > 200) {
		return result, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	if _, e = getCollection(tx, p, in.Label); e != nil {
		return result, e
	}
	old, e := latestCollectionNote(tx, in.Label)
	if e != nil {
		return result, e
	}
	if e = checkCollectionNoteScope(tx, p, in.Label, old, true); e != nil {
		return result, e
	}
	if !p.Owner {
		shareTag, sourceURL, sourceRevision = old.ShareTag, old.SourceURL, old.SourceRevision
	}
	if p.Owner && shareTag != "" {
		var known bool
		if e = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM tags WHERE tag=? UNION ALL SELECT 1 FROM agent_tags WHERE tag=?)", shareTag, shareTag).Scan(&known); e != nil {
			return result, e
		}
		if !known {
			return result, ErrInvalid
		}
	}
	encoded, _ := json.Marshal(in)
	digest := hash(string(encoded))
	result = CollectionNoteReceipt{Label: in.Label, URL: collectionURL(in.Label)}
	if in.EventID != "" {
		var priorDigest, priorLabel string
		e = tx.QueryRow("SELECT revision,event_digest,label FROM collection_note_revisions WHERE author=? AND event_id=?", p.ID, in.EventID).Scan(&result.Revision, &priorDigest, &priorLabel)
		if e == nil {
			if digest != priorDigest || priorLabel != in.Label {
				return CollectionNoteReceipt{}, ErrConflict
			}
			return result, nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return result, e
		}
	}
	if old.Revision != in.ExpectedRevision {
		return result, ErrConflict
	}
	if old.Body == in.Body && old.ShareTag == shareTag && old.SourceURL == sourceURL && old.SourceRevision == sourceRevision && in.EventID == "" {
		result.Revision = old.Revision
		return result, nil
	}
	result.Revision = old.Revision + 1
	_, e = tx.Exec("INSERT INTO collection_note_revisions(principal,label,revision,body,updated,author,share_tag,source_url,source_revision,event_id,event_digest) VALUES(?,?,?,?,?,?,?,?,?,?,?)", owner.ID, in.Label, result.Revision, in.Body, s.stamp(), p.ID, shareTag, sourceURL, sourceRevision, in.EventID, digest)
	if e != nil {
		return result, e
	}
	return result, tx.Commit()
}

func (a *App) projects(w http.ResponseWriter, r *http.Request, s Session) {
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	x, e := a.store.ListCollections(owner, CollectionFilter{Offset: offset, Search: r.URL.Query().Get("q")})
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.draw(w, r, pageData{Title: "Groups · Project labels", View: "projects", CSRF: s.CSRF, Collections: x.Collections, NextOffset: x.NextOffset, Search: r.URL.Query().Get("q")})
}

func (a *App) collection(w http.ResponseWriter, r *http.Request, s Session) {
	label, ok := collectionPathLabel(r.URL)
	if !ok {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	x, e := getCollection(a.store.db, owner, label)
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
	search, e := queueViewSearch(view, q.Get("q"))
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	if action := q.Get("add"); action != "" {
		if action != "include" && action != "exclude" {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		search, e = a.store.addQueryOperand(search, q.Get("field"), q.Get("value"), action == "exclude")
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
		http.Redirect(w, r, x.URL+"?"+(url.Values{"q": {search}}).Encode(), http.StatusSeeOther)
		return
	}
	combined, e := addCardSearchTerm(search, "label", x.Label, false)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	f := Filter{Status: "all", Search: combined, Limit: 50, Offset: offset}
	page, e := a.store.List(owner, f)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	labelCatalog, e := a.store.tagCatalog(owner, true)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	shortcuts, e := a.store.groupShortcuts(owner)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	buttons := queueButtons(shortcuts, "all", search, "", "")
	for i := range buttons {
		buttons[i].URL = x.URL + strings.TrimPrefix(buttons[i].URL, "/")
	}
	choices, e := a.store.assignmentChoices()
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	accessCatalog, e := a.store.tagCatalog(owner, false)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	agentButtons, e := a.agentQueueButtons(search, x.URL)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	if e = a.store.countQueueButtons(owner, buttons, x.Label); e == nil {
		e = a.store.countQueueButtons(owner, agentButtons, x.Label)
	}
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	blockers, e := a.store.queueBlockers(owner, page.Cards)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.draw(w, r, pageData{Title: x.Label, AgentQueues: agentButtons, View: "collection", CSRF: s.CSRF, Collection: &x, CollectionView: view, Search: search, CollectionSearch: combined, CollectionNote: latest, CollectionHistory: notes, Cards: page.Cards, NextOffset: page.NextOffset, QueueReadThrough: page.ReadThrough, QueueOffset: offset, LabelCatalog: labelCatalog, AccessTagCatalog: accessCatalog, QueueButtons: buttons, QueueBlockers: blockers, AssignmentChoices: choices})
}

func (a *App) editCollectionNote(w http.ResponseWriter, r *http.Request, s Session) {
	revision, e := strconv.ParseInt(r.FormValue("expected_revision"), 10, 64)
	if e != nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	label := r.PathValue("label")
	if _, e = a.store.updateCollectionNote(owner, CollectionNoteInput{Label: label, Body: r.FormValue("body"), ExpectedRevision: revision}, r.FormValue("share_tag"), r.FormValue("source_url"), r.FormValue("source_revision")); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	dest := collectionURL(label)
	if raw := r.FormValue("return_to"); raw != "" {
		parsed, e := url.ParseRequestURI(loginDestination(raw))
		if e == nil {
			if l, ok := collectionPathLabel(parsed); ok && l == label {
				dest = parsed.RequestURI()
			}
		}
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}
