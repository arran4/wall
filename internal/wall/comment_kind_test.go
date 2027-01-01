package wall

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestActionableCompletionAndLegacyHistory(t *testing.T) {
	s, now := newStore(t)
	p, _ := agent(t, s, "ChatGPT", "project:test")
	c := relationPut(t, s, "Workstream", "inbox", "project:test")
	legacy, e := s.Append(p, c.ID, "Old unresolved context", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	action, e := s.AppendEventWithMetadata(p, c.ID, "Merge specific PR", false, nil, "action:1", PostMetadata{Kind: CommentAction})
	if e != nil || action.Done {
		t.Fatal(action, e)
	}
	if _, e = s.Update(owner, Update{ID: c.ID, Status: ptrComment("done")}); !errors.Is(e, ErrOpenActions) {
		t.Fatal("premature card completion", e)
	}
	if e = s.SetPostDone(p, c.ID, action.ID, true); !errors.Is(e, ErrInvalid) {
		t.Fatal("completion without evidence accepted", e)
	}
	*now = now.Add(2 * time.Minute)
	evidence := "Provider confirmed exact PR merged"
	if e = s.SetPostDoneWithEvidence(p, c.ID, action.ID, true, evidence); e != nil {
		t.Fatal(e)
	}
	thread, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || thread.Card.Status != "inbox" || thread.Card.OpenActions != 0 || thread.Card.OpenLegacyComments != 1 {
		t.Fatal("legacy history was silently completed", thread, e)
	}
	closed := thread.Posts[1]
	if !closed.Done || closed.ResolvedAt != now.UnixMilli() || closed.ResolvedAt == closed.Created || closed.ResolvedBy != p.ID || closed.ResolvedEvidence != evidence || closed.ResolvedDisplayAuthor != "agent:ChatGPT" {
		t.Fatal(closed)
	}
	if e = s.SetPostDone(owner, c.ID, legacy.ID, true); e != nil {
		t.Fatal(e)
	}
	if got := relationGet(t, s, c.ID); got.Status != "inbox" || got.OpenActions != 0 || got.OpenLegacyComments != 0 {
		t.Fatal("resolved comments implicitly closed card", got)
	}
	if _, e = s.Update(owner, Update{ID: c.ID, Status: ptrComment("done")}); e != nil {
		t.Fatal(e)
	}
	info, e := s.AppendEventWithMetadata(p, c.ID, "CI status", false, nil, "info:1", PostMetadata{Kind: CommentInformation})
	if e != nil || info.Done {
		t.Fatal(info, e)
	}
	summaryMeta := PostMetadata{Kind: CommentSummary, SourceRefs: []string{"source:chat-message1", "https://github.com/example/repo/pull/1"}}
	summary, e := s.AppendEventWithMetadata(p, c.ID, "User merged PR after review", false, nil, "summary:1", summaryMeta)
	if e != nil || summary.Done || summary.Author == "agent:ChatGPT" || summary.DisplayAuthor != "agent:ChatGPT" {
		t.Fatal(summary, e)
	}
	retry, e := s.AppendEventWithMetadata(p, c.ID, summary.Body, false, nil, "summary:1", summaryMeta)
	if e != nil || retry.ID != summary.ID {
		t.Fatal(retry, e)
	}
	if _, e = s.AppendEventWithMetadata(p, c.ID, "different", false, nil, "summary:1", summaryMeta); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if e = s.SetPostDoneWithEvidence(p, c.ID, summary.ID, true, "not a task"); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	thread, e = s.Get(owner, c.ID, 0, 100)
	if e != nil || thread.Card.Status != "done" || len(thread.Posts) != 4 || thread.Posts[2].Folded || thread.Posts[3].Folded || thread.Posts[2].Done || thread.Posts[3].Done {
		t.Fatal(thread, e)
	}
	if e := s.MarkPresented(owner, c.ID, []int64{info.ID}); e != nil {
		t.Fatal(e)
	}
	seenInfo, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || !seenInfo.Posts[2].Folded {
		t.Fatal(seenInfo, e)
	}
	action2, e := s.AppendEventWithMetadata(p, c.ID, "Install release", false, nil, "action:2", PostMetadata{Kind: CommentAction})
	if e != nil {
		t.Fatal(e)
	}
	if got := relationGet(t, s, c.ID); got.Status != "inbox" || got.OpenActions != 1 {
		t.Fatal(got)
	}
	if e = s.SetPostDoneWithEvidence(p, c.ID, action2.ID, true, "Installed version verified"); e != nil {
		t.Fatal(e)
	}
	if e = s.SetPostDoneWithEvidence(p, c.ID, action.ID, false, "Reopened after incorrect merge verification"); e != nil {
		t.Fatal(e)
	}
	thread, e = s.Get(owner, c.ID, 0, 100)
	if e != nil || thread.Card.Status != "inbox" || thread.Posts[1].ResolvedAt != 0 || thread.Posts[1].Done {
		t.Fatal(thread, e)
	}
	var events int
	if e = s.db.QueryRow("SELECT count(*) FROM post_resolution_history WHERE post_id=?", action.ID).Scan(&events); e != nil || events != 2 {
		t.Fatal(events, e)
	}
}

func ptrComment(s string) *string { return &s }
func boolComment(v bool) *bool    { return &v }

func TestCommentKindsKeepExplicitRoutingAndValidateSummary(t *testing.T) {
	s, now := newStore(t)
	p, _ := agent(t, s, "Agent", "project:test")
	for _, status := range []string{"blocked", "scheduled"} {
		initial := status
		if status == "scheduled" {
			initial = "inbox"
		}
		c := relationPut(t, s, status, initial, "project:test")
		if status == "scheduled" {
			deferUntil := now.Add(time.Hour).UnixMilli()
			c = relationUpdate(t, s, owner, Update{ID: c.ID, DeferUntil: &deferUntil})
		}
		post, e := s.AppendEventWithMetadata(p, c.ID, "Verified step", false, nil, "initial:done", PostMetadata{Kind: CommentAction, Done: boolComment(true), ResolutionEvidence: "Observed outcome"})
		if e != nil || !post.Done || post.ResolvedAt != now.UnixMilli() {
			t.Fatal(post, e)
		}
		if got := relationGet(t, s, c.ID); got.Status != status || got.DeferUntil != c.DeferUntil {
			t.Fatal("routing overwritten", got)
		}
	}
	c := relationPut(t, s, "No actionable", "inbox", "project:test")
	if _, e := s.AppendEventWithMetadata(p, c.ID, "Status only", false, nil, "info", PostMetadata{Kind: CommentInformation}); e != nil {
		t.Fatal(e)
	}
	if got := relationGet(t, s, c.ID); got.Status != "inbox" {
		t.Fatal(got)
	}
	for _, meta := range []PostMetadata{
		{Kind: CommentSummary},
		{Kind: CommentSummary, SourceRefs: []string{"javascript:alert(1)"}},
		{Kind: CommentSummary, SourceRefs: []string{"source:event"}, Done: boolComment(true)},
		{Kind: CommentInformation, Done: boolComment(true)},
		{Kind: CommentAction, Done: boolComment(true)},
	} {
		if _, e := s.AppendEventWithMetadata(p, c.ID, "Invalid", false, nil, "invalid", meta); !errors.Is(e, ErrInvalid) {
			t.Fatal(meta, e)
		}
	}
	if _, e := s.AppendEventWithMetadata(p, c.ID, "Private action", true, nil, "private", PostMetadata{Kind: CommentAction}); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	if _, e := s.AppendEventWithMetadata(owner, c.ID, "User summary impersonation", false, nil, "summary", PostMetadata{Kind: CommentSummary, SourceRefs: []string{"source:event"}}); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	if got := relationGet(t, s, c.ID); got.ActionCount != 0 || got.OpenLegacyComments != 0 {
		t.Fatal(got)
	}
}

func TestOwnerCommentClassificationAndRuleCannotPrematurelyComplete(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "Agent", "project:test")
	source := relationPut(t, s, "Source", "inbox", "project:test")
	target := relationPut(t, s, "Target", "done", "project:test")
	old, e := s.Append(p, target.ID, "Old pending task", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	if got := relationGet(t, s, target.ID); got.Status != "done" {
		t.Fatal("legacy semantics changed", got)
	}
	if e = s.ClassifyComment(p, target.ID, old.ID, CommentLegacy, CommentAction); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if e = s.ClassifyComment(owner, target.ID, old.ID, CommentLegacy, CommentAction); e != nil {
		t.Fatal(e)
	}
	if e = s.ClassifyComment(owner, target.ID, old.ID, CommentLegacy, CommentInformation); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if got := relationGet(t, s, target.ID); got.Status != "inbox" || got.OpenActions != 1 {
		t.Fatal(got)
	}
	rule := relationAdd(t, s, Relation{SourceID: source.ID, TargetID: target.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "done"}})
	src, e := s.AppendEventWithMetadata(p, source.ID, "Run prerequisite", false, nil, "source", PostMetadata{Kind: CommentAction})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.SetPostDoneWithEvidence(p, source.ID, src.ID, true, "Prerequisite verified"); e != nil {
		t.Fatal(e)
	}
	if got := relationGet(t, s, source.ID); got.Status != "inbox" || got.OpenActions != 0 {
		t.Fatal("action resolution implicitly closed source", got)
	}
	var count int
	if e = s.db.QueryRow("SELECT count(*) FROM relation_runs WHERE rule_id=?", rule.ID).Scan(&count); e != nil || count != 0 {
		t.Fatal("resolution ran dependency", count, e)
	}
	if _, e = s.Update(owner, Update{ID: source.ID, Status: ptrComment("done")}); e != nil {
		t.Fatal(e)
	}
	if got := relationGet(t, s, target.ID); got.Status != "inbox" || got.OpenActions != 1 {
		t.Fatal("rule prematurely completed target", got)
	}
	var outcome string
	if e = s.db.QueryRow("SELECT outcome FROM relation_runs WHERE rule_id=?", rule.ID).Scan(&outcome); e != nil || outcome != "open_actions" {
		t.Fatal(outcome, e)
	}
	if e = s.ClassifyComment(owner, target.ID, old.ID, CommentAction, CommentInformation); e != nil {
		t.Fatal(e)
	}
	if got := relationGet(t, s, target.ID); got.Status != "inbox" || got.ActionCount != 0 {
		t.Fatal("zero-action auto-completed", got)
	}
	var edits int
	if e = s.db.QueryRow("SELECT count(*) FROM post_kind_edits WHERE post_id=?", old.ID).Scan(&edits); e != nil || edits != 2 {
		t.Fatal(edits, e)
	}
}

func TestDefaultGuidanceRequiresObservedCompletion(t *testing.T) {
	for _, phrase := range []string{"supersedes_post_ids", "supersede_reason", "independently checked", "not completion", "equivalent new action", "outcome=superseded", "failed attempt is not successful completion", "read acknowledgment never resolves", "creation timestamp", "never infer", "different action", "summary", "never closes the card or changes the next actor", "at each work session or poll", "pick up eligible/promoted work unprompted", "atomically set next_actor=owner", "repeat an already-pending question"} {
		if !strings.Contains(strings.ToLower(defaultGuidance), strings.ToLower(phrase)) {
			t.Fatalf("missing built-in guidance: %s", phrase)
		}
	}
}

func TestResourceRuleCannotCloseOpenAction(t *testing.T) {
	s, now := newStore(t)
	p, _ := agent(t, s, "Agent", "project:test")
	c := relationPut(t, s, "Blocked", "blocked", "project:test")
	if _, e := s.AppendEventWithMetadata(p, c.ID, "Install after merge", false, nil, "action", PostMetadata{Kind: CommentAction}); e != nil {
		t.Fatal(e)
	}
	v := resourceAdd(t, s, c, "issue", "42")
	rule := ResourceMapping{State: "completed", Action: RelationAction{Status: "done", Add: []string{"external:done"}}}
	if e := s.SetResourceMapping(owner, v.ID, v.Revision, rule); e != nil {
		t.Fatal(e)
	}
	v = resourceGet(t, s, owner, v.ID).Resource
	obs := resourceObserve(t, s, p, ObserveResourceInput{ResourceID: v.ID, ExpectedRevision: v.Revision, EventID: "provider-complete", State: "completed", EvidenceURL: v.URL, CheckedMS: now.UnixMilli(), ProviderUpdatedMS: now.UnixMilli()})
	confirmation, e := s.ConfirmResource(owner, v.ID, obs.ID, obs.Revision, c.Revision)
	if e != nil || confirmation.Outcome != "open_actions" {
		t.Fatal(confirmation, e)
	}
	got := relationGet(t, s, c.ID)
	if got.Status != "blocked" || contains(got.Labels, "external:done") {
		t.Fatal(got)
	}
}

func TestLegacyResolutionHasNoInventedTime(t *testing.T) {
	s, _ := newStore(t)
	c := relationPut(t, s, "Old", "done", "project:test")
	post, e := s.Append(owner, c.ID, "Old legacy post", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	// Legacy migration rows have a resolution flag only.
	if _, e = s.db.Exec("INSERT INTO post_done(post_id) VALUES(?)", post.ID); e != nil {
		t.Fatal(e)
	}
	thread, e := s.Get(owner, c.ID, 0, 10)
	if e != nil || !thread.Posts[0].Done || thread.Posts[0].ResolvedAt != 0 || thread.Posts[0].ResolvedBy != "" || thread.Posts[0].Kind != CommentLegacy {
		t.Fatal(thread, e)
	}
}

func TestSupersededActionKeepsReplacementOpenAndPreservesHistory(t *testing.T) {
	s, now := newStore(t)
	p, _ := agent(t, s, "chatgpt", "project:test")
	c := relationPut(t, s, "Deploy workstream", "inbox", "project:test")
	old, e := s.AppendEventWithMetadata(p, c.ID, "Run first command", false, nil, "old", PostMetadata{Kind: CommentAction})
	if e != nil {
		t.Fatal(e)
	}
	report, e := s.AppendEventWithMetadata(owner, c.ID, "Command returned an error", false, nil, "report", PostMetadata{Kind: CommentInformation})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.MarkRead(p, c.ID, report.ID); e != nil {
		t.Fatal(e)
	}
	thread, e := s.Get(owner, c.ID, 0, 10)
	if e != nil || thread.Posts[0].Done || thread.Card.Status != "inbox" {
		t.Fatal("read acknowledgment resolved attempted action", thread, e)
	}
	replacement, e := s.AppendEventWithMetadata(p, c.ID, "Run corrected command", false, nil, "replacement", PostMetadata{Kind: CommentAction})
	if e != nil {
		t.Fatal(e)
	}
	other := relationPut(t, s, "Other", "inbox", "project:test")
	wrong, e := s.AppendEventWithMetadata(p, other.ID, "Wrong discussion", false, nil, "other", PostMetadata{Kind: CommentAction})
	if e != nil {
		t.Fatal(e)
	}
	for _, in := range []ResolutionInput{
		{Done: true, Outcome: "superseded", FollowUpPostID: report.ID, Evidence: "not actionable"},
		{Done: true, Outcome: "superseded", FollowUpPostID: wrong.ID, Evidence: "wrong discussion"},
		{Done: true, Outcome: "superseded", FollowUpPostID: replacement.ID},
		{Done: true, Outcome: "completed", FollowUpPostID: replacement.ID, Evidence: "not a completion"},
	} {
		if _, e = s.SetPostResolution(p, c.ID, old.ID, in); !errors.Is(e, ErrInvalid) {
			t.Fatal(in, e)
		}
	}
	*now = now.Add(3 * time.Minute)
	in := ResolutionInput{Done: true, Outcome: "superseded", Evidence: "Attempt failed; corrected equivalent command replaces it", FollowUpPostID: replacement.ID}
	res, e := s.SetPostResolution(p, c.ID, old.ID, in)
	if e != nil || !res.Done || res.Outcome != "superseded" || res.FollowUpPostID != replacement.ID || res.FollowUpPostURL != postURL(c.ID, replacement.ID) || res.ResolvedAt != now.UnixMilli() {
		t.Fatal(res, e)
	}
	thread, e = s.Get(owner, c.ID, 0, 10)
	if e != nil || thread.Card.Status != "inbox" || thread.Card.OpenActions != 1 || thread.Posts[0].ResolutionOutcome != "superseded" || thread.Posts[0].FollowUpPostID != replacement.ID || thread.Posts[2].Done {
		t.Fatal(thread, e)
	}
	if _, e = s.SetPostResolution(p, c.ID, old.ID, ResolutionInput{Done: true, Outcome: "completed", Evidence: "incorrect rewrite"}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	*now = now.Add(time.Minute)
	done, e := s.SetPostResolution(p, c.ID, replacement.ID, ResolutionInput{Done: true, Outcome: "completed", Evidence: "Corrected command succeeded; result verified"})
	if e != nil || done.Outcome != "completed" {
		t.Fatal(done, e)
	}
	if got := relationGet(t, s, c.ID); got.Status != "inbox" || got.OpenActions != 0 {
		t.Fatal("replacement resolution changed card lifecycle", got)
	}
	retry, e := s.SetPostResolution(p, c.ID, old.ID, in)
	if e != nil || retry != res {
		t.Fatal("retry after successor completion changed history", retry, e)
	}
	var outcome string
	var follow int64
	if e = s.db.QueryRow("SELECT outcome,follow_up_post_id FROM post_resolution_history WHERE post_id=?", old.ID).Scan(&outcome, &follow); e != nil || outcome != "superseded" || follow != replacement.ID {
		t.Fatal(outcome, follow, e)
	}
}

func TestLegacySupersessionDoesNotRewriteHistoricalOutcome(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "agent", "project:example")
	c := relationPut(t, s, "Legacy discussion", "inbox", "project:example")
	old, e := s.Append(p, c.ID, "Old step", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	replacement, e := s.AppendEventWithMetadata(p, c.ID, "Corrected step", false, nil, "replacement", PostMetadata{Kind: CommentAction})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.SetPostResolution(p, c.ID, old.ID, ResolutionInput{Done: true, Outcome: "superseded", Evidence: "Corrected equivalent replacement", FollowUpPostID: replacement.ID}); e != nil {
		t.Fatal(e)
	}
	if got := relationGet(t, s, c.ID); got.Status != "inbox" || got.OpenLegacyComments != 0 || got.OpenActions != 1 {
		t.Fatal(got)
	}
}

func TestCompletedClosingReportRemainsUnread(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "Agent", "project:test")
	c := relationPut(t, s, "Workstream", "inbox", "project:test")
	action, e := s.AppendEventWithMetadata(p, c.ID, "Merge reviewed PR", false, nil, "step", PostMetadata{Kind: CommentAction})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.MarkRead(owner, c.ID, action.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.SetPostDoneWithEvidence(p, c.ID, action.ID, true, "Verified provider merge"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Update(owner, Update{ID: c.ID, Status: ptrComment("done")}); e != nil {
		t.Fatal(e)
	}
	report, e := s.AppendEventWithMetadata(p, c.ID, "The reviewed PR is merged; verified against the provider.", false, nil, "closing-report", PostMetadata{Kind: CommentInformation})
	if e != nil || report.Done {
		t.Fatal(report, e)
	}
	page, e := s.List(owner, Filter{Status: "done", Unread: true})
	if e != nil || len(page.Cards) != 1 || page.Cards[0].ID != c.ID || !page.Cards[0].Unread {
		t.Fatal(page, e)
	}
	if e = s.MarkRead(owner, c.ID, report.ID); e != nil {
		t.Fatal(e)
	}
	page, e = s.List(owner, Filter{Status: "done", Unread: true})
	if e != nil || len(page.Cards) != 0 {
		t.Fatal(page, e)
	}
	if got := relationGet(t, s, c.ID); got.Status != "done" {
		t.Fatal(got)
	}
}
