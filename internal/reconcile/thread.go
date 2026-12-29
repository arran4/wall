package reconcile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// PostContent is a public append-only comment and explicitly selected files.
// Revision is an adapter's stable version of the complete source comment.
type PostContent struct {
	ID, Revision, Body string
	Private            bool
	Files              []SharedFile
}
type SharedFile struct {
	ID, Name, SHA256 string
	Bytes            []byte
}

// ThreadBackend must check the current scope on every read and append, including
// receipts. AppendShared must return the original receipt on an identical event
// retry, or reject a different payload for that event, even after restart.
type ThreadBackend interface {
	ReadShared(context.Context, string, string, []string) (PostContent, error)
	AppendShared(context.Context, string, string, PostContent) (PostContent, error)
}

type SharedPostBinding struct {
	Source              Side     `json:"source"`
	SourceID            string   `json:"source_id"`
	AttachmentIDs       []string `json:"attachment_ids"`
	SourceRevision      string   `json:"source_revision"`
	Fingerprint         string   `json:"fingerprint"`
	EventID             string   `json:"event_id"`
	TargetID            string   `json:"target_id,omitempty"`
	TargetRevision      string   `json:"target_revision,omitempty"`
	TargetAttachmentIDs []string `json:"target_attachment_ids,omitempty"`
	TargetFingerprint   string   `json:"target_fingerprint,omitempty"`
}

// selectedFingerprint also verifies exact file bytes. No unselected content,
// private notes, or file bodies are written to the reconciliation checkpoint.
func selectedFingerprint(p PostContent, id string, ids []string) (string, error) {
	if p.Private || p.ID != id || p.Revision == "" || p.Body == "" || len(p.Files) != len(ids) {
		return "", ErrInvalid
	}
	total := 0
	for i, f := range p.Files {
		total += len(f.Bytes)
		h := sha256.Sum256(f.Bytes)
		if f.ID != ids[i] || f.Name == "" || f.SHA256 != hex.EncodeToString(h[:]) || total > 4*1024*1024 {
			return "", ErrInvalid
		}
	}
	// IDs and revisions are independently checked against the selected source.
	b, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

func (e *Engine) threadBackend(side Side) (ThreadBackend, error) {
	b, ok := e.backend(side).(ThreadBackend)
	if !ok {
		return nil, ErrInvalid
	}
	return b, nil
}
func opposing(side Side) Side {
	if side == Left {
		return Right
	}
	return Left
}
func recordID(b Binding, side Side) string {
	if side == Left {
		return b.LeftID
	}
	return b.RightID
}

// SharePost selects precisely one origin comment and its named attachment IDs.
// A copied receipt cannot itself be selected as a new origin.
func (e *Engine) SharePost(ctx context.Context, key string, side Side, postID string, attachmentIDs []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !validSide(side) || postID == "" {
		return ErrInvalid
	}
	ids := slices.Clone(attachmentIDs)
	slices.Sort(ids)
	for i, id := range ids {
		if id == "" || i > 0 && id == ids[i-1] {
			return ErrInvalid
		}
	}
	s, err := e.store.Load()
	if err != nil {
		return err
	}
	b, ok := s.Bindings[key]
	if !ok {
		return ErrInvalid
	}
	if _, err = e.get(ctx, side, recordID(b, side), b.Fields); err != nil {
		return err
	}
	if _, err = e.get(ctx, opposing(side), recordID(b, opposing(side)), b.Fields); err != nil {
		return err
	}
	for _, p := range b.SharedPosts {
		if p.Source == side && p.SourceID == postID {
			if slices.Equal(p.AttachmentIDs, ids) {
				return nil
			}
			return ErrConflict
		}
		if p.Source != side && (p.TargetID == postID || p.TargetID == "") {
			return ErrConflict
		}
	}
	adapter, err := e.threadBackend(side)
	if err != nil {
		return err
	}
	p, err := adapter.ReadShared(ctx, recordID(b, side), postID, ids)
	if err != nil {
		return err
	}
	fp, err := selectedFingerprint(p, postID, ids)
	if err != nil {
		return err
	}
	event, err := newEventID()
	if err != nil {
		return err
	}
	b.SharedPosts = append(b.SharedPosts, SharedPostBinding{Source: side, SourceID: postID, AttachmentIDs: ids, SourceRevision: p.Revision, Fingerprint: fp, EventID: event})
	return e.save(&s, key, b)
}

type ThreadReport struct {
	Selected, Copied, Pending int
	Paused                    bool
	LastSuccessMS             int64
	Blocked                   string
}

// PauseThreads leaves selections and pending event identities intact.
func (e *Engine) PauseThreads(key string, pause bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.store.Load()
	if err != nil {
		return err
	}
	b, ok := s.Bindings[key]
	if !ok {
		return ErrInvalid
	}
	b.ThreadPaused = pause
	return e.save(&s, key, b)
}

func threadReport(b Binding) ThreadReport {
	r := ThreadReport{Selected: len(b.SharedPosts), Paused: b.ThreadPaused, LastSuccessMS: b.ThreadLastSuccessMS, Blocked: b.ThreadBlocked}
	for _, p := range b.SharedPosts {
		if p.TargetID != "" {
			r.Copied++
		} else {
			r.Pending++
		}
	}
	return r
}
func (e *Engine) ThreadStatus(key string) (ThreadReport, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.store.Load()
	if err != nil {
		return ThreadReport{}, err
	}
	b, ok := s.Bindings[key]
	if !ok {
		return ThreadReport{}, ErrInvalid
	}
	return threadReport(b), nil
}

// ReconcileThreads revalidates both scopes and the exact selected source
// revision before any write, including a retry after an ambiguous response.
// Dry-run performs the same reads without mutating either side or checkpoint.
func (e *Engine) ReconcileThreads(ctx context.Context, key string, dryRun bool) (report ThreadReport, resultErr error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.store.Load()
	if err != nil {
		return ThreadReport{}, err
	}
	b, ok := s.Bindings[key]
	if !ok {
		return ThreadReport{}, ErrInvalid
	}
	if b.ThreadPaused {
		return threadReport(b), nil
	}
	if !dryRun {
		defer func() {
			if resultErr == nil {
				b.ThreadBlocked = ""
				b.ThreadLastSuccessMS = e.now().UnixMilli()
			} else {
				switch {
				case errors.Is(resultErr, ErrConflict):
					b.ThreadBlocked = "conflict"
				case errors.Is(resultErr, ErrUnavailable):
					b.ThreadBlocked = "scope_or_source_unavailable"
				case errors.Is(resultErr, ErrInvalid):
					b.ThreadBlocked = "invalid_shared_content"
				default:
					b.ThreadBlocked = "retry_pending"
				}
			}
			resultErr = errors.Join(resultErr, e.save(&s, key, b))
			report = threadReport(b)
		}()
	}
	for _, side := range []Side{Left, Right} {
		if _, err = e.get(ctx, side, recordID(b, side), b.Fields); err != nil {
			return threadReport(b), err
		}
	}
	for i, selected := range b.SharedPosts {
		if err = ctx.Err(); err != nil {
			return threadReport(b), err
		}
		if !validSide(selected.Source) {
			return threadReport(b), ErrInvalid
		}
		source, err := e.threadBackend(selected.Source)
		if err != nil {
			return threadReport(b), err
		}
		target, err := e.threadBackend(opposing(selected.Source))
		if err != nil {
			return threadReport(b), err
		}
		p, err := source.ReadShared(ctx, recordID(b, selected.Source), selected.SourceID, selected.AttachmentIDs)
		if err != nil {
			return threadReport(b), err
		}
		fp, err := selectedFingerprint(p, selected.SourceID, selected.AttachmentIDs)
		if err != nil {
			return threadReport(b), err
		}
		if fp != selected.Fingerprint || p.Revision != selected.SourceRevision {
			return threadReport(b), fmt.Errorf("%w: selected source post changed", ErrConflict)
		}
		targetCard := recordID(b, opposing(selected.Source))
		if selected.TargetID != "" {
			received, err := target.ReadShared(ctx, targetCard, selected.TargetID, selected.TargetAttachmentIDs)
			if err != nil {
				return threadReport(b), err
			}
			targetFP, err := selectedFingerprint(received, selected.TargetID, selected.TargetAttachmentIDs)
			if err != nil {
				return threadReport(b), err
			}
			if targetFP != selected.TargetFingerprint || received.Revision != selected.TargetRevision {
				return threadReport(b), fmt.Errorf("%w: mirrored target post changed", ErrConflict)
			}
			continue
		}
		if dryRun {
			continue
		}
		receipt, err := target.AppendShared(ctx, targetCard, selected.EventID, p)
		if err != nil {
			return threadReport(b), err
		}
		if receipt.ID == "" || receipt.Revision == "" || receipt.Private || receipt.Body != p.Body || len(receipt.Files) != len(p.Files) {
			return threadReport(b), ErrInvalid
		}
		ids := make([]string, len(receipt.Files))
		for j, f := range receipt.Files {
			ids[j] = f.ID
			if f.Name != p.Files[j].Name || f.SHA256 != p.Files[j].SHA256 {
				return threadReport(b), ErrInvalid
			}
		}
		targetFP, err := selectedFingerprint(receipt, receipt.ID, ids)
		if err != nil {
			return threadReport(b), err
		}
		b.SharedPosts[i].TargetFingerprint = targetFP
		b.SharedPosts[i].TargetAttachmentIDs = ids
		b.SharedPosts[i].TargetID = receipt.ID
		b.SharedPosts[i].TargetRevision = receipt.Revision
		if err = e.save(&s, key, b); err != nil {
			// Keep the last durable checkpoint; a retry uses the same event.
			b.SharedPosts[i] = selected
			return threadReport(b), err
		}
	}
	return threadReport(b), nil
}
