package wall

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/arran4/wall/internal/db/sqlc"
)

const attachmentChunkBytes = 1 << 20
const maxBrowserAttachmentRequestBytes int64 = 768 << 20

var errAttachmentLimit = errors.New("attachment limit exceeded")

type AttachmentLimits struct {
	MaxFileBytes, MaxTotalBytes int64
	MaxStagedBytes              int64
	BrowserTransferLimit        int64
	MaxFiles                    int
	MaxStagedUploads            int
	Timeout                     time.Duration
}

func DefaultAttachmentLimits() AttachmentLimits {
	return AttachmentLimits{MaxFileBytes: 256 << 20, MaxStagedBytes: 4 << 30, BrowserTransferLimit: maxBrowserAttachmentRequestBytes, MaxStagedUploads: maxStagedUploads, Timeout: 5 * time.Minute}
}

func (l AttachmentLimits) normalized() (AttachmentLimits, error) {
	d := DefaultAttachmentLimits()
	if l.MaxFileBytes == 0 {
		l.MaxFileBytes = d.MaxFileBytes
	}
	if l.MaxStagedBytes == 0 {
		l.MaxStagedBytes = d.MaxStagedBytes
	}
	if l.BrowserTransferLimit == 0 {
		l.BrowserTransferLimit = d.BrowserTransferLimit
	}
	if l.MaxStagedUploads == 0 {
		l.MaxStagedUploads = d.MaxStagedUploads
	}
	if l.Timeout == 0 {
		l.Timeout = d.Timeout
	}
	if l.MaxFileBytes < 1 || l.MaxFileBytes > 512<<20 || l.MaxTotalBytes < 0 || (l.MaxTotalBytes > 0 && l.MaxFileBytes > l.MaxTotalBytes) || l.MaxFiles < 0 || l.MaxStagedBytes < l.MaxFileBytes || l.BrowserTransferLimit < 1 || l.BrowserTransferLimit > maxBrowserAttachmentRequestBytes || l.MaxStagedUploads < 1 || l.MaxStagedUploads > 10000 || l.Timeout < time.Second || l.Timeout > time.Hour {
		return l, fmt.Errorf("invalid attachment limits: file 1 byte–512 MiB, optional total >= file (zero disables), optional nonnegative count (zero disables), staging >= file and 1–10000 active reservations, browser transfer 1 byte–768 MiB, timeout 1s–1h")
	}
	return l, nil
}
func (l AttachmentLimits) Description() string {
	size := func(n int64) string {
		if n%(1<<20) == 0 {
			return fmt.Sprintf("%d MiB", n>>20)
		}
		return fmt.Sprintf("%d bytes", n)
	}
	parts := []string{size(l.MaxFileBytes) + " per file"}
	if l.MaxTotalBytes > 0 {
		parts = append(parts, size(l.MaxTotalBytes)+" total")
	}
	if l.MaxFiles > 0 {
		parts = append(parts, fmt.Sprintf("up to %d files", l.MaxFiles))
	}
	if l.MaxTotalBytes == 0 || l.MaxTotalBytes > l.browserLimits().MaxTotalBytes {
		parts = append(parts, size(l.browserLimits().MaxTotalBytes)+" per direct browser transfer; larger batches resume in chunks")
	}
	return strings.Join(parts, ", ") + "."
}

// Count and total are optional per-comment/evidence quotas, not transport limits.
func (l AttachmentLimits) exceedsCount(n int) bool { return l.MaxFiles > 0 && n > l.MaxFiles }
func (l AttachmentLimits) remaining(total int64) int64 {
	if l.MaxTotalBytes == 0 {
		return math.MaxInt64 - total
	}
	return l.MaxTotalBytes - total
}
func (l AttachmentLimits) boundedTotal(capacity int64) AttachmentLimits {
	l.MaxTotalBytes = min(l.remaining(0), capacity)
	l.MaxFileBytes = min(l.MaxFileBytes, l.MaxTotalBytes)
	return l
}
func (l AttachmentLimits) BrowserTransferBytes() int64 { return l.browserLimits().MaxTotalBytes }
func (l AttachmentLimits) browserLimits() AttachmentLimits {
	capacity := l.BrowserTransferLimit
	if capacity == 0 {
		capacity = maxBrowserAttachmentRequestBytes
	}
	return l.boundedTotal(capacity)
}
func (l AttachmentLimits) browserRequestLimit() int64 {
	return l.browserLimits().MaxTotalBytes + (1 << 20)
}

type AttachmentRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	MIME string `json:"mime"`
	Size int64  `json:"size_bytes"`
	URL  string `json:"url"`
}

func (a AttachmentRef) InlineImage() bool {
	return a.MIME == "image/png" || a.MIME == "image/jpeg" || a.MIME == "image/gif"
}

func attachmentName(raw string) (string, error) {
	name := path.Base(strings.ReplaceAll(raw, "\\", "/"))
	if name == "" || name == "." || name == ".." || name == "/" || len(name) > 255 || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", ErrInvalid
	}
	return name, nil
}

func attachmentMIME(r io.Reader) string {
	cfg, kind, e := image.DecodeConfig(r)
	if e == nil && cfg.Width > 0 && cfg.Height > 0 && int64(cfg.Width) <= 40000000/int64(cfg.Height) {
		switch kind {
		case "png":
			return "image/png"
		case "jpeg":
			return "image/jpeg"
		case "gif":
			return "image/gif"
		}
	}
	// All other formats (including HTML, SVG, logs and archives) download
	// as inert bytes, regardless of a claimed multipart content type.
	return "application/octet-stream"
}
func (s *Store) postAttachments(postID int64) ([]AttachmentRef, error) {
	rows, err := s.queries.ListPostAttachments(context.Background(), sql.NullInt64{Int64: postID, Valid: true})
	if err != nil {
		return nil, err
	}
	var out []AttachmentRef
	for _, row := range rows {
		out = append(out, AttachmentRef{ID: row.ID, Name: row.Name, MIME: row.Mime, Size: row.Size, URL: "/attachments/" + row.ID})
	}
	return out, nil
}

// AppendAttachments stores large browser files in fixed-size chunks in the
// same transaction as the post. Multipart files are already bounded and
// spooled to temporary storage; no complete large file is loaded into memory.
func (s *Store) AppendAttachments(p Principal, id, body string, files []*multipart.FileHeader, limits AttachmentLimits) (Post, error) {
	return s.AppendAttachmentsWithDone(p, id, body, files, limits, false)
}

// AppendAttachmentsWithDone commits the initial resolution with the comment and files.
func (s *Store) AppendAttachmentsWithDone(p Principal, id, body string, files []*multipart.FileHeader, limits AttachmentLimits, done bool) (Post, error) {
	return s.AppendAttachmentsWithMetadata(p, id, body, files, limits, PostMetadata{Done: &done})
}

func (s *Store) AppendAttachmentsWithMetadata(p Principal, id, body string, files []*multipart.FileHeader, limits AttachmentLimits, meta PostMetadata) (Post, error) {
	var out Post
	meta, refs, done, e := normalizePostMetadata(p, false, "", meta)
	if e != nil {
		return out, e
	}
	body = strings.TrimSpace(body)
	if e = s.validatePostText(body); e != nil {
		return out, e
	}
	if len(body) == 0 && len(files) == 0 {
		return out, ErrInvalid
	}
	if e := validateAttachmentFiles(files, limits); e != nil {
		return out, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	card, e := s.get(p, id)
	if e != nil {
		return out, e
	}
	if e := s.requireWrite(p); e != nil {
		return out, e
	}
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	route, e := defaultOwnerReplyDestination(tx, p, card, meta)
	if e != nil {
		return out, e
	}
	intent := ""
	if meta.Kind == CommentAction && route != NextNone {
		intent = route
	}
	now := s.stamp()
	res, e := tx.Exec("INSERT INTO posts(card_id,actor,author,body,private,created,kind,summary_refs,intended_actor) VALUES(?,?,?,?,0,?,?,?,NULLIF(?,''))", id, p.ID, p.Name, body, now, meta.Kind, refs, intent)
	if e != nil {
		return out, e
	}
	pid, e := res.LastInsertId()
	if e != nil {
		return out, e
	}
	if e = putPostLabels(s.queries.WithTx(tx), pid, meta.Labels); e != nil {
		return out, e
	}
	out = Post{ID: pid, Actor: p.ID, Author: p.Name, Body: body, Created: now, Done: done, Kind: meta.Kind, SourceRefs: meta.SourceRefs, IntendedActor: intent, Labels: meta.Labels, Images: []ImageRef{}}
	buf := make([]byte, attachmentChunkBytes)
	for _, fh := range files {
		a, e := insertAttachment(tx, pid, fh, buf)
		if e != nil {
			return Post{}, e
		}
		out.Attachments = append(out.Attachments, a)
	}
	if _, e = tx.Exec("UPDATE cards SET updated=? WHERE id=?", now, id); e != nil {
		return out, e
	}
	if e = recordChange(tx, id, "post_appended", pid, "", ""); e != nil {
		return out, e
	}
	if done {
		if _, e = writePostResolutionOutcome(tx, p, pid, true, now, meta.ResolutionEvidence, initialResolutionOutcome(meta.Kind), 0); e != nil {
			return out, e
		}
		out.ResolvedAt, out.ResolvedBy, out.ResolvedAuthor = now, p.ID, p.Name
		out.ResolvedEvidence = meta.ResolutionEvidence
		out.ResolutionOutcome = initialResolutionOutcome(meta.Kind)
		if e = recordChange(tx, id, "post_resolved", pid, "", ""); e != nil {
			return out, e
		}
	}
	if out.DisplayAuthor, e = canonicalAgentLabel(tx, p.ID, p.Name); e != nil {
		return out, e
	}
	if done {
		out.ResolvedDisplayAuthor = out.DisplayAuthor
	}
	if meta.Kind == CommentAction || route != "" {
		if e = s.applyCommentRoutingWithNextActor(tx, p, id, route); e != nil {
			return out, e
		}
	}
	return out, tx.Commit()
}
func validateAttachmentFiles(files []*multipart.FileHeader, limits AttachmentLimits) error {
	limits = limits.browserLimits()
	if limits.exceedsCount(len(files)) {
		return errAttachmentLimit
	}
	var total int64
	for _, fh := range files {
		if fh.Size <= 0 {
			return ErrInvalid
		}
		if fh.Size > limits.MaxFileBytes || fh.Size > limits.remaining(total) {
			return errAttachmentLimit
		}
		total += fh.Size
		if _, e := attachmentName(fh.Filename); e != nil {
			return e
		}
	}
	return nil
}

func insertAttachment(tx *sql.Tx, pid int64, fh *multipart.FileHeader, buf []byte) (AttachmentRef, error) {
	var a AttachmentRef
	f, e := fh.Open()
	if e != nil {
		return a, e
	}
	defer f.Close()
	return insertAttachmentReader(tx, pid, fh.Filename, fh.Size, f, buf)
}

type attachmentTarget struct {
	postID                int64
	cardID, actor, author string
	created               int64
}

func insertAttachmentMetadata(tx *sql.Tx, target attachmentTarget, a AttachmentRef) error {
	q := sqlc.New(tx)
	if target.cardID != "" {
		return q.InsertCardAttachment(context.Background(), sqlc.InsertCardAttachmentParams{ID: a.ID, CardID: sql.NullString{String: target.cardID, Valid: true}, Name: a.Name, Mime: a.MIME, Size: a.Size, Actor: target.actor, Author: target.author, Created: target.created})
	}
	return q.InsertAttachment(context.Background(), sqlc.InsertAttachmentParams{ID: a.ID, PostID: sql.NullInt64{Int64: target.postID, Valid: true}, Name: a.Name, Mime: a.MIME, Size: a.Size})
}

func insertAttachmentReader(tx *sql.Tx, pid int64, name string, size int64, f io.ReadSeeker, buf []byte) (AttachmentRef, error) {
	return insertTargetAttachmentReader(tx, attachmentTarget{postID: pid}, name, size, f, buf)
}
func insertTargetAttachmentReader(tx *sql.Tx, target attachmentTarget, name string, size int64, f io.ReadSeeker, buf []byte) (AttachmentRef, error) {
	var a AttachmentRef
	var e error
	a.Name, e = attachmentName(name)
	if e != nil {
		return a, e
	}
	a.MIME = attachmentMIME(f)
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return a, e
	}
	a.ID, e = randomID(16)
	if e != nil {
		return a, e
	}
	a.Size = size
	a.URL = "/attachments/" + a.ID
	q := sqlc.New(tx)
	if e = insertAttachmentMetadata(tx, target, a); e != nil {
		return a, e
	}
	return a, insertAttachmentChunks(q, a.ID, a.Size, f, buf)
}

func insertAttachmentChunks(q *sqlc.Queries, id string, size int64, f io.Reader, buf []byte) error {
	if size <= 0 || len(buf) == 0 {
		return ErrInvalid
	}
	var written int64
	for n := int64(0); written < size; n++ {
		want := min(int64(len(buf)), size-written)
		got, e := io.ReadFull(f, buf[:want])
		if e != nil {
			return e
		}
		if e = q.InsertAttachmentChunk(context.Background(), sqlc.InsertAttachmentChunkParams{AttachmentID: id, ChunkNo: n, Data: buf[:got]}); e != nil {
			return e
		}
		written += int64(got)
	}
	var one [1]byte
	if n, e := f.Read(one[:]); n != 0 || e != io.EOF {
		return ErrInvalid
	}
	return nil
}

// Legacy image references keep their original URL and scope. General browser
// images are readable through the bounded MCP image tool if verified and small.
func (s *Store) attachmentImage(p Principal, id string) (ImageRef, []byte, error) {
	var ref AttachmentRef
	var legacy bool
	q, args := scope(p)
	args = append([]any{id, p.Owner, p.ID}, args...)
	e := s.db.QueryRow("SELECT i.id,i.name,i.mime,i.size,i.legacy_image"+evidenceJoins+" WHERE i.id=? AND "+evidenceVisibility+" AND "+q, args...).Scan(&ref.ID, &ref.Name, &ref.MIME, &ref.Size, &legacy)
	if errors.Is(e, sql.ErrNoRows) {
		return ImageRef{}, nil, ErrNotFound
	}
	if e != nil {
		return ImageRef{}, nil, e
	}
	if !legacy && (!ref.InlineImage() || ref.Size > MaxImageBytes) {
		return ImageRef{}, nil, ErrInvalid
	}
	rows, e := s.db.Query("SELECT chunk_no,data FROM attachment_chunks WHERE attachment_id=? ORDER BY chunk_no", id)
	if e != nil {
		return ImageRef{}, nil, e
	}
	defer rows.Close()
	data := make([]byte, 0, ref.Size)
	var count int
	for rows.Next() {
		var n int
		var b []byte
		if e = rows.Scan(&n, &b); e != nil {
			return ImageRef{}, nil, e
		}
		if n != count || len(b) == 0 || int64(len(b)) > ref.Size-int64(len(data)) {
			return ImageRef{}, nil, ErrInvalid
		}
		data = append(data, b...)
		count++
	}
	if e = rows.Err(); e != nil {
		return ImageRef{}, nil, e
	}
	if int64(len(data)) != ref.Size {
		return ImageRef{}, nil, ErrInvalid
	}
	url := "/attachments/" + ref.ID
	if legacy {
		url = "/images/" + ref.ID
	}
	return ImageRef{ID: ref.ID, Name: ref.Name, MIME: ref.MIME, URL: url}, data, nil
}

// Download copies the authorized snapshot to a private temporary file before
// returning it, avoiding holding the store lock while a remote client reads.
type attachmentSpool struct {
	*os.File
	release func()
}

func (f *attachmentSpool) Close() error {
	e := f.File.Close()
	_ = os.Remove(f.Name())
	f.release()
	return e
}
func (s *Store) spoolAttachment(p Principal, id string) (AttachmentRef, *attachmentSpool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.spoolAttachmentLocked(p, id, "")
}

// The CLI always supplies a card ID, preserving the credential's exact card
// restriction in the same locked snapshot as attachment visibility and bytes.
func (s *Store) spoolAttachmentLocked(p Principal, id, card string) (AttachmentRef, *attachmentSpool, error) {
	var a AttachmentRef
	q, args := scope(p)
	args = append([]any{id, p.Owner, p.ID}, args...)
	predicate := "i.id=? AND i.legacy_image=0 AND "
	if card != "" {
		predicate = "i.id=? AND c.id=? AND "
		args = append([]any{id, card, p.Owner, p.ID}, args[3:]...)
	}
	e := s.db.QueryRow("SELECT i.id,i.name,i.mime,i.size"+evidenceJoins+" WHERE "+predicate+evidenceVisibility+" AND "+q, args...).Scan(&a.ID, &a.Name, &a.MIME, &a.Size)
	if errors.Is(e, sql.ErrNoRows) {
		e = ErrNotFound
	}
	if e != nil {
		return a, nil, e
	}
	a.URL = "/attachments/" + a.ID
	release, e := s.reserveAttachmentDisk(0, a.Size)
	if e != nil {
		return a, nil, e
	}
	f, e := os.CreateTemp("", "wall-download-*")
	if e != nil {
		release()
		return a, nil, e
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(f.Name())
			release()
		}
	}()
	rows, e := s.db.Query("SELECT chunk_no,data FROM attachment_chunks WHERE attachment_id=? ORDER BY chunk_no", id)
	if e != nil {
		return a, nil, e
	}
	defer rows.Close()
	var count int
	var total int64
	for rows.Next() {
		var n int
		var b []byte
		if e = rows.Scan(&n, &b); e != nil {
			return a, nil, e
		}
		if n != count || len(b) == 0 || int64(len(b)) > a.Size-total {
			return a, nil, errors.New("invalid stored attachment chunks")
		}
		if _, e = f.Write(b); e != nil {
			return a, nil, e
		}
		count++
		total += int64(len(b))
	}
	if e = rows.Err(); e != nil {
		return a, nil, e
	}
	if total != a.Size {
		return a, nil, errors.New("incomplete stored attachment")
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return a, nil, e
	}
	ok = true
	return a, &attachmentSpool{File: f, release: release}, nil
}
func (a *App) attachment(w http.ResponseWriter, r *http.Request) {
	p := owner
	if _, e := a.session(r); e != nil {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			http.NotFound(w, r)
			return
		}
		p, _, e = a.authenticateMCP(token)
		if e != nil {
			http.NotFound(w, r)
			return
		}
	}
	setAttachmentDeadline(w, a.cfg.Attachments.Timeout)
	ref, f, e := a.store.spoolAttachment(p, r.PathValue("id"))
	if e != nil {
		a.fail(w, e)
		return
	}
	defer func() { f.Close(); os.Remove(f.Name()) }()
	disposition := "attachment"
	contentType := "application/octet-stream"
	if ref.InlineImage() && r.URL.Query().Get("download") != "1" {
		disposition = "inline"
		contentType = ref.MIME
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": ref.Name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, ref.Name, time.Time{}, f)
}
func setAttachmentDeadline(w http.ResponseWriter, t time.Duration) {
	c := http.NewResponseController(w)
	deadline := time.Now().Add(t)
	_ = c.SetReadDeadline(deadline)
	_ = c.SetWriteDeadline(deadline)
}
