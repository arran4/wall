package reconcile

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
)

var errLost = errors.New("synthetic lost response")

type receipt struct {
	op       Operation
	snapshot Snapshot
}
type fixtureBackend struct {
	id                    string
	revision              int
	fields                Fields
	receipts              map[string]receipt
	writes, calls         int
	unavailable, loseNext bool
	beforeApply           func()
}

func fixture(id string) *fixtureBackend {
	return &fixtureBackend{id: id, revision: 1, fields: Fields{"title": "Original", "status": "inbox", "link": "", "local": "do not sync"}, receipts: map[string]receipt{}}
}
func (b *fixtureBackend) snapshot() Snapshot {
	return Snapshot{ID: b.id, Revision: strconv.Itoa(b.revision), Fields: maps.Clone(b.fields)}
}
func (b *fixtureBackend) edit(patch Fields) {
	for k, v := range patch {
		b.fields[k] = v
	}
	b.revision++
}
func (b *fixtureBackend) Get(_ context.Context, id string) (Snapshot, error) {
	if b.unavailable || id != b.id {
		return Snapshot{}, ErrUnavailable
	}
	return b.snapshot(), nil
}
func (b *fixtureBackend) Apply(_ context.Context, op Operation) (Snapshot, error) {
	b.calls++
	if b.unavailable || op.ID != b.id {
		return Snapshot{}, ErrUnavailable
	}
	if saved, ok := b.receipts[op.EventID]; ok {
		if !reflect.DeepEqual(saved.op, op) {
			return Snapshot{}, ErrInvalid
		}
		return saved.snapshot, nil
	}
	if b.beforeApply != nil {
		f := b.beforeApply
		b.beforeApply = nil
		f()
	}
	if op.ExpectedRevision != strconv.Itoa(b.revision) {
		return Snapshot{}, ErrConflict
	}
	b.edit(op.Patch)
	b.writes++
	s := b.snapshot()
	b.receipts[op.EventID] = receipt{op, s}
	if b.loseNext {
		b.loseNext = false
		return Snapshot{}, errLost
	}
	return s, nil
}
func privateDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}
func setup(t *testing.T) (*fixtureBackend, *fixtureBackend, FileStore, *Engine) {
	t.Helper()
	l, r := fixture("source-task"), fixture("wall-card")
	store := FileStore{Path: filepath.Join(privateDir(t), "state.json")}
	e := New(l, r, store)
	if err := e.Bind(context.Background(), "sample", l.id, r.id, []string{"title", "status", "link"}); err != nil {
		t.Fatal(err)
	}
	return l, r, store, e
}
func loadState(t *testing.T, store Store) State {
	t.Helper()
	s, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRoundTripIndependentChangesAndConflictingField(t *testing.T) {
	ctx := context.Background()
	l, r, store, e := setup(t)
	l.edit(Fields{"title": "Left title", "local": "left-only"})
	r.edit(Fields{"status": "blocked", "local": "right-only"})
	out, err := e.Batch(ctx, Left, "", "L1", []string{"sample"})
	if err != nil || !out.CursorAdvanced {
		t.Fatal(out, err)
	}
	s := loadState(t, store)
	want := Fields{"title": "Left title", "status": "blocked", "link": ""}
	if !reflect.DeepEqual(s.Bindings["sample"].Baseline, want) || s.Cursors[Left] != "L1" || l.fields["local"] != "left-only" || r.fields["local"] != "right-only" {
		t.Fatal(s, l.fields, r.fields)
	}
	if _, err = e.Batch(ctx, Left, "", "obsolete", []string{"sample"}); !errors.Is(err, ErrCursor) {
		t.Fatal("stale cursor", err)
	}
	out, err = e.Batch(ctx, Right, "", "R1", []string{"sample"})
	if err != nil || !out.CursorAdvanced || l.writes != 1 || r.writes != 1 {
		t.Fatal(out, err, l.writes, r.writes)
	}

	l.edit(Fields{"title": "Left divergent", "link": "https://example.test/task"})
	r.edit(Fields{"title": "Right divergent", "status": "done"})
	out, err = e.Batch(ctx, Left, "L1", "L2", []string{"sample"})
	if err != nil || out.CursorAdvanced {
		t.Fatal(out, err)
	}
	s = loadState(t, store)
	conflict := []Conflict{{Field: "title", Base: "Left title", Left: "Left divergent", Right: "Right divergent"}}
	if !reflect.DeepEqual(s.Bindings["sample"].Conflicts, conflict) || s.Cursors[Left] != "L1" || s.Cursors[Right] != "R1" || l.fields["status"] != "done" || r.fields["link"] != "https://example.test/task" || l.fields["title"] != "Left divergent" || r.fields["title"] != "Right divergent" {
		t.Fatal(s, l.fields, r.fields)
	}
	// The owner resolves the shared field deliberately on the other side.
	r.edit(Fields{"title": "Left divergent"})
	out, err = e.Batch(ctx, Left, "L1", "L2", []string{"sample"})
	if err != nil || !out.CursorAdvanced || len(loadState(t, store).Bindings["sample"].Conflicts) != 0 {
		t.Fatal(out, err)
	}
}
func TestDurablePendingLostResponseAndScopeLoss(t *testing.T) {
	ctx := context.Background()
	l, r, store, e := setup(t)
	l.edit(Fields{"title": "One"})
	r.loseNext = true
	out, err := e.Batch(ctx, Left, "", "C1", []string{"sample"})
	if !errors.Is(err, errLost) || out.CursorAdvanced || r.writes != 1 {
		t.Fatal(out, err, r.writes)
	}
	s := loadState(t, store)
	b := s.Bindings["sample"]
	if b.Pending == nil || b.Pending.Target != Right || b.Pending.Patch["title"] != "One" || b.Baseline["title"] != "Original" || s.Cursors[Left] != "" {
		t.Fatal(s)
	}
	eventID := b.Pending.EventID
	// Scope loss after an ambiguous write must not cause a replay or cursor
	// advance; keep both mapping and pending receipt for a later recovery.
	l.unavailable = true
	e = New(l, r, store)
	calls := r.calls
	out, err = e.Batch(ctx, Left, "", "C1", []string{"sample"})
	if !errors.Is(err, ErrUnavailable) || out.CursorAdvanced || r.calls != calls || loadState(t, store).Bindings["sample"].Pending.EventID != eventID {
		t.Fatal(out, err, r.calls)
	}
	l.unavailable = false
	out, err = e.Batch(ctx, Left, "", "C1", []string{"sample"})
	s = loadState(t, store)
	if err != nil || !out.CursorAdvanced || r.writes != 1 || r.calls != calls+1 || s.Bindings["sample"].Pending != nil || s.Bindings["sample"].Baseline["title"] != "One" || s.Cursors[Left] != "C1" {
		t.Fatal(out, err, s)
	}
	if _, ok := r.receipts[eventID]; !ok {
		t.Fatal("event ID was not reused")
	}
}
func TestStaleWriteReconcilesWithoutClobber(t *testing.T) {
	ctx := context.Background()
	l, r, store, e := setup(t)
	l.edit(Fields{"title": "Left changed"})
	r.beforeApply = func() { r.edit(Fields{"title": "Concurrent right"}) }
	out, err := e.Batch(ctx, Left, "", "C1", []string{"sample"})
	b := loadState(t, store).Bindings["sample"]
	if err != nil || out.CursorAdvanced || r.writes != 0 || b.Pending != nil || !reflect.DeepEqual(b.Conflicts, []Conflict{{Field: "title", Base: "Original", Left: "Left changed", Right: "Concurrent right"}}) {
		t.Fatal(out, err, b, r.fields)
	}
}
func TestMissingRecordCannotDeleteOrAdvance(t *testing.T) {
	ctx := context.Background()
	l, r, store, e := setup(t)
	l.edit(Fields{"title": "New"})
	r.unavailable = true
	out, err := e.Batch(ctx, Right, "", "R1", []string{"sample"})
	s := loadState(t, store)
	if !errors.Is(err, ErrUnavailable) || out.CursorAdvanced || r.calls != 0 || l.calls != 0 || s.Bindings["sample"].Baseline["title"] != "Original" || s.Cursors[Right] != "" {
		t.Fatal(out, err, s)
	}
	r.unavailable = false
	delete(r.fields, "title")
	out, err = e.Batch(ctx, Right, "", "R1", []string{"sample"})
	if !errors.Is(err, ErrInvalid) || out.CursorAdvanced || r.calls != 0 {
		t.Fatal(out, err)
	}
}

type failStore struct {
	Store
	fail bool
}

func (s *failStore) Save(v State) error {
	if s.fail {
		return errors.New("synthetic storage failure")
	}
	return s.Store.Save(v)
}
func TestCheckpointMustPrecedeMutation(t *testing.T) {
	ctx := context.Background()
	l, r, store, _ := setup(t)
	s := &failStore{Store: store, fail: true}
	e := New(l, r, s)
	l.edit(Fields{"title": "Changed"})
	out, err := e.Batch(ctx, Left, "", "C1", []string{"sample"})
	if err == nil || out.CursorAdvanced || r.calls != 0 || loadState(t, store).Bindings["sample"].Pending != nil {
		t.Fatal(out, err, r.calls)
	}
}
func TestExplicitBindingAndPrivateFile(t *testing.T) {
	ctx := context.Background()
	dir := privateDir(t)
	store := FileStore{Path: filepath.Join(dir, "state.json")}
	l, r := fixture("l"), fixture("r")
	e := New(l, r, store)
	l.edit(Fields{"title": "Initially divergent"})
	if err := e.Bind(ctx, "key", l.id, r.id, []string{"title"}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if len(loadState(t, store).Bindings) != 0 || l.calls+r.calls != 0 {
		t.Fatal("implicit import")
	}
	r.edit(Fields{"title": "Initially divergent"})
	if err := e.Bind(ctx, "key", l.id, r.id, []string{"title"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(store.Path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	l.edit(Fields{"title": "Changed again"})
	if err = e.Bind(ctx, "key", l.id, r.id, []string{"title"}); err != nil {
		t.Fatal(err)
	}
	if loadState(t, store).Bindings["key"].Baseline["title"] != "Initially divergent" {
		t.Fatal("rebinding reset baseline")
	}
	link := filepath.Join(dir, "symbolic.json")
	if err = os.Symlink(store.Path, link); err != nil {
		t.Fatal(err)
	}
	if _, err = (FileStore{Path: link}).Load(); !errors.Is(err, ErrInvalid) {
		t.Fatal("unsafe symlink accepted", err)
	}
	if err = os.Chmod(store.Path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Load(); !errors.Is(err, ErrInvalid) {
		t.Fatal("non-private file accepted", err)
	}
}

type nthFailStore struct {
	Store
	calls, failAt int
}

func (s *nthFailStore) Save(v State) error {
	s.calls++
	if s.calls == s.failAt {
		return errors.New("synthetic acknowledgment save failure")
	}
	return s.Store.Save(v)
}
func TestReceiptRecoveryAfterCheckpointSaveFailure(t *testing.T) {
	ctx := context.Background()
	l, r, store, _ := setup(t)
	l.edit(Fields{"title": "Changed"})
	wrapper := &nthFailStore{Store: store, failAt: 2}
	e := New(l, r, wrapper)
	out, err := e.Batch(ctx, Left, "", "C1", []string{"sample"})
	s := loadState(t, store)
	if err == nil || out.CursorAdvanced || r.writes != 1 || s.Bindings["sample"].Pending == nil || s.Cursors[Left] != "" {
		t.Fatal(out, err, s, r.writes)
	}
	key := s.Bindings["sample"].Pending.EventID
	e = New(l, r, store)
	out, err = e.Batch(ctx, Left, "", "C1", []string{"sample"})
	s = loadState(t, store)
	if err != nil || !out.CursorAdvanced || r.writes != 1 || s.Bindings["sample"].Pending != nil || s.Cursors[Left] != "C1" {
		t.Fatal(out, err, s, r.writes)
	}
	if _, ok := r.receipts[key]; !ok {
		t.Fatal("lost receipt key")
	}
}

func TestCancelledOrUnknownBatchDoesNotAdvance(t *testing.T) {
	l, r, store, e := setup(t)
	l.edit(Fields{"title": "Changed"})
	ctx := context.Background()
	if _, err := e.Batch(ctx, Left, "", "C1", []string{"sample", "unknown"}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := e.Batch(cancelled, Left, "", "C1", nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if r.calls != 0 || loadState(t, store).Cursors[Left] != "" {
		t.Fatal("unexpected write or cursor advance")
	}
}
