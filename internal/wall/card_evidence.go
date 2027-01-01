package wall

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
)

// CardEvidence is an index into the canonical attachment store. A source post
// is never copied or rewritten; direct card evidence has no source post.
type CardEvidence struct {
	AttachmentRef
	PostID        int64  `json:"post_id,omitempty"`
	PostURL       string `json:"post_url,omitempty"`
	LegacyImage   bool   `json:"legacy_image,omitempty"`
	Private       bool   `json:"agent_note,omitempty"`
	Actor         string `json:"actor"`
	Author        string `json:"author"`
	DisplayAuthor string `json:"display_author,omitempty"`
	Created       int64  `json:"created_ms"`
}
type CardEvidenceFilter struct {
	ID     string `json:"id"`
	Search string `json:"search,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
}
type CardEvidencePage struct {
	Evidence       []CardEvidence `json:"evidence"`
	NextOffset     *int           `json:"next_offset,omitempty"`
	TotalCount     int            `json:"-"`
	MatchCount     int            `json:"-"`
	Offset         int            `json:"-"`
	PreviousOffset *int           `json:"-"`
}
type CardEvidenceReceipt struct {
	ID           string          `json:"id"`
	URL          string          `json:"url"`
	CardRevision int64           `json:"card_revision"`
	Attachments  []AttachmentRef `json:"attachments"`
}
type cardEvidenceArgs struct {
	ID      string `json:"id"`
	EventID string `json:"event_id"`
	Files   []struct {
		Name   string `json:"name"`
		Base64 string `json:"base64"`
	} `json:"files,omitempty"`
	UploadIDs []string `json:"upload_ids,omitempty"`
}

const evidenceJoins = " FROM attachments i LEFT JOIN posts p ON p.id=i.post_id JOIN cards c ON c.id=COALESCE(i.card_id,p.card_id) "
const evidenceColumns = "i.id,i.name,i.mime,i.size,i.legacy_image,COALESCE(i.post_id,0),COALESCE(p.private,0),COALESCE(p.actor,i.actor),COALESCE(p.author,i.author),COALESCE(p.created,i.created)"
const evidenceVisibility = "(i.card_id IS NOT NULL OR ? OR p.private=0 OR p.actor=?)"
const publicEvidence = "(i.card_id IS NOT NULL OR p.private=0)"

func cardEvidenceURL(id string) string { return "/cards/" + id + "?tab=evidence" }
func readEvidenceRows(rows *sql.Rows, cardID string) ([]CardEvidence, error) {
	defer rows.Close()
	out := []CardEvidence{}
	for rows.Next() {
		var item CardEvidence
		if e := rows.Scan(&item.ID, &item.Name, &item.MIME, &item.Size, &item.LegacyImage, &item.PostID, &item.Private, &item.Actor, &item.Author, &item.Created); e != nil {
			return nil, e
		}
		item.URL = "/attachments/" + item.ID
		if item.LegacyImage {
			item.URL = "/images/" + item.ID
		}
		if item.PostID != 0 {
			item.PostURL = postURL(cardID, item.PostID)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// countCardEvidence uses exactly the same access and note-visibility predicate
// as the file index. It does not inspect or copy attachment contents.
func (s *Store) countCardEvidence(p Principal, id string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.get(p, id); err != nil {
		return 0, err
	}
	predicate, args := evidencePredicate(p, id)
	var count int
	err := s.db.QueryRow("SELECT COUNT(*)"+evidenceJoins+"WHERE "+predicate, args...).Scan(&count)
	return count, err
}

func evidencePredicate(p Principal, id string) (string, []any) {
	predicate, args := scope(p)
	return "c.id=? AND " + evidenceVisibility + " AND " + predicate, append([]any{id, p.Owner, p.ID}, args...)
}

func (s *Store) ListCardEvidence(p Principal, f CardEvidenceFilter) (CardEvidencePage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listCardEvidenceLocked(p, f)
}
func (s *Store) listCardEvidenceLocked(p Principal, f CardEvidenceFilter) (CardEvidencePage, error) {
	out := CardEvidencePage{Evidence: []CardEvidence{}}
	if f.Limit < 0 || f.Limit > 100 || f.Offset < 0 || f.Offset > 100000 || len(f.Search) > 512 {
		return out, ErrInvalid
	}
	if f.Limit == 0 {
		f.Limit = 50
	}
	if _, e := s.get(p, f.ID); e != nil {
		return out, e
	}
	predicate, args := evidencePredicate(p, f.ID)
	if e := s.db.QueryRow("SELECT COUNT(*)"+evidenceJoins+"WHERE "+predicate, args...).Scan(&out.TotalCount); e != nil {
		return out, e
	}
	out.MatchCount = out.TotalCount
	out.Offset = f.Offset
	if f.Offset > 0 {
		previous := max(0, f.Offset-f.Limit)
		out.PreviousOffset = &previous
	}
	q := "SELECT " + evidenceColumns + evidenceJoins + "WHERE " + predicate
	if f.Search != "" {
		q += " AND (instr(lower(i.name),lower(?))>0 OR instr(lower(i.mime),lower(?))>0)"
		args = append(args, f.Search, f.Search)
		if e := s.db.QueryRow("SELECT COUNT(*)"+evidenceJoins+"WHERE "+predicate+" AND (instr(lower(i.name),lower(?))>0 OR instr(lower(i.mime),lower(?))>0)", args...).Scan(&out.MatchCount); e != nil {
			return out, e
		}
	}
	args = append(args, f.Limit+1, f.Offset)
	rows, e := s.db.Query(q+" ORDER BY COALESCE(p.created,i.created) DESC,i.id LIMIT ? OFFSET ?", args...)
	if e != nil {
		return out, e
	}
	out.Evidence, e = readEvidenceRows(rows, f.ID)
	if e != nil {
		return out, e
	}
	if len(out.Evidence) > f.Limit {
		out.Evidence = out.Evidence[:f.Limit]
		next := f.Offset + f.Limit
		out.NextOffset = &next
	}
	for i := range out.Evidence {
		item := &out.Evidence[i]
		item.DisplayAuthor, e = canonicalAgentLabel(s.db, item.Actor, item.Author)
		if e != nil {
			return out, e
		}
	}
	return out, nil
}

// Shared reference Markdown may embed direct and public comment attachments
// only. A visible private agent note never becomes shared by reference lookup.
// Keep filenames scoped to this card and use the existing Markdown renderer's
// duplicate-name refusal. Read metadata only, no file bytes or network calls.
func (s *Store) referenceEvidence(p Principal, id, body string) (Post, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Post{Body: body}
	if _, e := s.get(p, id); e != nil {
		return out, e
	}
	predicate, args := scope(p)
	args = append([]any{id}, args...)
	rows, e := s.db.Query("SELECT "+evidenceColumns+evidenceJoins+"WHERE c.id=? AND "+publicEvidence+" AND "+predicate+" ORDER BY i.id", args...)
	if e != nil {
		return out, e
	}
	items, e := readEvidenceRows(rows, id)
	if e != nil {
		return out, e
	}
	for _, item := range items {
		if item.LegacyImage {
			out.Images = append(out.Images, ImageRef{ID: item.ID, Name: item.Name, MIME: item.MIME, URL: item.URL})
		} else {
			out.Attachments = append(out.Attachments, item.AttachmentRef)
		}
	}
	return out, nil
}

func (s *Store) AddCardEvidence(p Principal, id, eventID string, files []FileInput, uploadIDs []string, limits AttachmentLimits) (CardEvidenceReceipt, error) {
	return s.addCardEvidence(p, p, id, eventID, files, uploadIDs, limits)
}
func (s *Store) addCardEvidence(p, stagePrincipal Principal, id, eventID string, files []FileInput, uploadIDs []string, limits AttachmentLimits) (CardEvidenceReceipt, error) {
	var out CardEvidenceReceipt
	if eventID == "" || len(files)+len(uploadIDs) == 0 || limits.exceedsCount(len(files)+len(uploadIDs)) || len(files) > 0 && len(uploadIDs) > 0 {
		return out, ErrInvalid
	}
	var total int64
	for _, f := range files {
		if _, e := attachmentName(f.Name); e != nil || f.Reader == nil || f.Size <= 0 || f.Size > limits.MaxFileBytes || f.Size > limits.remaining(total) {
			return out, ErrInvalid
		}
		total += f.Size
	}
	digest, e := mutationDigest(eventID, struct {
		Files     []FileInput
		UploadIDs []string
	}{files, uploadIDs})
	if e != nil {
		return out, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	card, e := getCard(tx, p, id)
	if e != nil {
		return out, e
	}
	if e = requireWrite(tx, p); e != nil {
		return out, e
	}
	if found, err := lookupMutation(tx, p, id, "card_evidence", eventID, digest, &out); found || err != nil {
		return out, err
	}
	staged, stagedBytes, e := selectStaged(tx, stagePrincipal, id, uploadIDs, limits, s.stamp(), total)
	if e != nil {
		return out, e
	}
	release, e := s.reserveAttachmentDisk(stagedBytes-total, 0)
	if e != nil {
		return out, e
	}
	defer release()
	now := s.stamp()
	target := attachmentTarget{cardID: id, actor: p.ID, author: p.Name, created: now}
	out = CardEvidenceReceipt{ID: id, URL: cardEvidenceURL(id), CardRevision: card.Revision + 1, Attachments: []AttachmentRef{}}
	if len(files) > 0 {
		buf := make([]byte, attachmentChunkBytes)
		for _, file := range files {
			ref, e := insertTargetAttachmentReader(tx, target, file.Name, file.Size, file.Reader, buf)
			if e != nil {
				return CardEvidenceReceipt{}, e
			}
			out.Attachments = append(out.Attachments, ref)
		}
	}
	for _, v := range staged {
		ref, e := insertStagedTargetAttachment(tx, stagePrincipal, id, target, v, now)
		if e != nil {
			return CardEvidenceReceipt{}, e
		}
		out.Attachments = append(out.Attachments, ref)
	}
	res, e := tx.Exec("UPDATE cards SET updated=?,revision=revision+1 WHERE id=? AND revision=?", now, id, card.Revision)
	if e != nil {
		return out, e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return out, e
	}
	if n != 1 {
		return out, ErrConflict
	}
	if e = recordChange(tx, id, "card_updated", 0, "", ""); e != nil {
		return out, e
	}
	if e = recordMutation(tx, p, id, "card_evidence", eventID, digest, out); e != nil {
		return out, e
	}
	return out, tx.Commit()
}

// Multipart uploads are already bounded and spooled by actionBounded; digest
// the existing stream then rewind it. Do not create a second complete copy.
func multipartEvidenceFiles(headers []*multipart.FileHeader, limits AttachmentLimits) ([]FileInput, func(), error) {
	if e := validateAttachmentFiles(headers, limits); e != nil {
		return nil, func() {}, e
	}
	var opened []multipart.File
	cleanup := func() {
		for _, f := range opened {
			f.Close()
		}
	}
	files := make([]FileInput, 0, len(headers))
	for _, header := range headers {
		name, e := attachmentName(header.Filename)
		if e != nil {
			cleanup()
			return nil, func() {}, e
		}
		f, e := header.Open()
		if e != nil {
			cleanup()
			return nil, func() {}, e
		}
		opened = append(opened, f)
		h := sha256.New()
		n, e := io.Copy(h, io.LimitReader(f, header.Size+1))
		if e != nil || n != header.Size {
			cleanup()
			return nil, func() {}, ErrInvalid
		}
		if _, e = f.Seek(0, io.SeekStart); e != nil {
			cleanup()
			return nil, func() {}, e
		}
		files = append(files, FileInput{Name: name, Size: n, SHA256: hex.EncodeToString(h.Sum(nil)), Reader: f})
	}
	return files, cleanup, nil
}
func (a *App) uploadCardEvidence(w http.ResponseWriter, r *http.Request, s Session) {
	ids := r.PostForm["upload_id"]
	if len(r.PostForm["event_id"]) != 1 || (r.MultipartForm == nil && len(ids) == 0) {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	var out CardEvidenceReceipt
	var e error
	if len(ids) > 0 {
		if r.MultipartForm != nil && len(r.MultipartForm.File["attachment"]) > 0 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		out, e = a.store.addCardEvidence(owner, browserUploadPrincipal(s), r.PathValue("id"), r.PostForm.Get("event_id"), nil, ids, a.cfg.Attachments)
	} else {
		files, cleanup, err := multipartEvidenceFiles(r.MultipartForm.File["attachment"], a.cfg.Attachments)
		defer cleanup()
		if err != nil {
			if errors.Is(err, errAttachmentLimit) {
				a.browserError(w, r, http.StatusRequestEntityTooLarge, a.cfg.Attachments.Description())
				return
			}
			a.browserFail(w, r, err)
			return
		}
		out, e = a.store.AddCardEvidence(owner, r.PathValue("id"), r.PostForm.Get("event_id"), files, nil, a.cfg.Attachments)
	}
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(out.ID)
	dest := out.URL
	if o, e := parseQueueOrigin(r.PostForm.Get("origin")); e == nil && o.ID == out.ID {
		dest = originURL(dest, o.token())
	}
	if len(ids) > 0 && r.Header.Get("X-Wall-Staged") == "1" {
		w.Header().Set("X-Wall-Staged-Location", dest)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}
func (a *App) addCardEvidenceMCP(_ context.Context, p Principal, v cardEvidenceArgs) (CardEvidenceReceipt, error) {
	var out CardEvidenceReceipt
	// Check access before decoding potentially large input and again within
	// the final transaction. Staging already checks scope on every chunk.
	a.store.mu.Lock()
	_, e := a.store.get(p, v.ID)
	if e == nil {
		e = a.store.requireWrite(p)
	}
	a.store.mu.Unlock()
	if e != nil {
		return out, e
	}
	limits := mcpDirectLimits(a.cfg.Attachments)
	if v.EventID == "" || limits.exceedsCount(len(v.Files)+len(v.UploadIDs)) || len(v.Files) > 0 && len(v.UploadIDs) > 0 {
		return out, ErrInvalid
	}
	var estimate int64
	for _, input := range v.Files {
		estimate += int64(base64.StdEncoding.DecodedLen(len(input.Base64)))
	}
	reserve, e := a.store.reserveAttachmentDisk(estimate, estimate)
	if e != nil {
		return out, e
	}
	defer reserve()
	var files []FileInput
	var total int64
	for _, input := range v.Files {
		file, cleanup, e := spoolMCPFile(input.Name, input.Base64, min(limits.MaxFileBytes, limits.remaining(total)))
		if e != nil {
			return out, e
		}
		defer cleanup()
		files = append(files, file)
		total += file.Size
	}
	if len(v.UploadIDs) > 0 {
		limits = a.cfg.Attachments
	}
	out, e = a.store.AddCardEvidence(p, v.ID, v.EventID, files, v.UploadIDs, limits)
	if e == nil {
		out.URL = a.cfg.BaseURL + out.URL
		for i := range out.Attachments {
			out.Attachments[i].URL = a.cfg.BaseURL + out.Attachments[i].URL
		}
		a.changed(v.ID)
	}
	return out, e
}

func (p pageData) EvidenceNextURL() string {
	if p.EvidencePage.NextOffset == nil {
		return ""
	}
	return p.OriginURL(fmt.Sprintf("/cards/%s?tab=evidence&evidence_offset=%d&evidence_q=%s", p.Card.ID, *p.EvidencePage.NextOffset, url.QueryEscape(p.EvidenceSearch)))
}

func (p pageData) EvidencePreviousURL() string {
	if p.EvidencePage.PreviousOffset == nil {
		return ""
	}
	return p.OriginURL(fmt.Sprintf("/cards/%s?tab=evidence&evidence_offset=%d&evidence_q=%s", p.Card.ID, *p.EvidencePage.PreviousOffset, url.QueryEscape(p.EvidenceSearch)))
}
func (p CardEvidencePage) First() int {
	if len(p.Evidence) == 0 {
		return 0
	}
	return p.Offset + 1
}
func (p CardEvidencePage) Last() int {
	if len(p.Evidence) == 0 {
		return 0
	}
	return p.Offset + len(p.Evidence)
}
