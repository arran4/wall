package wall

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestScheduledRecipientIsDurablePrivateAndAtomic(t *testing.T) {
	s, now := newStore(t)
	a, _ := agent(t, s, "A", "project:scheduled-route")
	b, _ := agent(t, s, "B", "project:scheduled-route")
	c, e := s.PutWithInitialPostKind(a, Put{Title: "Return recipient", Namespace: "project:scheduled-route", ExternalID: "return", Tags: []string{"project:scheduled-route"}, NextActor: NextOwner}, "Review", CommentAction)
	if e != nil {
		t.Fatal(e)
	}
	in := ScheduleInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: "named-return", DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: NextAssignedAgent}, ReturnAgent: b.ID}
	if _, e = s.ScheduleCard(a, in); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	x, e := s.ScheduleCard(owner, in)
	if e != nil {
		t.Fatal(e)
	}
	if x.Card.Status != "scheduled" || x.Card.NextActor != NextOwner || x.Card.Assignment.AgentID != a.ID || x.Card.Schedule.ReturnAgent != b.ID {
		t.Fatal(x.Card)
	}
	y, e := s.ScheduleCard(owner, in)
	if e != nil || x.TimerID != y.TimerID {
		t.Fatal(y, e)
	}
	in2 := in
	in2.ReturnAgent = a.ID
	if _, e = s.ScheduleCard(owner, in2); !errors.Is(e, errMutationEventConflict) {
		t.Fatal(e)
	}
	// A presently assigned writer cannot replace or cancel the owner's exact future destination.
	replacement := ScheduleInput{CardID: c.ID, ExpectedRevision: x.Card.Revision, EventID: "override", DueMS: now.Add(2 * time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: NextOwner}}
	if _, e = s.ScheduleCard(a, replacement); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if _, e = s.CancelSchedule(a, CancelScheduleInput{CardID: c.ID, ExpectedRevision: x.Card.Revision, EventID: "cancel"}); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	inbox := "inbox"
	if _, e = s.Update(a, Update{ID: c.ID, ExpectedRevision: &x.Card.Revision, EventID: "reroute", Status: &inbox}); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	scoped, e := s.Get(a, c.ID, 0, 100)
	if e != nil || scoped.Card.Schedule.ReturnAgent != "" {
		t.Fatal(scoped, e)
	}
	named, e := s.Get(b, c.ID, 0, 100)
	if e != nil || named.Card.Schedule.ReturnAgent != b.ID {
		t.Fatal(named, e)
	}
	list, e := s.ListTimedActions(a, c.ID, 10)
	if e != nil || len(list) != 1 || list[0].ReturnAgent != "" {
		t.Fatal(list, e)
	}
	audit, e := s.TimerAudit(owner, 10)
	if e != nil || len(audit) != 0 {
		t.Fatal(audit, e)
	}
	*now = now.Add(time.Hour)
	ids, e := s.ProcessDueTimers(10)
	if e != nil || len(ids) != 1 || ids[0] != c.ID {
		t.Fatal(ids, e)
	}
	after := relationGet(t, s, c.ID)
	if after.Status != "inbox" || after.NextActor != NextAssignedAgent || after.Assignment.AgentID != b.ID || after.ClaimPending || after.Revision != x.Card.Revision+1 {
		t.Fatal(after)
	}
	if ids, e = s.ProcessDueTimers(10); e != nil || len(ids) != 0 {
		t.Fatal(ids, e)
	}
	// Old timer JSON payload is unchanged, and exact old schema still decodes.
	legacy, _ := json.Marshal(in.Action)
	typed, _ := json.Marshal(timedActionPayload{RelationAction: in.Action})
	if string(legacy) != string(typed) {
		t.Fatal(string(legacy), string(typed))
	}
	var payload timedActionPayload
	if e = json.Unmarshal(legacy, &payload); e != nil || payload.ReturnAgent != "" || payload.NextActor != NextAssignedAgent {
		t.Fatal(payload, e)
	}
}

func TestScheduledRecipientFirstAvailableAndRevokedReview(t *testing.T) {
	s, now := newStore(t)
	a, _ := agent(t, s, "A", "project:timed-offer")
	b, _ := agent(t, s, "B", "project:timed-offer")
	makeCard := func(ext string) Card {
		t.Helper()
		c, e := s.PutWithInitialPostKind(a, Put{Title: ext, Namespace: "project:timed-offer", ExternalID: ext, Tags: []string{"project:timed-offer"}, NextActor: NextOwner}, "Review", CommentAction)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	offer, revoked := makeCard("offer"), makeCard("revoked")
	schedule := func(c Card, recipient string) ScheduleReceipt {
		t.Helper()
		x, e := s.ScheduleCard(owner, ScheduleInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: "schedule-" + c.ID, DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: NextAssignedAgent}, ReturnAgent: recipient})
		if e != nil {
			t.Fatal(e)
		}
		return x
	}
	x := schedule(offer, firstAvailableAgent)
	if x.Card.ClaimPending {
		t.Fatal("claim published before wake")
	}
	// Two agents remain eligible, so early return creates the offer only now.
	early, e := s.CancelSchedule(owner, CancelScheduleInput{CardID: offer.ID, ExpectedRevision: x.Card.Revision, EventID: "return-now", ReturnNow: true})
	if e != nil || !early.ClaimPending || early.Assignment != nil || early.Status != "inbox" || early.NextActor != NextNone {
		t.Fatal(early, e)
	}
	z := schedule(revoked, b.ID)
	if e = s.Revoke(b.ID); e != nil {
		t.Fatal(e)
	}
	*now = now.Add(time.Hour)
	ids, e := s.ProcessDueTimers(10)
	if e != nil || len(ids) != 1 || ids[0] != revoked.ID {
		t.Fatal(ids, e)
	}
	after := relationGet(t, s, revoked.ID)
	if after.Status != "scheduled" || after.Schedule.State != "needs_review" || after.Assignment.AgentID != a.ID || after.Schedule.ReturnAgent != b.ID || after.ClaimPending {
		t.Fatal(after)
	}
	audit, e := s.TimerAudit(owner, 10)
	if e != nil || len(audit) != 1 || audit[0].TimerID != z.TimerID || audit[0].ReturnAgent != b.ID {
		t.Fatal(audit, e)
	}
}

func TestNamedScheduleReplyReceiptUsesSignedRecipient(t *testing.T) {
	s, now := newStore(t)
	a, _ := agent(t, s, "A", "project:scheduled-reply")
	b, _ := agent(t, s, "B", "project:scheduled-reply")
	c, e := s.PutWithInitialPostKind(a, Put{Title: "Schedule reply", Namespace: "project:scheduled-reply", ExternalID: "signed", Tags: []string{"project:scheduled-reply"}, NextActor: NextOwner}, "Review", CommentInformation)
	if e != nil {
		t.Fatal(e)
	}
	prefs, e := readScheduleSettings(s.db, owner)
	if e != nil {
		t.Fatal(e)
	}
	conf := scheduleConfirmation{CardID: c.ID, Revision: c.Revision, DueMS: now.Add(time.Hour).UnixMilli(), PreferenceVersion: prefs.Version, Zone: prefs.Zone.String(), Status: "inbox", Actor: NextAssignedAgent, ReturnAgent: b.ID, RecipientLabel: "B"}
	token, e := signSchedule(s.db, conf)
	if e != nil {
		t.Fatal(e)
	}
	verified, e := verifySchedule(s.db, token)
	if e != nil || verified.ReturnAgent != b.ID {
		t.Fatal(verified, e)
	}
	meta := PostMetadata{Kind: CommentInformation, ReplyDisposition: ReplySchedule, ExpectedRevision: &c.Revision, ReplySchedule: &verified}
	post, e := s.appendBrowserReply(c.ID, "Verify later", "signed-reply", meta, nil, DefaultAttachmentLimits())
	if e != nil || post.ScheduleTimerID == "" {
		t.Fatal(post, e)
	}
	after := relationGet(t, s, c.ID)
	if after.Status != "scheduled" || after.Schedule.ReturnAgent != b.ID || after.NextActor != NextOwner || after.Assignment.AgentID != a.ID {
		t.Fatal(after)
	}
	retry, e := s.appendBrowserReply(c.ID, "Verify later", "signed-reply", meta, nil, DefaultAttachmentLimits())
	if e != nil || retry.ID != post.ID || retry.ScheduleTimerID != post.ScheduleTimerID {
		t.Fatal(retry, e)
	}
	verified.ReturnAgent = a.ID
	if _, e = s.appendBrowserReply(c.ID, "Verify later", "signed-reply", meta, nil, DefaultAttachmentLimits()); !errors.Is(e, errMutationEventConflict) {
		t.Fatal(e)
	}
}

func TestAccessTagRenamePreservesScheduledRecipient(t *testing.T) {
	s, now := newStore(t)
	const from = "project:rename-scheduled-route"
	const to = "project:renamed-scheduled-route"
	a, _ := agent(t, s, "A", from)
	b, _ := agent(t, s, "B", from)
	var timers []ScheduleReceipt
	for _, recipient := range []string{b.ID, firstAvailableAgent} {
		c, e := s.PutWithInitialPostKind(a, Put{Title: recipient, Namespace: from, ExternalID: recipient, Tags: []string{from}, NextActor: NextOwner}, "Review", CommentInformation)
		if e != nil {
			t.Fatal(e)
		}
		x, e := s.ScheduleCard(owner, ScheduleInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: "schedule-" + c.ID, DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: NextAssignedAgent}, ReturnAgent: recipient})
		if e != nil {
			t.Fatal(e)
		}
		timers = append(timers, x)
	}
	preview, e := s.PreviewAccessTagRename(owner, from, to)
	if e != nil || len(preview.Blockers) != 0 {
		t.Fatal(preview, e)
	}
	// Unknown action fields must still block tag rename, even in historical timers.
	var raw string
	if e = s.db.QueryRow("SELECT action_json FROM timed_actions WHERE id=?", timers[0].TimerID).Scan(&raw); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("UPDATE timed_actions SET action_json=json_set(action_json,'$.unknown_tag','project:unknown') WHERE id=?", timers[0].TimerID); e != nil {
		t.Fatal(e)
	}
	if blocked, e := s.PreviewAccessTagRename(owner, from, to); e != nil || len(blocked.Blockers) == 0 {
		t.Fatal(blocked, e)
	}
	if _, e = s.db.Exec("UPDATE timed_actions SET action_json=? WHERE id=?", raw, timers[0].TimerID); e != nil {
		t.Fatal(e)
	}
	preview, e = s.PreviewAccessTagRename(owner, from, to)
	if e != nil || len(preview.Blockers) != 0 {
		t.Fatal(preview, e)
	}
	if e = s.RenameAccessTag(owner, from, to, preview.Snapshot); e != nil {
		t.Fatal(e)
	}
	var afterRaw string
	if e = s.db.QueryRow("SELECT action_json FROM timed_actions WHERE id=?", timers[0].TimerID).Scan(&afterRaw); e != nil || afterRaw != raw {
		t.Fatal(afterRaw, e)
	}
	*now = now.Add(time.Hour)
	if ids, e := s.ProcessDueTimers(10); e != nil || len(ids) != 2 {
		t.Fatal(ids, e)
	}
	named := relationGet(t, s, timers[0].Card.ID)
	if named.Status != "inbox" || named.Assignment == nil || named.Assignment.AgentID != b.ID || named.Assignment.Tag != to || named.NextActor != NextAssignedAgent {
		t.Fatal(named)
	}
	offer := relationGet(t, s, timers[1].Card.ID)
	if offer.Status != "inbox" || !offer.ClaimPending || offer.NextActor != NextNone {
		t.Fatal(offer)
	}
}
