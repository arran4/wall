package wall

import (
	"errors"
	"testing"
)

func testReadCursor(t *testing.T, s *Store, actor, card string) int64 {
	t.Helper()
	var n int64
	if e := s.db.QueryRow("SELECT COALESCE((SELECT last_post FROM reads WHERE actor=? AND card_id=?),0)", actor, card).Scan(&n); e != nil {
		t.Fatal(e)
	}
	return n
}
func ackBool(v bool) *bool { return &v }

func TestAppendAcknowledgementWatermarkAndScope(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "Agent A", "project:test")
	b, _ := agent(t, s, "Agent B", "project:test")
	c := relationPut(t, s, "Workstream", "inbox", "project:test")
	observed, e := s.Append(owner, c.ID, "First task", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	// A message arrives after the agent last observed the thread.
	newer, e := s.Append(owner, c.ID, "Newer task", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	private, e := s.Append(b, c.ID, "Other agent private", true, nil)
	if e != nil {
		t.Fatal(e)
	}
	ack := AppendAcknowledgement{ReadThroughPost: &observed.ID}
	first, e := s.AppendEventAcknowledging(a, c.ID, "Acknowledged first task", false, nil, "reply:1", false, ack)
	if e != nil || first.AcknowledgedThroughPost == nil || *first.AcknowledgedThroughPost != observed.ID {
		t.Fatal(first, e)
	}
	if got := testReadCursor(t, s, a.ID, c.ID); got != observed.ID {
		t.Fatal(got)
	}
	thread, e := s.Get(a, c.ID, 0, 100)
	if e != nil || !thread.Card.Unread || thread.Card.Status != "inbox" || thread.Posts[0].Done || thread.Posts[1].Done {
		t.Fatal("newer task was cleared or resolved", thread, e)
	}
	if got := testReadCursor(t, s, owner.ID, c.ID); got != 0 {
		t.Fatal("owner cursor mutated", got)
	}
	betaCursor := testReadCursor(t, s, b.ID, c.ID)
	if got := betaCursor; got != newer.ID {
		t.Fatal("beta cursor incorrectly changed", got)
	}
	// Exact retry never advances the cursor, and reusing an event with a
	// different watermark is a conflict rather than a second acknowledgement.
	next, e := s.Append(owner, c.ID, "Another task", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	retry, e := s.AppendEventAcknowledging(a, c.ID, "Acknowledged first task", false, nil, "reply:1", false, ack)
	if e != nil || retry.ID != first.ID || retry.AcknowledgedThroughPost == nil || *retry.AcknowledgedThroughPost != observed.ID || testReadCursor(t, s, a.ID, c.ID) != observed.ID {
		t.Fatal(retry, e)
	}
	if _, e = s.AppendEventAcknowledging(a, c.ID, "Acknowledged first task", false, nil, "reply:1", false, AppendAcknowledgement{ReadThroughPost: &newer.ID}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if _, e = s.AppendEventAcknowledging(a, c.ID, "Hidden watermark", false, nil, "hidden", false, AppendAcknowledgement{ReadThroughPost: &private.ID}); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	other := relationPut(t, s, "Other", "inbox", "project:test")
	wrong, e := s.Append(owner, other.ID, "Other task", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.AppendEventAcknowledging(a, c.ID, "Wrong scope", false, nil, "wrong", false, AppendAcknowledgement{ReadThroughPost: &wrong.ID}); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	if _, e = s.AppendEventAcknowledging(a, c.ID, "Conflicting options", false, nil, "contradict", false, AppendAcknowledgement{AcknowledgePriorPosts: ackBool(false), ReadThroughPost: &next.ID}); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	optOut, e := s.AppendEventAcknowledging(a, c.ID, "Without reading", false, nil, "optout", false, AppendAcknowledgement{AcknowledgePriorPosts: ackBool(false)})
	if e != nil || optOut.AcknowledgedThroughPost != nil || testReadCursor(t, s, a.ID, c.ID) != observed.ID {
		t.Fatal(optOut, e)
	}
	// An omitted watermark acknowledges only the prior visible boundary,
	// including this agent's own prior comments, never the newly created one.
	hidden, e := s.Append(b, c.ID, "Newest private for beta", true, nil)
	if e != nil {
		t.Fatal(e)
	}
	def, e := s.AppendEventAcknowledging(a, c.ID, "Default read", false, nil, "default", false, AppendAcknowledgement{})
	if e != nil || def.AcknowledgedThroughPost == nil || *def.AcknowledgedThroughPost != optOut.ID || testReadCursor(t, s, a.ID, c.ID) != optOut.ID || hidden.ID >= def.ID {
		t.Fatal(def, e)
	}
	ownerRead, e := s.AppendEventAcknowledging(owner, c.ID, "Owner reply", false, nil, "owner", false, AppendAcknowledgement{})
	if e != nil || ownerRead.AcknowledgedThroughPost != nil || testReadCursor(t, s, owner.ID, c.ID) != 0 {
		t.Fatal(ownerRead, e)
	}
}

func TestAppendAcknowledgementZeroAndTransactionalReceipt(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "Agent", "project:test")
	c := relationPut(t, s, "Workstream", "inbox", "project:test")
	if _, e := s.Append(owner, c.ID, "Task", false, nil); e != nil {
		t.Fatal(e)
	}
	zero := int64(0)
	p, e := s.AppendEventAcknowledging(a, c.ID, "No prior read", false, nil, "empty", false, AppendAcknowledgement{ReadThroughPost: &zero})
	if e != nil || p.AcknowledgedThroughPost == nil || *p.AcknowledgedThroughPost != 0 || testReadCursor(t, s, a.ID, c.ID) != 0 {
		t.Fatal(p, e)
	}
	if _, e = s.db.Exec("CREATE TRIGGER fail_ack_receipt BEFORE INSERT ON mutation_receipts WHEN NEW.event_id='atomic' BEGIN SELECT RAISE(ABORT,'fixture'); END"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.AppendEventAcknowledging(a, c.ID, "Receipt failure", false, nil, "atomic", false, AppendAcknowledgement{}); e == nil {
		t.Fatal("receipt failure accepted")
	}
	thread, e := s.Get(a, c.ID, 0, 10)
	if e != nil || len(thread.Posts) != 2 || testReadCursor(t, s, a.ID, c.ID) != 0 {
		t.Fatal("post or cursor survived failure", thread, e)
	}
}
