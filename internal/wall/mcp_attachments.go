package wall

import (
	"database/sql"
	"errors"
)

// General attachments share the browser attachment tables and chunk encoding.
const MaxMCPFileBytes = 3 << 20

type FileInput struct {
	Name string
	Data []byte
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
	var a AttachmentRef
	if v.Offset < 0 || v.Limit < 0 || v.Limit > MaxMCPFileBytes {
		return a, nil, ErrInvalid
	}
	if v.Limit == 0 {
		v.Limit = MaxMCPFileBytes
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
