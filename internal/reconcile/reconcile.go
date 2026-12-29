// Package reconcile implements a small, transport-independent parallel-task
// reconciler. It is deliberately not a connector, importer, or deletion engine.
package reconcile

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	ErrUnavailable = errors.New("record unavailable or outside authorized scope")
	ErrConflict    = errors.New("revision conflict")
	ErrInvalid     = errors.New("invalid reconciliation input or snapshot")
	ErrCursor      = errors.New("checkpoint changed")
	ErrRetry       = errors.New("reconciliation retry limit reached")
)

type Side string

const (
	Left  Side = "left"
	Right Side = "right"
)

// Fields contains explicit normalized values for selected shared fields. A
// source that cannot represent a field must omit it; absence is not empty.
type Fields map[string]string

type Snapshot struct {
	ID       string
	Revision string
	Fields   Fields
}

type Operation struct {
	EventID          string `json:"event_id"`
	Target           Side   `json:"target"`
	ID               string `json:"id"`
	ExpectedRevision string `json:"expected_revision"`
	Patch            Fields `json:"patch"`
}

// Backend is implemented by an explicitly authorized source adapter. Apply
// must conditionally mutate only Patch and durably deduplicate EventID before
// checking ExpectedRevision on a replay. ErrConflict guarantees no mutation;
// an ambiguous transport failure must not be reported as ErrConflict.
// An identical retry returns the original successful snapshot.
type Backend interface {
	Get(context.Context, string) (Snapshot, error)
	Apply(context.Context, Operation) (Snapshot, error)
}

type Conflict struct {
	Field string `json:"field"`
	Base  string `json:"base"`
	Left  string `json:"left"`
	Right string `json:"right"`
}
type Binding struct {
	SharedPosts         []SharedPostBinding `json:"shared_posts,omitempty"`
	ThreadPaused        bool                `json:"thread_paused,omitempty"`
	ThreadLastSuccessMS int64               `json:"thread_last_success_ms,omitempty"`
	ThreadBlocked       string              `json:"thread_blocked,omitempty"`
	LeftID              string              `json:"left_id"`
	RightID             string              `json:"right_id"`
	Fields              []string            `json:"fields"`
	Baseline            Fields              `json:"baseline"`
	LeftRevision        string              `json:"left_revision"`
	RightRevision       string              `json:"right_revision"`
	Pending             *Operation          `json:"pending,omitempty"`
	Conflicts           []Conflict          `json:"conflicts,omitempty"`
	Blocked             string              `json:"blocked,omitempty"`
	LastSuccessMS       int64               `json:"last_success_ms,omitempty"`
}
type State struct {
	Version  int                `json:"version"`
	Bindings map[string]Binding `json:"bindings"`
	Cursors  map[Side]string    `json:"cursors"`
}

func newState() State {
	return State{Version: 1, Bindings: map[string]Binding{}, Cursors: map[Side]string{}}
}

// Store must persist the complete state atomically; a failed save stops
// reconciliation. A state path belongs to one adapter writer.
type Store interface {
	Load() (State, error)
	Save(State) error
}

type Engine struct {
	mu          sync.Mutex
	left, right Backend
	store       Store
	now         func() time.Time
}

func New(left, right Backend, store Store) *Engine {
	return &Engine{left: left, right: right, store: store, now: time.Now}
}

func (e *Engine) backend(side Side) Backend {
	if side == Left {
		return e.left
	}
	return e.right
}
func validSide(side Side) bool { return side == Left || side == Right }

func normalizeNames(names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, ErrInvalid
	}
	out := slices.Clone(names)
	slices.Sort(out)
	for i, name := range out {
		if name == "" || strings.TrimSpace(name) != name || i > 0 && name == out[i-1] {
			return nil, ErrInvalid
		}
	}
	return out, nil
}
func validateSnapshot(s Snapshot, id string, fields []string) error {
	if s.ID != id || s.Revision == "" {
		return ErrInvalid
	}
	for _, name := range fields {
		if _, ok := s.Fields[name]; !ok {
			return fmt.Errorf("%w: selected field missing", ErrInvalid)
		}
	}
	return nil
}
func (e *Engine) get(ctx context.Context, side Side, id string, names []string) (Snapshot, error) {
	s, err := e.backend(side).Get(ctx, id)
	if err != nil {
		return Snapshot{}, err
	}
	return s, validateSnapshot(s, id, names)
}

// Bind explicitly pairs two existing records with a matching baseline. It
// never creates records, resets an existing baseline, or chooses a winner
// when the initial fields differ.
func (e *Engine) Bind(ctx context.Context, key, leftID, rightID string, fields []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if key == "" || leftID == "" || rightID == "" {
		return ErrInvalid
	}
	names, err := normalizeNames(fields)
	if err != nil {
		return err
	}
	s, err := e.store.Load()
	if err != nil {
		return err
	}
	if existing, ok := s.Bindings[key]; ok {
		if existing.LeftID == leftID && existing.RightID == rightID && slices.Equal(existing.Fields, names) {
			return nil
		}
		return ErrConflict
	}
	for _, b := range s.Bindings {
		if b.LeftID == leftID || b.RightID == rightID {
			return ErrConflict
		}
	}
	l, err := e.get(ctx, Left, leftID, names)
	if err != nil {
		return err
	}
	r, err := e.get(ctx, Right, rightID, names)
	if err != nil {
		return err
	}
	b := Binding{LeftID: leftID, RightID: rightID, Fields: names, Baseline: Fields{}, LeftRevision: l.Revision, RightRevision: r.Revision, LastSuccessMS: e.now().UnixMilli()}
	for _, name := range names {
		if l.Fields[name] != r.Fields[name] {
			return ErrConflict
		}
		b.Baseline[name] = l.Fields[name]
	}
	s.Bindings[key] = b
	return e.store.Save(s)
}

type Result struct {
	Conflicts []Conflict
	Blocked   string
	Pending   bool
}

func result(b Binding) Result {
	return Result{Conflicts: b.Conflicts, Blocked: b.Blocked, Pending: b.Pending != nil}
}

func (e *Engine) save(s *State, key string, b Binding) error {
	s.Bindings[key] = b
	return e.store.Save(*s)
}
func (e *Engine) block(s *State, key string, b Binding, reason string, err error) (Result, error) {
	b.Blocked = reason
	return result(b), errors.Join(err, e.save(s, key, b))
}
func newEventID() (string, error) {
	var b [16]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}

func (e *Engine) Reconcile(ctx context.Context, key string) (Result, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.store.Load()
	if err != nil {
		return Result{}, err
	}
	return e.reconcile(ctx, &s, key)
}
func (e *Engine) reconcile(ctx context.Context, s *State, key string) (Result, error) {
	b, ok := s.Bindings[key]
	if !ok || b.LeftID == "" || b.RightID == "" || b.Baseline == nil {
		return Result{}, ErrInvalid
	}
	names, err := normalizeNames(b.Fields)
	if err != nil || !slices.Equal(names, b.Fields) {
		return Result{}, ErrInvalid
	}
	for _, name := range names {
		if _, ok := b.Baseline[name]; !ok {
			return Result{}, ErrInvalid
		}
	}
	// Bound work even if an independent writer continually changes a side.
	for range 12 {
		if err := ctx.Err(); err != nil {
			return result(b), err
		}
		l, err := e.get(ctx, Left, b.LeftID, b.Fields)
		if err != nil {
			return e.block(s, key, b, "left_read_blocked", err)
		}
		r, err := e.get(ctx, Right, b.RightID, b.Fields)
		if err != nil {
			return e.block(s, key, b, "right_read_blocked", err)
		}
		b.LeftRevision, b.RightRevision = l.Revision, r.Revision
		b.Blocked = ""
		if b.Pending != nil {
			// Check both scopes before replay. A lost response is recovered
			// with the exact persisted event/key, not a new unconditional write.
			op := *b.Pending
			targetID := b.RightID
			if op.Target == Left {
				targetID = b.LeftID
			}
			if !validSide(op.Target) || op.ID != targetID || op.EventID == "" || op.ExpectedRevision == "" || len(op.Patch) == 0 {
				return e.block(s, key, b, "pending_invalid", ErrInvalid)
			}
			for name := range op.Patch {
				if !slices.Contains(b.Fields, name) {
					return e.block(s, key, b, "pending_invalid", ErrInvalid)
				}
			}
			request := op
			request.Patch = maps.Clone(op.Patch)
			applied, err := e.backend(op.Target).Apply(ctx, request)
			if errors.Is(err, ErrConflict) {
				// Only a definitive no-mutation conflict permits discarding
				// the pending operation and re-reading both current revisions.
				b.Pending = nil
				if err = e.save(s, key, b); err != nil {
					return result(b), err
				}
				continue
			}
			if err != nil {
				return e.block(s, key, b, "pending_apply_blocked", err)
			}
			if err = validateSnapshot(applied, op.ID, b.Fields); err != nil {
				return e.block(s, key, b, "pending_invalid_response", err)
			}
			for name, want := range op.Patch {
				if applied.Fields[name] != want {
					return e.block(s, key, b, "pending_invalid_response", ErrInvalid)
				}
			}
			for name, want := range op.Patch {
				b.Baseline[name] = want
			}
			b.Pending = nil
			if err = e.save(s, key, b); err != nil {
				// The previous durable state still contains the pending
				// receipt key if this save did not commit.
				return result(b), err
			}
			continue
		}

		leftPatch, rightPatch := Fields{}, Fields{}
		b.Conflicts = []Conflict{}
		for _, name := range b.Fields {
			base, ok := b.Baseline[name]
			if !ok {
				return e.block(s, key, b, "baseline_invalid", ErrInvalid)
			}
			lv, rv := l.Fields[name], r.Fields[name]
			switch {
			case lv == rv:
				b.Baseline[name] = lv
			case lv == base:
				leftPatch[name] = rv
			case rv == base:
				rightPatch[name] = lv
			default:
				b.Conflicts = append(b.Conflicts, Conflict{Field: name, Base: base, Left: lv, Right: rv})
			}
		}
		var op Operation
		switch {
		case len(leftPatch) != 0:
			op = Operation{Target: Left, ID: b.LeftID, ExpectedRevision: l.Revision, Patch: leftPatch}
		case len(rightPatch) != 0:
			op = Operation{Target: Right, ID: b.RightID, ExpectedRevision: r.Revision, Patch: rightPatch}
		default:
			if len(b.Conflicts) == 0 {
				b.LastSuccessMS = e.now().UnixMilli()
			}
			return result(b), e.save(s, key, b)
		}
		op.EventID, err = newEventID()
		if err != nil {
			return result(b), err
		}
		b.Pending = &op
		// Persist the precise operation before any external mutation.
		if err = e.save(s, key, b); err != nil {
			return result(b), err
		}
	}
	return e.block(s, key, b, "retry_limit", ErrRetry)
}

type BatchResult struct {
	Results        map[string]Result
	CursorAdvanced bool
}

// Batch reconciles explicitly selected existing mappings for one source page.
// from and next are opaque source-provided checkpoints. Cursor advances only
// after every mapping has converged; conflict or missing scope leaves it alone.
// The caller must never turn a resnapshot's absent IDs into deletions.
func (e *Engine) Batch(ctx context.Context, side Side, from, next string, keys []string) (BatchResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := BatchResult{Results: map[string]Result{}}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if !validSide(side) || next == "" {
		return out, ErrInvalid
	}
	s, err := e.store.Load()
	if err != nil {
		return out, err
	}
	if s.Cursors[side] != from {
		return out, ErrCursor
	}
	for _, key := range keys {
		if _, ok := s.Bindings[key]; !ok {
			return out, ErrInvalid
		}
	}
	converged := true
	for _, key := range keys {
		if _, ok := out.Results[key]; ok {
			continue
		}
		r, err := e.reconcile(ctx, &s, key)
		out.Results[key] = r
		if err != nil {
			return out, err
		}
		if len(r.Conflicts) != 0 || r.Blocked != "" || r.Pending {
			converged = false
		}
	}
	if !converged {
		return out, nil
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	s.Cursors[side] = next
	if err = e.store.Save(s); err != nil {
		return out, err
	}
	out.CursorAdvanced = true
	return out, nil
}
