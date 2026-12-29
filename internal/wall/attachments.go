package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"image"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const attachmentChunkBytes = 1 << 20

var errAttachmentLimit = errors.New("attachment limit exceeded")

type AttachmentLimits struct {
	MaxFileBytes, MaxTotalBytes int64
	MaxFiles                    int
	Timeout                     time.Duration
}

func DefaultAttachmentLimits() AttachmentLimits {
	return AttachmentLimits{MaxFileBytes: 256 << 20, MaxTotalBytes: 512 << 20, MaxFiles: 12, Timeout: 5 * time.Minute}
}

func (l AttachmentLimits) normalized() (AttachmentLimits, error) {
	d := DefaultAttachmentLimits()
	if l.MaxFileBytes == 0 {
		l.MaxFileBytes = d.MaxFileBytes
	}
	if l.MaxTotalBytes == 0 {
		l.MaxTotalBytes = d.MaxTotalBytes
	}
	if l.MaxFiles == 0 {
		l.MaxFiles = d.MaxFiles
	}
	if l.Timeout == 0 {
		l.Timeout = d.Timeout
	}
	if l.MaxFileBytes < 1 || l.MaxFileBytes > l.MaxTotalBytes || l.MaxFileBytes > 512<<20 || l.MaxTotalBytes > 768<<20 || l.MaxFiles < 1 || l.MaxFiles > 100 || l.Timeout < time.Second || l.Timeout > time.Hour {
		return l, fmt.Errorf("invalid attachment limits: max file must be <= total (512 MiB/file, 768 MiB total), files 1–100, timeout 1s–1h")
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
	return fmt.Sprintf("Up to %d files, %s per file, %s total.", l.MaxFiles, size(l.MaxFileBytes), size(l.MaxTotalBytes))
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
	rows, e := s.db.Query("SELECT id,name,mime,size FROM attachments WHERE post_id=? ORDER BY id", postID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []AttachmentRef
	for rows.Next() {
		var a AttachmentRef
		if e = rows.Scan(&a.ID, &a.Name, &a.MIME, &a.Size); e != nil {
			return nil, e
		}
		a.URL = "/attachments/" + a.ID
		out = append(out, a)
	}
	return out, rows.Err()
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
	if len(body) > 24000 || len(body) == 0 && len(files) == 0 {
		return out, ErrInvalid
	}
	if e := validateAttachmentFiles(files, limits); e != nil {
		return out, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e := s.get(p, id); e != nil {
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
	now := s.stamp()
	res, e := tx.Exec("INSERT INTO posts(card_id,actor,author,body,private,created,kind,summary_refs) VALUES(?,?,?,?,0,?,?,?)", id, p.ID, p.Name, body, now, meta.Kind, refs)
	if e != nil {
		return out, e
	}
	pid, e := res.LastInsertId()
	if e != nil {
		return out, e
	}
	out = Post{ID: pid, Actor: p.ID, Author: p.Name, Body: body, Created: now, Done: done, Kind: meta.Kind, SourceRefs: meta.SourceRefs, Images: []ImageRef{}}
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
		out.Folded = true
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
	if meta.Kind == CommentAction {
		if e = s.applyCommentAggregate(tx, p, id); e != nil {
			return out, e
		}
	}
	return out, tx.Commit()
}
func validateAttachmentFiles(files []*multipart.FileHeader, limits AttachmentLimits) error {
	if len(files) > limits.MaxFiles {
		return errAttachmentLimit
	}
	var total int64
	for _, fh := range files {
		if fh.Size <= 0 {
			return ErrInvalid
		}
		if fh.Size > limits.MaxFileBytes || fh.Size > limits.MaxTotalBytes-total {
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

func insertAttachmentReader(tx *sql.Tx, pid int64, name string, size int64, f io.ReadSeeker, buf []byte) (AttachmentRef, error) {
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
	if _, e = tx.Exec("INSERT INTO attachments(id,post_id,name,mime,size) VALUES(?,?,?,?,?)", a.ID, pid, a.Name, a.MIME, a.Size); e != nil {
		return a, e
	}
	var written int64
	for n := 0; written < a.Size; n++ {
		want := min(int64(len(buf)), a.Size-written)
		got, e := io.ReadFull(f, buf[:want])
		if e != nil {
			return a, e
		}
		if _, e = tx.Exec("INSERT INTO attachment_chunks(attachment_id,chunk_no,data) VALUES(?,?,?)", a.ID, n, buf[:got]); e != nil {
			return a, e
		}
		written += int64(got)
	}
	var one [1]byte
	if n, e := f.Read(one[:]); n != 0 || e != io.EOF {
		return a, ErrInvalid
	}
	return a, nil
}

// Small verified browser images remain readable using the existing bounded
// MCP image tool. Do not materialize arbitrarily large or non-image files.
func (s *Store) smallAttachmentImage(p Principal, id string) (ImageRef, []byte, error) {
	var ref AttachmentRef
	q, args := scope(p)
	args = append([]any{id, p.Owner, p.ID}, args...)
	e := s.db.QueryRow("SELECT i.id,i.name,i.mime,i.size FROM attachments i JOIN posts p ON p.id=i.post_id JOIN cards c ON c.id=p.card_id WHERE i.id=? AND (? OR p.private=0 OR p.actor=?) AND "+q, args...).Scan(&ref.ID, &ref.Name, &ref.MIME, &ref.Size)
	if errors.Is(e, sql.ErrNoRows) {
		return ImageRef{}, nil, ErrNotFound
	}
	if e != nil {
		return ImageRef{}, nil, e
	}
	if !ref.InlineImage() || ref.Size > MaxImageBytes {
		return ImageRef{}, nil, ErrInvalid
	}
	rows, e := s.db.Query("SELECT data FROM attachment_chunks WHERE attachment_id=? ORDER BY chunk_no", id)
	if e != nil {
		return ImageRef{}, nil, e
	}
	defer rows.Close()
	data := make([]byte, 0, ref.Size)
	for rows.Next() {
		var b []byte
		if e = rows.Scan(&b); e != nil {
			return ImageRef{}, nil, e
		}
		if int64(len(b)) > ref.Size-int64(len(data)) {
			return ImageRef{}, nil, ErrInvalid
		}
		data = append(data, b...)
	}
	if e = rows.Err(); e != nil {
		return ImageRef{}, nil, e
	}
	if int64(len(data)) != ref.Size {
		return ImageRef{}, nil, ErrInvalid
	}
	return ImageRef{ID: ref.ID, Name: ref.Name, MIME: ref.MIME, URL: "/attachments/" + ref.ID}, data, nil
}

// Download copies the authorized snapshot to a private temporary file before
// returning it, avoiding holding the store lock while a remote client reads.
func (s *Store) spoolAttachment(p Principal, id string) (AttachmentRef, *os.File, error) {
	var a AttachmentRef
	s.mu.Lock()
	defer s.mu.Unlock()
	q, args := scope(p)
	args = append([]any{id, p.Owner, p.ID}, args...)
	e := s.db.QueryRow("SELECT i.id,i.name,i.mime,i.size FROM attachments i JOIN posts p ON p.id=i.post_id JOIN cards c ON c.id=p.card_id WHERE i.id=? AND (? OR p.private=0 OR p.actor=?) AND "+q, args...).Scan(&a.ID, &a.Name, &a.MIME, &a.Size)
	if errors.Is(e, sql.ErrNoRows) {
		e = ErrNotFound
	}
	if e != nil {
		return a, nil, e
	}
	a.URL = "/attachments/" + a.ID
	f, e := os.CreateTemp("", "wall-download-*")
	if e != nil {
		return a, nil, e
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(f.Name())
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
	return a, f, nil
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
