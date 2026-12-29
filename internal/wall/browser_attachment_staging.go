package wall

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
)

// Stages are private to a browser session, not to the generic owner identity
// used in historical card/post attribution.
func browserUploadPrincipal(s Session) Principal {
	return Principal{ID: "browser:" + hash(s.CSRF), Name: owner.Name, Owner: true}
}
func (a *App) browserStageRequest(w http.ResponseWriter, r *http.Request, fn func(Principal) (stageStatus, error)) {
	s, e := a.session(r)
	if e != nil {
		http.Error(w, "Sign in again to continue.", http.StatusUnauthorized)
		return
	}
	if !a.sameOrigin(r) || subtle.ConstantTimeCompare([]byte(s.CSRF), []byte(r.Header.Get("X-Wall-CSRF"))) != 1 {
		http.Error(w, "Invalid request origin or form token.", http.StatusForbidden)
		return
	}
	setAttachmentDeadline(w, a.cfg.Attachments.Timeout)
	out, e := fn(browserUploadPrincipal(s))
	if e != nil {
		status := errorStatus(e)
		if errors.Is(e, errAttachmentLimit) {
			status = http.StatusRequestEntityTooLarge
			http.Error(w, "Resumable upload capacity or configured file quota reached.", status)
			return
		}
		http.Error(w, browserErrorMessage(status), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}
func (a *App) browserStageBegin(w http.ResponseWriter, r *http.Request) {
	a.browserStageRequest(w, r, func(p Principal) (stageStatus, error) {
		var v stageBeginArgs
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if e := dec.Decode(&v); e != nil {
			return stageStatus{}, ErrInvalid
		}
		if e := dec.Decode(new(any)); e != io.EOF {
			return stageStatus{}, ErrInvalid
		}
		return a.store.beginStage(p, v, a.cfg.Attachments)
	})
}
func (a *App) browserStageChunk(w http.ResponseWriter, r *http.Request) {
	a.browserStageRequest(w, r, func(p Principal) (stageStatus, error) {
		offset, e := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
		if e != nil || offset < 0 {
			return stageStatus{}, ErrInvalid
		}
		r.Body = http.MaxBytesReader(w, r.Body, MaxMCPFileBytes)
		data, e := io.ReadAll(r.Body)
		if e != nil || len(data) == 0 {
			return stageStatus{}, ErrInvalid
		}
		digest := sha256.Sum256(data)
		if hex.EncodeToString(digest[:]) != r.Header.Get("X-Wall-Chunk-SHA256") {
			return stageStatus{}, ErrConflict
		}
		return a.store.uploadStage(p, r.PathValue("upload"), offset, data)
	})
}
func (a *App) browserStageStatus(w http.ResponseWriter, r *http.Request) {
	a.browserStageRequest(w, r, func(p Principal) (stageStatus, error) { return a.store.stageStatus(p, r.PathValue("upload")) })
}
func (a *App) browserStageAbort(w http.ResponseWriter, r *http.Request) {
	a.browserStageRequest(w, r, func(p Principal) (stageStatus, error) {
		return stageStatus{}, a.store.abortStage(p, r.PathValue("upload"))
	})
}

// Browser-only staged capture: the initial card, post, links, bytes and
// receipt commit in one transaction. Missing chunks cannot create a card.
func (s *Store) captureStaged(p Principal, v Put, body string, assignment *CardAssignment, meta PostMetadata, ids []string, event string, limits AttachmentLimits) (Card, error) {
	if !browserStage(p) || event == "" || len(ids) == 0 || limits.exceedsCount(len(ids)) {
		return Card{}, ErrInvalid
	}
	digest, e := mutationDigest(event, struct {
		Put        Put
		Body       string
		Assignment *CardAssignment
		Meta       PostMetadata
		IDs        []string
	}{v, body, assignment, meta, ids})
	if e != nil {
		return Card{}, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return Card{}, e
	}
	defer tx.Rollback()
	var prior, priorDigest string
	e = tx.QueryRow("SELECT card_id,digest FROM browser_capture_receipts WHERE actor=? AND event_id=? AND expires>?", p.ID, event, s.stamp()).Scan(&prior, &priorDigest)
	if e == nil {
		if priorDigest != digest {
			return Card{}, ErrConflict
		}
		c, e := getCard(tx, owner, prior)
		if e == nil {
			e = enrichCard(tx, owner, &c)
		}
		return c, e
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return Card{}, e
	}
	stages, total, e := selectStaged(tx, p, "", ids, limits, s.stamp(), 0)
	if e != nil {
		return Card{}, e
	}
	release, e := s.reserveAttachmentDisk(total, 0)
	if e != nil {
		return Card{}, e
	}
	defer release()
	v, body, e = s.prepareCapture(v, body, assignment, stages[0].Name)
	if e != nil {
		return Card{}, e
	}
	v.browserCaptureStages = stages
	v.browserCapturePrincipal = p
	card, e := s.putTx(tx, owner, v, body, assignment, meta, nil, false)
	if e != nil {
		return Card{}, e
	}
	if _, e = tx.Exec("INSERT INTO browser_capture_receipts(actor,event_id,digest,card_id,expires) VALUES(?,?,?,?,?)", p.ID, event, digest, card.ID, s.now().Add(stagedAttachmentLifetime).UnixMilli()); e != nil {
		return Card{}, e
	}
	return card, tx.Commit()
}
func selectStaged(tx *sql.Tx, p Principal, cardID string, ids []string, limits AttachmentLimits, stamp, total int64) ([]stageStatus, int64, error) {
	seen := map[string]bool{}
	var stages []stageStatus
	for _, id := range ids {
		if seen[id] {
			return nil, 0, ErrInvalid
		}
		seen[id] = true
		v, e := stageForAgent(tx, p, id, stamp)
		if e != nil {
			return nil, 0, e
		}
		if v.CardID != cardID || v.Received != v.Size || v.SHA256 == "" || v.Size > limits.MaxFileBytes || v.Size > limits.remaining(total) {
			return nil, 0, ErrInvalid
		}
		total += v.Size
		stages = append(stages, v)
	}
	return stages, total, nil
}
