package wall

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestDispositionPreservesTypedWorkAndIndependentNotice(t *testing.T) {
	s, _ := newStore(t)
	writer, _ := agent(t, s, "Disposition writer", "project:disposition")
	create := func(name, actor, kind, body string) Card {
		t.Helper()
		card, e := s.PutWithInitialPostKind(writer, Put{Title: name, Namespace: "project:disposition", ExternalID: name, Tags: []string{"project:disposition"}, NextActor: actor}, body, kind)
		if e != nil {
			t.Fatal(e)
		}
		return card
	}
	current := func(id string) Card {
		t.Helper()
		thread, e := s.Get(owner, id, 0, 1)
		if e != nil {
			t.Fatal(e)
		}
		return thread.Card
	}
	appendTo := func(c Card, event, body, kind, actor string, attention, private bool) Post {
		t.Helper()
		meta := PostMetadata{Kind: kind, NextActor: actor, OwnerAttention: attention}
		if actor != "" {
			revision := current(c.ID).Revision
			meta.ExpectedRevision = &revision
		}
		post, e := s.AppendEventWithMetadata(writer, c.ID, body, private, nil, event, meta)
		if e != nil {
			t.Fatal(e)
		}
		return post
	}
	mixed := create("Disposition mixed", NextOwner, CommentAction, "**Decision needed:** choose forward merges.\nLong evidence should not be repeated.")
	first := current(mixed.ID).Disposition.Owner
	if first.ID == 0 || first.Count != 1 || first.Excerpt != "Decision needed: choose forward merges." {
		t.Fatal(first)
	}
	appendTo(mixed, "routine", "Completed! This prose is not the lifecycle.", "information", "", false, false)
	appendTo(mixed, "private", "Private working details never in queue excerpts.", "information", "", false, true)
	second := appendTo(mixed, "second", "**Review needed:** verify build.", "action", NextOwner, false, false)
	got := current(mixed.ID)
	if got.Disposition.Owner.ID != first.ID || got.Disposition.Owner.Count != 2 || got.Disposition.Notice.ID != 0 || got.Status != "inbox" {
		t.Fatal(got.Disposition, got.Status)
	}
	// The projection must not depend on which discussion page is loaded.
	page, e := s.Get(owner, mixed.ID, second.ID-1, 1)
	if e != nil || page.Card.Disposition.Owner.ID != first.ID {
		t.Fatal(page, e)
	}
	agentAction := appendTo(mixed, "agent-work", "**Update:** I will verify CI.", "action", NextAssignedAgent, false, false)
	got = current(mixed.ID)
	v := pageData{Card: got}.DispositionView()
	if v.Title != "Update — agent continuing" || v.OwnerTurn || !v.AgentTurn || v.Owner.Count != 2 || v.Owner.ID != first.ID || v.Agent.ID != agentAction.ID {
		t.Fatal(v)
	}
	if e = s.SetPostDone(owner, mixed.ID, first.ID, true); e != nil {
		t.Fatal(e)
	}
	if d := current(mixed.ID).Disposition; d.Owner.ID != second.ID || d.Owner.Count != 1 {
		t.Fatal(d)
	}
	legacy := create("Disposition legacy", NextOwner, CommentLegacy, "A legacy unclassified comment")
	if v := (pageData{Card: current(legacy.ID)}).DispositionView(); !v.OwnerTurn || v.Owner.Kind != CommentLegacy || v.Owner.Count != 0 || v.Owner.LegacyCount != 1 || !strings.Contains(v.Detail, "unclassified") {
		t.Fatal(v)
	}
	bare, e := s.Put(owner, Put{Title: "Disposition bare owner", Status: "inbox"})
	if e != nil {
		t.Fatal(e)
	}
	if v := (pageData{Card: current(bare.ID)}).DispositionView(); !v.OwnerTurn || v.Owner.ID != 0 || !strings.Contains(v.Detail, "no open action comment") {
		t.Fatal(v)
	}

	report := create("Disposition closing", NextAssignedAgent, CommentInformation, "Routine progress")
	done := "done"
	if _, e = s.Update(writer, Update{ID: report.ID, Status: &done}); e != nil {
		t.Fatal(e)
	}
	notice := appendTo(report, "notice", "Verified completion. No human action needed.", "information", "", true, false)
	nextNotice := appendTo(report, "notice-next", "Second directed report.", "information", "", true, false)
	// Ordinary read/mark read (including a queue bulk read) is not notice ACK.
	if e = s.MarkReadThrough(owner, report.ID, nextNotice.ID); e != nil {
		t.Fatal(e)
	}
	got = current(report.ID)
	if got.Unread || !got.OwnerAttention || got.Disposition.Notice.ID != notice.ID || got.Disposition.Notice.Count != 2 || got.Status != "done" || got.NextActor != NextNone {
		t.Fatal(got)
	}
	if v := (pageData{Card: got}).DispositionView(); v.Title != "Completed report — no action required" || v.OwnerTurn || v.Notice.ID != notice.ID {
		t.Fatal(v)
	}
	ordinary := create("Disposition ordinary closed", NextAssignedAgent, CommentInformation, "A normal update")
	if _, e = s.Update(writer, Update{ID: ordinary.ID, Status: &done}); e != nil {
		t.Fatal(e)
	}
	appendTo(ordinary, "ordinary-report", "Routine closing prose, no directed notice.", "information", "", false, false)
	q, _ := queueViewSearch("completed-reports", "")
	list, e := s.List(owner, Filter{Status: "all", Search: q})
	if e != nil || len(list.Cards) != 1 || list.Cards[0].ID != report.ID {
		t.Fatal(list, e)
	}
	if _, e = s.List(writer, Filter{Status: "all", Search: q}); e == nil {
		t.Fatal("owner-relative query was not private", e)
	}
	agentThread, e := s.Get(writer, report.ID, 0, 1)
	if e != nil || agentThread.Card.Disposition != (cardDisposition{}) || agentThread.Card.OwnerAttention {
		t.Fatal(agentThread, e)
	}
	raw, e := json.Marshal(got)
	if e != nil || strings.Contains(string(raw), `"Disposition":`) || strings.Contains(string(raw), "Verified completion") {
		t.Fatal(string(raw), e)
	}

	// An existing custom filter list is neither migrated nor rewritten to add
	// the fallback built-in navigation. Count all matching report cards even
	// when ordinary read state says read.
	custom := []QueueShortcut{{Name: "My saved search", View: "all", Search: "=Status(inbox)"}}
	if e = s.saveQueueShortcuts(owner, custom); e != nil {
		t.Fatal(e)
	}
	buttons := ownerQueueButtons(custom, "all", q, "", "")
	if len(buttons) != 2 || buttons[0].Name != custom[0].Name || buttons[1].Name != "Completed reports" || !buttons[1].Current {
		t.Fatal(buttons)
	}
	if e = s.countQueueButtons(owner, buttons, ""); e != nil || buttons[1].ReportCount == nil || *buttons[1].ReportCount != 1 {
		t.Fatal(buttons, e)
	}
	saved, e := s.queueShortcuts(owner)
	if e != nil || !reflect.DeepEqual(saved, custom) {
		t.Fatal(saved, e)
	}
	if buttons := ownerQueueButtons([]QueueShortcut{{Name: "My notices", View: "all", Search: q}}, "all", q, "", ""); len(buttons) != 1 || !buttons[0].Current {
		t.Fatal(buttons)
	}

	if e = s.Bootstrap("synthetic-disposition-password"); e != nil {
		t.Fatal(e)
	}
	token, _, e := s.Login("synthetic-disposition-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	pageHTML := func(path string) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	html := pageHTML(queueSearchURL(q))
	for _, part := range []string{"Completed reports", `class="pill state-pill done"`, "Notice · 2", "data-pending-notice", "queue-report-count pending", postURL(report.ID, notice.ID)} {
		if !strings.Contains(html, part) {
			t.Fatalf("missing %q in reports page", part)
		}
	}
	if strings.Contains(html, ordinary.Title) || strings.Contains(html, mixed.Title) {
		t.Fatal("unrelated work in report query")
	}
	for _, part := range []string{`class="disposition-callout`, "Completed report — no action required", "Closing notice · 2 unacknowledged", "Verified completion"} {
		if strings.Contains(html, part) {
			t.Fatalf("expanded responsibility content %q leaked into compact reports index", part)
		}
	}
	// The card's detailed summary remains available even outside the
	// discussion, without rendering/acknowledging the pending notice.
	html = pageHTML("/cards/" + report.ID + "?tab=reference")
	for _, part := range []string{`class="disposition-callout disposition-complete"`, "Completed report — no action required", "Closing notice · 2 unacknowledged", postURL(report.ID, notice.ID)} {
		if !strings.Contains(html, part) {
			t.Fatalf("missing %q in completed card details", part)
		}
	}
	html = pageHTML(postURL(mixed.ID, second.ID))
	for _, part := range []string{"Update — agent continuing", "Owner work still open (not your current turn)", postURL(mixed.ID, second.ID), "Review needed: verify build.", "Open action — for you"} {
		if !strings.Contains(html, part) {
			t.Fatalf("missing %q in card header/post", part)
		}
	}
	// Only the action excerpt is asserted, not a prose-based decision.
	if strings.Contains(html, "disposition-excerpt\">Private working details") {
		t.Fatal("private note leaked into callout")
	}
}

func TestDispositionExcerptBoundedAndNotInterpreted(t *testing.T) {
	if got := dispositionExcerpt("\n**Review needed:** check.\nMore context"); got != "Review needed: check." {
		t.Fatal(got)
	}
	if got := dispositionExcerpt("```bash\necho synthetic"); got != "" {
		t.Fatal(got)
	}
	if got := dispositionExcerpt(strings.Repeat("é", 200)); len([]rune(got)) != 160 || !strings.HasSuffix(got, "…") {
		t.Fatal(got)
	}
	if got := dispositionExcerpt("<script>literal</script>"); got != "<script>literal</script>" {
		t.Fatal(got)
	}
}
