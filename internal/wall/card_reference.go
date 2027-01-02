package wall

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/arran4/wall/internal/db/sqlc"
)

const maxCardDescription = 500
const maxCardReferenceBody = 24000

// CardReference is a snapshot of the short and Long Card Descriptions, not a comment.
// Revision zero denotes an empty reference on a newly created or migrated card.
type CardReference struct {
	Revision      int64  `json:"revision"`
	Description   string `json:"description"`
	Body          string `json:"body"`
	Updated       int64  `json:"updated_ms"`
	Actor         string `json:"actor,omitempty"`
	Author        string `json:"author,omitempty"`
	DisplayAuthor string `json:"display_author,omitempty"`
}
type CardReferenceInput struct {
	ID               string  `json:"id"`
	ExpectedRevision *int64  `json:"expected_revision"`
	EventID          string  `json:"event_id,omitempty"`
	Description      *string `json:"description,omitempty"`
	Body             *string `json:"body,omitempty"`
}
type CardReferenceReceipt struct {
	ID           string `json:"id"`
	Revision     int64  `json:"revision"`
	CardRevision int64  `json:"card_revision"`
	URL          string `json:"url"`
}
type CardReferenceHistoryFilter struct {
	ID             string `json:"id"`
	BeforeRevision int64  `json:"before_revision,omitempty"`
	Limit          int    `json:"limit,omitempty"`
}
type CardReferenceHistory struct {
	Revisions          []CardReference `json:"revisions"`
	NextBeforeRevision int64           `json:"next_before_revision,omitempty"`
}

func cardReferenceURL(id string) string { return "/cards/" + id + "?tab=reference" }

func latestCardReference(q *sqlc.Queries, id string) (CardReference, error) {
	row, e := q.GetCardReference(context.Background(), id)
	if errors.Is(e, sql.ErrNoRows) {
		return CardReference{}, nil
	}
	return CardReference{Revision: row.Revision, Description: row.Description, Body: row.Body, Updated: row.Updated, Actor: row.Actor, Author: row.Author}, e
}

// ReferenceHistory deliberately uses the card's current scope, just like its
// public discussion. Revisions are shared, never collection-private drafts.
func (s *Store) ReferenceHistory(p Principal, f CardReferenceHistoryFilter) (CardReferenceHistory, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := CardReferenceHistory{Revisions: []CardReference{}}
	if f.BeforeRevision < 0 || f.Limit < 0 || f.Limit > 50 {
		return out, ErrInvalid
	}
	if f.Limit == 0 {
		f.Limit = 20
	}
	if _, e := s.get(p, f.ID); e != nil {
		return out, e
	}
	rows, e := s.queries.ListCardReferenceRevisions(context.Background(), sqlc.ListCardReferenceRevisionsParams{CardID: f.ID, BeforeRevision: f.BeforeRevision, PageSize: int64(f.Limit + 1)})
	if e != nil {
		return out, e
	}
	for _, row := range rows {
		display, e := canonicalAgentLabel(s.db, row.Actor, row.Author)
		if e != nil {
			return out, e
		}
		out.Revisions = append(out.Revisions, CardReference{Revision: row.Revision, Description: row.Description, Body: row.Body, Updated: row.Updated, Actor: row.Actor, Author: row.Author, DisplayAuthor: display})
	}
	if len(out.Revisions) > f.Limit {
		out.Revisions = out.Revisions[:f.Limit]
		out.NextBeforeRevision = out.Revisions[len(out.Revisions)-1].Revision
	}
	return out, nil
}

func (s *Store) UpdateCardReference(p Principal, in CardReferenceInput) (CardReferenceReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return CardReferenceReceipt{}, err
	}
	defer tx.Rollback()
	out, err := s.updateCardReferenceTx(tx, p, in)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s *Store) updateCardReferenceTx(tx *sql.Tx, p Principal, in CardReferenceInput) (CardReferenceReceipt, error) {
	var out CardReferenceReceipt
	if in.ExpectedRevision == nil || *in.ExpectedRevision < 0 || in.Description == nil && in.Body == nil || !p.Owner && in.EventID == "" {
		return out, ErrInvalid
	}
	if in.Description != nil {
		desc := strings.TrimSpace(*in.Description)
		if !utf8.ValidString(desc) || utf8.RuneCountInString(desc) > maxCardDescription || strings.IndexFunc(desc, unicode.IsControl) >= 0 {
			return out, ErrInvalid
		}
	}
	if in.Body != nil && (len(*in.Body) > maxCardReferenceBody || !utf8.ValidString(*in.Body) || strings.ContainsRune(*in.Body, 0)) {
		return out, ErrInvalid
	}
	digest, e := mutationDigest(in.EventID, in)
	if e != nil {
		return out, e
	}
	card, e := getCard(tx, p, in.ID)
	if e != nil {
		return out, e
	}
	if e = requireWrite(tx, p); e != nil {
		return out, e
	}
	if found, err := lookupMutation(tx, p, in.ID, "card_reference", in.EventID, digest, &out); found || err != nil {
		return out, err
	}
	q := s.queries.WithTx(tx)
	old, e := latestCardReference(q, in.ID)
	if e != nil {
		return out, e
	}
	if old.Revision != *in.ExpectedRevision {
		return out, fmt.Errorf("%w: reference revision changed; refresh the card reference", ErrConflict)
	}
	updated := old
	if in.Description != nil {
		updated.Description = strings.TrimSpace(*in.Description)
	}
	if in.Body != nil {
		updated.Body = *in.Body
	}
	out = CardReferenceReceipt{ID: in.ID, Revision: old.Revision, CardRevision: card.Revision, URL: cardReferenceURL(in.ID)}
	if updated.Description != old.Description || updated.Body != old.Body {
		updated.Revision++
		updated.Updated = s.stamp()
		updated.Actor = p.ID
		updated.Author = p.Name
		if e = q.InsertCardReference(context.Background(), sqlc.InsertCardReferenceParams{CardID: in.ID, Revision: updated.Revision, Description: updated.Description, Body: updated.Body, Updated: updated.Updated, Actor: updated.Actor, Author: updated.Author}); e != nil {
			return out, e
		}
		// The reference has independent optimistic revision checking. Advance
		// the normal card revision/timestamp for sync and ordinary editors,
		// without touching workflow, post read/done, relations or assignment.
		res, err := tx.Exec("UPDATE cards SET updated=?,revision=revision+1 WHERE id=? AND revision=?", updated.Updated, in.ID, card.Revision)
		if err != nil {
			return out, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return out, err
		}
		if n != 1 {
			return out, ErrConflict
		}
		if e = recordChange(tx, in.ID, "card_updated", 0, "", ""); e != nil {
			return out, e
		}
		out.Revision = updated.Revision
		out.CardRevision++
	}
	if e = recordMutation(tx, p, in.ID, "card_reference", in.EventID, digest, out); e != nil {
		return out, e
	}
	return out, nil
}

func (a *App) saveCardReference(w http.ResponseWriter, r *http.Request, s Session) {
	for _, key := range []string{"expected_revision", "description", "body", "event_id", "description_view", "description_after"} {
		if len(r.PostForm[key]) > 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	// Only this browser editor can request a return to the same comments page.
	// Keep the API receipt and existing /reference URL stable.
	view := r.PostForm.Get("description_view")
	after := int64(0)
	if view != "" && view != "discussion" {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if raw := r.PostForm.Get("description_after"); raw != "" {
		var err error
		after, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || after < 0 || view != "discussion" {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	rev, e := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
	if e != nil || rev < 0 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	in := CardReferenceInput{ID: r.PathValue("id"), ExpectedRevision: &rev, EventID: r.PostForm.Get("event_id")}
	if r.PostForm.Has("description") {
		v := r.PostForm.Get("description")
		in.Description = &v
	}
	if r.PostForm.Has("body") {
		v := r.PostForm.Get("body")
		in.Body = &v
	}
	var files []FileInput
	if r.MultipartForm != nil && len(r.MultipartForm.File["attachment"]) > 0 {
		var cleanup func()
		files, cleanup, e = multipartEvidenceFiles(r.MultipartForm.File["attachment"], a.cfg.Attachments)
		defer cleanup()
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
	}
	ids := r.PostForm["upload_id"]
	var out CardReferenceReceipt
	if len(files)+len(ids) > 0 {
		out, e = a.store.updateNoteWithFiles(owner, browserUploadPrincipal(s), in, files, ids, a.cfg.Attachments)
	} else {
		if in.Body != nil && strings.Contains(*in.Body, "](new-attachment:") {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		out, e = a.store.UpdateCardReference(owner, in)
	}
	if errors.Is(e, ErrConflict) {
		a.browserError(w, r, http.StatusConflict, "The Long Card Description revision changed. Refresh and reconcile your unsaved changes before saving.")
		return
	}
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	if r.PostForm.Get("return_to") != "" && in.Body == nil && len(files)+len(ids) == 0 {
		browserCardMutationResponse(w, r, Card{ID: out.ID, Revision: out.CardRevision})
		return
	}
	destination := out.URL
	if view == "discussion" {
		destination = "/cards/" + out.ID
		if after > 0 {
			destination += "?after=" + strconv.FormatInt(after, 10)
		}
	}
	if o, e := parseQueueOrigin(r.PostForm.Get("origin")); e == nil && o.ID == out.ID {
		destination = originURL(destination, o.token())
	}
	if len(ids) > 0 && r.Header.Get("X-Wall-Staged") == "1" {
		w.Header().Set("X-Wall-Staged-Location", destination)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, destination, http.StatusSeeOther)
}
