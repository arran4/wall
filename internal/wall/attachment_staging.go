package wall

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

//go:embed schema-attachment-staging.sql
var schemaAttachmentStaging string

const stagedAttachmentLifetime = 24 * time.Hour
const maxStagedUploads = 64

type stageBeginArgs struct {
	CardID  string `json:"card_id"`
	EventID string `json:"event_id"`
	Name    string `json:"name"`
	Size    int64  `json:"size_bytes"`
	SHA256  string `json:"sha256"`
}
type stageChunkArgs struct {
	ID     string `json:"upload_id"`
	Offset int64  `json:"offset_bytes"`
	Base64 string `json:"base64"`
}
type stageIDArgs struct {
	ID string `json:"upload_id"`
}
type stageStatus struct {
	ID       string `json:"upload_id"`
	CardID   string `json:"card_id"`
	Name     string `json:"name"`
	Size     int64  `json:"size_bytes"`
	SHA256   string `json:"sha256"`
	Received int64  `json:"received_bytes"`
	Expires  int64  `json:"expires_ms"`
}

const stageColumns = "id,COALESCE(card_id,''),name,size,sha256,received,expires"

func browserStage(p Principal) bool { return p.Owner && strings.HasPrefix(p.ID, "browser:") }

func scanStage(r scanner) (stageStatus, error) {
	var v stageStatus
	e := r.Scan(&v.ID, &v.CardID, &v.Name, &v.Size, &v.SHA256, &v.Received, &v.Expires)
	if errors.Is(e, sql.ErrNoRows) {
		e = ErrNotFound
	}
	return v, e
}

// PruneExpiredUploads is called by the server housekeeping loop.
func (s *Store) PruneExpiredUploads() error { s.mu.Lock(); defer s.mu.Unlock(); return s.pruneStages() }
func (s *Store) pruneStages() error {
	if _, e := s.db.Exec("DELETE FROM staged_attachments WHERE expires<=?", s.stamp()); e != nil {
		return e
	}
	_, e := s.db.Exec("DELETE FROM browser_capture_receipts WHERE expires<=?", s.stamp())
	return e
}
func (s *Store) stageForAgent(p Principal, id string) (stageStatus, error) {
	return stageForAgent(s.db, p, id, s.stamp())
}
func stageForAgent(db cardQueryer, p Principal, id string, stamp int64) (stageStatus, error) {
	q, args := scope(p)
	args = append([]any{id, p.ID, stamp}, args...)
	v, e := scanStage(db.QueryRow("SELECT u.id,COALESCE(u.card_id,''),u.name,u.size,u.sha256,u.received,u.expires FROM staged_attachments u LEFT JOIN cards c ON c.id=u.card_id WHERE u.id=? AND u.actor=? AND u.expires>? AND "+q, args...))
	if e != nil {
		return v, e
	}
	if e = requireWrite(db, p); e != nil {
		return stageStatus{}, e
	}
	return v, nil
}
func (s *Store) beginStage(p Principal, v stageBeginArgs, limits AttachmentLimits) (stageStatus, error) {
	var out stageStatus
	name, e := attachmentName(v.Name)
	checksum := strings.ToLower(v.SHA256)
	b, hashErr := hex.DecodeString(checksum)
	if e != nil || (!browserStage(p) && (hashErr != nil || len(b) != 32)) || (browserStage(p) && checksum != "") || v.Size <= 0 || v.Size > limits.MaxFileBytes || v.Size > limits.remaining(0) || v.EventID == "" {
		return out, ErrInvalid
	}
	if _, e = mutationDigest(v.EventID, v); e != nil {
		return out, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e = s.pruneStages(); e != nil {
		return out, e
	}
	if v.CardID != "" {
		if _, e = s.get(p, v.CardID); e != nil {
			return out, e
		}
	} else if !browserStage(p) {
		return out, ErrInvalid
	}
	if e = s.requireWrite(p); e != nil {
		return out, e
	}
	existing, e := scanStage(s.db.QueryRow("SELECT "+stageColumns+" FROM staged_attachments WHERE card_id IS NULLIF(?,'') AND actor=? AND event_id=?", v.CardID, p.ID, v.EventID))
	if e == nil {
		if existing.Size != v.Size || existing.Name != name || (!browserStage(p) && existing.SHA256 != checksum) {
			return out, ErrConflict
		}
		return existing, nil
	}
	if !errors.Is(e, ErrNotFound) {
		return out, e
	}
	var count int
	var total int64
	if e = s.db.QueryRow("SELECT COUNT(*),COALESCE(SUM(size),0) FROM staged_attachments").Scan(&count, &total); e != nil {
		return out, e
	}
	if count >= limits.MaxStagedUploads || v.Size > limits.MaxStagedBytes-total {
		return out, errAttachmentLimit
	}
	// Check measured capacity before starting a reservation. Recheck each
	// actual chunk/final transaction because other workloads can consume disk.
	admission, e := s.reserveAttachmentDisk(v.Size, 0)
	if e != nil {
		return out, e
	}
	defer admission()
	id, e := randomID(16)
	if e != nil {
		return out, e
	}
	out = stageStatus{id, v.CardID, name, v.Size, checksum, 0, s.now().Add(stagedAttachmentLifetime).UnixMilli()}
	_, e = s.db.Exec("INSERT INTO staged_attachments(id,card_id,actor,event_id,name,size,sha256,expires) VALUES(?,NULLIF(?,''),?,?,?,?,?,?)", id, v.CardID, p.ID, v.EventID, name, v.Size, checksum, out.Expires)
	return out, e
}
func (s *Store) uploadStage(p Principal, id string, offset int64, data []byte) (stageStatus, error) {
	var out stageStatus
	if offset < 0 || len(data) == 0 || len(data) > MaxMCPFileBytes {
		return out, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.pruneStages(); e != nil {
		return out, e
	}
	v, e := s.stageForAgent(p, id)
	if e != nil {
		return out, e
	}
	if offset < v.Received {
		var prior []byte
		e = s.db.QueryRow("SELECT data FROM staged_attachment_chunks WHERE upload_id=? AND offset_bytes=?", id, offset).Scan(&prior)
		if errors.Is(e, sql.ErrNoRows) || e == nil && !bytes.Equal(prior, data) {
			return out, ErrConflict
		}
		return v, e
	}
	if offset != v.Received || int64(len(data)) > v.Size-v.Received {
		return out, ErrConflict
	}
	if len(data) < 64<<10 && int64(len(data)) != v.Size-v.Received {
		return out, ErrInvalid
	}
	release, e := s.reserveAttachmentDisk(int64(len(data)), 0)
	if e != nil {
		return out, e
	}
	defer release()
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("INSERT INTO staged_attachment_chunks(upload_id,offset_bytes,data) VALUES(?,?,?)", id, offset, data); e != nil {
		return out, e
	}
	v.Received += int64(len(data))
	if v.Received == v.Size && browserStage(p) {
		// Browser sends each chunk with its own SHA256; calculate a whole-file
		// digest over stored chunks without loading the complete file.
		rows, e := tx.Query("SELECT data FROM staged_attachment_chunks WHERE upload_id=? ORDER BY offset_bytes", id)
		if e != nil {
			return out, e
		}
		h := sha256.New()
		for rows.Next() {
			var chunk []byte
			if e = rows.Scan(&chunk); e != nil {
				rows.Close()
				return out, e
			}
			h.Write(chunk)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return out, e
		}
		v.SHA256 = hex.EncodeToString(h.Sum(nil))
	}
	if _, e = tx.Exec("UPDATE staged_attachments SET received=?,sha256=? WHERE id=?", v.Received, v.SHA256, id); e != nil {
		return out, e
	}
	return v, tx.Commit()
}
func (s *Store) abortStage(p Principal, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.pruneStages(); e != nil {
		return e
	}
	if _, e := s.stageForAgent(p, id); e != nil {
		return e
	}
	_, e := s.db.Exec("DELETE FROM staged_attachments WHERE id=?", id)
	return e
}
func (s *Store) stageStatus(p Principal, id string) (stageStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// stageForAgent excludes expired uploads; housekeeping prunes them.
	return s.stageForAgent(p, id)
}

// Finalization is within the post transaction. Read bounded staging chunks,
// hash them and reblock to the canonical 1 MiB attachment storage. No full
// file is materialized. On any failure the transaction rolls back.
func insertStagedAttachment(tx *sql.Tx, p Principal, cardID string, pid int64, v stageStatus, stamp int64) (AttachmentRef, error) {
	return insertStagedTargetAttachment(tx, p, cardID, attachmentTarget{postID: pid}, v, stamp)
}
func insertStagedTargetAttachment(tx *sql.Tx, p Principal, cardID string, target attachmentTarget, v stageStatus, stamp int64) (AttachmentRef, error) {
	var ref AttachmentRef
	var first []byte
	if v.CardID != cardID || v.Received != v.Size || v.Expires <= stamp {
		return ref, ErrInvalid
	}
	if e := tx.QueryRow("SELECT data FROM staged_attachment_chunks WHERE upload_id=? AND offset_bytes=0", v.ID).Scan(&first); e != nil {
		return ref, e
	}
	id, e := randomID(16)
	if e != nil {
		return ref, e
	}
	ref = AttachmentRef{ID: id, Name: v.Name, MIME: attachmentMIME(bytes.NewReader(first)), Size: v.Size, URL: "/attachments/" + id}
	if e = insertAttachmentMetadata(tx, target, ref); e != nil {
		return ref, e
	}
	h := sha256.New()
	buf := make([]byte, 0, attachmentChunkBytes)
	chunkNo := 0
	for offset := int64(0); offset < v.Size; {
		var data []byte
		if e = tx.QueryRow("SELECT data FROM staged_attachment_chunks WHERE upload_id=? AND offset_bytes=?", v.ID, offset).Scan(&data); e != nil {
			return ref, e
		}
		if len(data) == 0 || int64(len(data)) > v.Size-offset {
			return ref, ErrInvalid
		}
		offset += int64(len(data))
		h.Write(data)
		for len(data) > 0 {
			n := min(attachmentChunkBytes-len(buf), len(data))
			buf = append(buf, data[:n]...)
			data = data[n:]
			if len(buf) == attachmentChunkBytes {
				if _, e = tx.Exec("INSERT INTO attachment_chunks(attachment_id,chunk_no,data) VALUES(?,?,?)", id, chunkNo, buf); e != nil {
					return ref, e
				}
				chunkNo++
				buf = buf[:0]
			}
		}
	}
	if hex.EncodeToString(h.Sum(nil)) != v.SHA256 {
		return ref, ErrConflict
	}
	if len(buf) > 0 {
		if _, e = tx.Exec("INSERT INTO attachment_chunks(attachment_id,chunk_no,data) VALUES(?,?,?)", id, chunkNo, buf); e != nil {
			return ref, e
		}
	}
	res, e := tx.Exec("DELETE FROM staged_attachments WHERE id=? AND actor=?", v.ID, p.ID)
	if e != nil {
		return ref, e
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		return ref, ErrConflict
	}
	return ref, nil
}
