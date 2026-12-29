package wall

import (
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
)

// General attachments share the browser attachment tables and chunk encoding.
const MaxMCPFileBytes = 3 << 20 // default range and optional upload chunk size
const maxMCPDirectBytes = 512 << 20

func mcpDirectLimits(l AttachmentLimits) AttachmentLimits {
	l.MaxTotalBytes = min(l.MaxTotalBytes, maxMCPDirectBytes)
	l.MaxFileBytes = min(l.MaxFileBytes, l.MaxTotalBytes)
	return l
}
func mcpRequestLimit(l AttachmentLimits) int64 {
	l = mcpDirectLimits(l)
	raw := max(l.MaxTotalBytes, int64(3*MaxImageBytes))
	return int64(base64.StdEncoding.EncodedLen(int(raw))) + (1 << 20)
}

type FileInput struct {
	Name   string
	Size   int64
	SHA256 string
	Reader io.ReadSeeker `json:"-"`
}
type attachmentReadArgs struct {
	ID     string `json:"id"`
	Offset int64  `json:"offset_bytes,omitempty"`
	Limit  int    `json:"limit_bytes,omitempty"`
}
type attachmentResult struct {
	Attachment AttachmentRef `json:"attachment"`
	Offset     int64         `json:"offset_bytes"`
	NextOffset int64         `json:"next_offset_bytes"`
	EOF        bool          `json:"eof"`
	Base64     string        `json:"base64"`
}

func (s *Store) attachmentRange(p Principal, v attachmentReadArgs) (AttachmentRef, []byte, error) {
	return s.attachmentRangeLimit(p, v, maxMCPDirectBytes)
}
func (s *Store) attachmentRangeLimit(p Principal, v attachmentReadArgs, maxBytes int) (AttachmentRef, []byte, error) {
	var a AttachmentRef
	if v.Offset < 0 || v.Limit < 0 || v.Limit > maxBytes {
		return a, nil, ErrInvalid
	}
	if v.Limit == 0 {
		v.Limit = min(MaxMCPFileBytes, maxBytes)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	q, args := scope(p)
	args = append([]any{v.ID, p.Owner, p.ID}, args...)
	e := s.db.QueryRow("SELECT i.id,i.name,i.mime,i.size FROM attachments i JOIN posts p ON p.id=i.post_id JOIN cards c ON c.id=p.card_id WHERE i.id=? AND (? OR p.private=0 OR p.actor=?) AND "+q, args...).Scan(&a.ID, &a.Name, &a.MIME, &a.Size)
	if errors.Is(e, sql.ErrNoRows) {
		e = ErrNotFound
	}
	if e != nil {
		return a, nil, e
	}
	a.URL = "/attachments/" + a.ID
	if v.Offset > a.Size {
		return a, nil, ErrInvalid
	}
	end := v.Offset + min(int64(v.Limit), a.Size-v.Offset)
	if end == v.Offset {
		return a, []byte{}, nil
	}
	first, last := v.Offset/attachmentChunkBytes, (end-1)/attachmentChunkBytes
	rows, e := s.db.Query("SELECT chunk_no,data FROM attachment_chunks WHERE attachment_id=? AND chunk_no BETWEEN ? AND ? ORDER BY chunk_no", v.ID, first, last)
	if e != nil {
		return a, nil, e
	}
	defer rows.Close()
	out := make([]byte, 0, end-v.Offset)
	expected := first
	for rows.Next() {
		var n int64
		var b []byte
		if e = rows.Scan(&n, &b); e != nil {
			return a, nil, e
		}
		start := n * attachmentChunkBytes
		want := min(int64(attachmentChunkBytes), a.Size-start)
		if n != expected || int64(len(b)) != want {
			return a, nil, errors.New("invalid stored attachment chunks")
		}
		lo := max(v.Offset-start, 0)
		hi := min(end-start, int64(len(b)))
		out = append(out, b[lo:hi]...)
		expected++
	}
	if e = rows.Err(); e != nil {
		return a, nil, e
	}
	if expected != last+1 || int64(len(out)) != end-v.Offset {
		return a, nil, errors.New("incomplete stored attachment")
	}
	return a, out, nil
}

// Decode once into private temporary storage while hashing; receipt metadata
// uses the content digest rather than a second complete base64 copy.
func spoolMCPFile(name, encoded string, limit int64) (FileInput, func(), error) {
	var out FileInput
	name, e := attachmentName(name)
	if e != nil || limit <= 0 || len(encoded) > base64.StdEncoding.EncodedLen(int(limit)) {
		return out, nil, ErrInvalid
	}
	f, e := os.CreateTemp("", "wall-upload-*")
	if e != nil {
		return out, nil, e
	}
	cleanup := func() { f.Close(); os.Remove(f.Name()) }
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(f, h), io.LimitReader(base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded)), limit+1))
	if e != nil || n == 0 || n > limit {
		cleanup()
		return out, nil, ErrInvalid
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		cleanup()
		return out, nil, e
	}
	return FileInput{Name: name, Size: n, SHA256: hex.EncodeToString(h.Sum(nil)), Reader: f}, cleanup, nil
}
