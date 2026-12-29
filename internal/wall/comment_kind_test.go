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
	if !closed.Done || closed.ResolvedAt != now.UnixMilli() || closed.ResolvedAt == closed.Created || closed.ResolvedBy != p.ID || closed.ResolvedEvidence != evidence || closed.ResolvedDisplayAuthor != "agent:chatgpt" {
		t.Fatal(closed)
	}
	if e = s.SetPostDone(owner, c.ID, legacy.ID, true); e != nil {
		t.Fatal(e)
	}
	if got := relationGet(t, s, c.ID); got.Status != "done" {
		t.Fatal("all explicitly resolved", got)
	}
	info, e := s.AppendEventWithMetadata(p, c.ID, "CI status", false, nil, "info:1", PostMetadata{Kind: CommentInformation})
	if e != nil || info.Done {
		t.Fatal(info, e)
	}
	summaryMeta := PostMetadata{Kind: CommentSummary, SourceRefs: []string{"source:chat-message1", "https://github.com/example/repo/pull/1"}}
	summary, e := s.AppendEventWithMetadata(p, c.ID, "User merged PR after review", false, nil, "summary:1", summaryMeta)
	if e != nil || summary.Done || summary.Author == "agent:chatgpt" || summary.DisplayAuthor != "agent:chatgpt" {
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
	if e != nil || thread.Card.Status != "done" || len(thread.Posts) != 4 || !thread.Posts[2].Folded || thread.Posts[3].Folded || thread.Posts[2].Done || thread.Posts[3].Done {
		t.Fatal(thread, e)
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
	for _, status := range []string{"blocked", "scheduled", "inbox"} {
		c := relationPut(t, s, status, status, "project:test")
		if status == "inbox" {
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
	if got := relationGet(t, s, source.ID); got.Status != "done" {
		t.Fatal("source completion rolled back", got)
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
	for _, phrase := range []string{"independently checked", "not completion", "explicitly equivalent replacement", "creation timestamp", "never infer", "different action", "summary"} {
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
