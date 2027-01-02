package wall

import (
	"bytes"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestReplyDispositionAtomicHandoffAndRetry(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "assigned", "project:reply")
	peer, _ := agent(t, s, "peer", "project:reply")
	c, e := s.PutWithInitialPostKind(p, Put{Title: "Reply proof", Namespace: "project:reply", ExternalID: "reply-proof", Tags: []string{"project:reply"}, Labels: []string{"keep"}, NextActor: NextOwner}, "Review diff", CommentAction)
	if e != nil {
		t.Fatal(e)
	}
	get := func() Thread {
		v, e := s.Get(owner, c.ID, 0, 100)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	before := get()
	meta := PostMetadata{Kind: CommentInformation, ReplyDisposition: ReplyQueueAgent, ExpectedRevision: &before.Card.Revision}
	post, e := s.appendBrowserReply(c.ID, "Reviewed; verify merged state", "same-event", meta, nil, DefaultAttachmentLimits())
	if e != nil || post.NextActor != NextAssignedAgent || post.CardStatus != "inbox" || post.Done || post.CardRevision <= before.Card.Revision {
		t.Fatal(post, e)
	}
	got := get()
	if got.Card.Status != "inbox" || got.Card.NextActor != NextAssignedAgent || got.Card.OpenActions != 1 || got.Posts[0].Done || len(got.Posts) != 2 || len(got.Card.Labels) != 1 || got.Card.Labels[0] != "keep" {
		t.Fatal(got)
	}
	q, e := s.List(p, Filter{Status: "all", Search: "ActionFor(me)"})
	if e != nil || len(q.Cards) != 1 || !q.Cards[0].Unread {
		t.Fatal(q, e)
	}
	q, e = s.List(peer, Filter{Status: "all", Search: "ActionFor(me)"})
	if e != nil || len(q.Cards) != 0 {
		t.Fatal(q, e)
	}
	retry, e := s.appendBrowserReply(c.ID, "Reviewed; verify merged state", "same-event", meta, nil, DefaultAttachmentLimits())
	if e != nil || retry.ID != post.ID || retry.CardRevision != post.CardRevision {
		t.Fatal(retry, e)
	}
	if _, e = s.appendBrowserReply(c.ID, "different message", "same-event", meta, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrConflict) {
		t.Fatal("changed retry", e)
	}
	if _, e = s.appendBrowserReply(c.ID, "stale reply", "new-event", meta, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrConflict) {
		t.Fatal("stale", e)
	}
	meta = PostMetadata{Kind: CommentInformation, ReplyDisposition: ReplyComplete, ExpectedRevision: &got.Card.Revision}
	if _, e = s.appendBrowserReply(c.ID, "Premature completion", "premature", meta, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrOpenActions) {
		t.Fatal("open action guard", e)
	}
	if len(get().Posts) != 2 {
		t.Fatal("failed reply persisted")
	}
	meta.ReplyDisposition = ReplyUnchanged
	info, e := s.appendBrowserReply(c.ID, "No route change", "unchanged", meta, nil, DefaultAttachmentLimits())
	if e != nil || info.NextActor != NextAssignedAgent || info.CardRevision != got.Card.Revision || info.Done {
		t.Fatal(info, e)
	}
	if e = s.SetPostDoneWithEvidence(p, c.ID, before.Posts[0].ID, true, "Actual provider merge verified"); e != nil {
		t.Fatal(e)
	}
	got = get()
	if got.Card.Status != "inbox" || got.Card.NextActor != NextAssignedAgent || got.Card.OpenActions != 0 {
		t.Fatal("resolved action implicitly changed card status", got)
	}
	meta = PostMetadata{Kind: CommentInformation, ReplyDisposition: ReplyComplete, ExpectedRevision: &got.Card.Revision}
	closing, e := s.appendBrowserReply(c.ID, "Closing confirmation", "closing", meta, nil, DefaultAttachmentLimits())
	if e != nil || closing.NextActor != NextNone || closing.CardStatus != "done" || closing.Done {
		t.Fatal(closing, e)
	}
	got = get()
	if got.Card.Status != "done" || got.Card.OpenActions != 0 {
		t.Fatal(got)
	}
	other, e := s.Get(p, c.ID, 0, 100)
	if e != nil || !other.Card.Unread {
		t.Fatal(other, e)
	}
	// Browser disposition is not an agent spoofing path.
	if _, e = s.AppendEventWithMetadata(p, c.ID, "fake owner disposition", false, nil, "spoof", meta); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
}

func TestReplyDispositionHTTPReceiptAndNativeDraft(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	p, _ := agent(t, s, "writer", "project:reply")
	c, e := s.PutWithInitialPostKind(p, Put{Title: "Draft proof", Namespace: "project:reply", ExternalID: "draft-proof", Tags: []string{"project:reply"}, NextActor: NextOwner}, "Review", CommentAction)
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	h := app.Handler()
	path := "/cards/" + c.ID
	values := url.Values{"csrf": {session.CSRF}, "reply_event": {"browser-1"}, "reply_revision": {fmt.Sprint(c.Revision)}, "reply_disposition": {ReplyQueueAgent}, "post_kind": {CommentInformation}, "body": {"Owner reply"}}
	submit := func(ajax, withFile bool, auth string, v url.Values) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		contentType := "application/x-www-form-urlencoded"
		if withFile {
			m := multipart.NewWriter(&buf)
			for k, vs := range v {
				for _, val := range vs {
					if e = m.WriteField(k, val); e != nil {
						t.Fatal(e)
					}
				}
			}
			f, e := m.CreateFormFile("attachment", "example.txt")
			if e != nil {
				t.Fatal(e)
			}
			fmt.Fprint(f, "exact attached evidence")
			if e = m.Close(); e != nil {
				t.Fatal(e)
			}
			contentType = m.FormDataContentType()
		} else {
			buf.WriteString(v.Encode())
		}
		r := httptest.NewRequest("POST", "https://example.test"+path+"/posts", &buf)
		r.Header.Set("Content-Type", contentType)
		r.Header.Set("Origin", "https://example.test")
		if ajax {
			r.Header.Set("X-Wall-Reply", "1")
		}
		if auth != "" {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: auth})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	r := httptest.NewRequest("GET", "https://example.test"+path, nil)
	r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	for _, want := range []string{`name="reply_disposition"`, `value="queue_agent" selected`, `name="reply_event"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("missing %s (%d)", want, w.Code)
		}
	}
	if strings.Contains(w.Body.String(), "Mark actionable or unclassified comment done") {
		t.Fatal("misleading checkbox")
	}
	w = submit(true, true, "", values)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	w = submit(true, true, token, values)
	if w.Code != 204 || w.Header().Get("X-Wall-Reply-Location") == "" || w.Header().Get("X-Wall-Reply-Post") == "" {
		t.Fatal(w.Code, w.Body.String(), w.Header())
	}
	receipt := w.Header().Get("X-Wall-Reply-Post")
	w = submit(true, true, token, values)
	if w.Code != 204 || w.Header().Get("X-Wall-Reply-Post") != receipt {
		t.Fatal(w.Code, w.Header())
	}
	thread, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || len(thread.Posts) != 2 || len(thread.Posts[1].Attachments) != 1 || thread.Card.NextActor != NextAssignedAgent {
		t.Fatal(thread, e)
	}
	values.Set("reply_event", "browser-2")
	values.Set("reply_revision", fmt.Sprint(thread.Card.Revision))
	values.Set("reply_disposition", ReplyComplete)
	values.Set("body", "Draft </textarea> retained")
	w = submit(false, true, token, values)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "Draft &lt;/textarea&gt; retained") || !strings.Contains(w.Body.String(), "Select the same files again") {
		t.Fatal(w.Code, w.Body.String())
	}
	thread, e = s.Get(owner, c.ID, 0, 100)
	if e != nil || len(thread.Posts) != 2 || thread.Card.Status != "inbox" {
		t.Fatal(thread, e)
	}
	// Actual database failure must roll back both the comment and route.
	values.Set("reply_event", "browser-3")
	values.Set("reply_disposition", ReplyUnchanged)
	if _, e = s.db.Exec("CREATE TRIGGER fail_browser_receipt BEFORE INSERT ON mutation_receipts BEGIN SELECT RAISE(ABORT,'fixture'); END"); e != nil {
		t.Fatal(e)
	}
	w = submit(true, true, token, values)
	if w.Code != 500 {
		t.Fatal(w.Code, w.Body.String())
	}
	thread, e = s.Get(owner, c.ID, 0, 100)
	if e != nil || len(thread.Posts) != 2 || thread.Card.Status != "inbox" {
		t.Fatal(thread, e)
	}
	if _, e = s.db.Exec("DROP TRIGGER fail_browser_receipt"); e != nil {
		t.Fatal(e)
	}
	w = submit(false, false, token, values)
	if w.Code != 303 || !strings.HasPrefix(w.Header().Get("Location"), path) {
		t.Fatal(w.Code, w.Header())
	}
}

func TestReplyDispositionEligibilityTerminalAndExplicitCompletion(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "writer", "project:eligibility")
	makeCard := func(id, kind string) Card {
		t.Helper()
		c, e := s.PutWithInitialPostKind(p, Put{Title: id, Namespace: "project:eligibility", ExternalID: id, Tags: []string{"project:eligibility"}, NextActor: NextOwner}, "Initial context", kind)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	c := makeCard("explicit completion", CommentInformation)
	post, e := s.appendBrowserReply(c.ID, "Outcome was verified", "complete", PostMetadata{ReplyDisposition: ReplyComplete, Kind: CommentInformation, ExpectedRevision: &c.Revision}, nil, DefaultAttachmentLimits())
	if e != nil || post.CardStatus != "done" || post.NextActor != NextNone || post.CardRevision != c.Revision+1 || post.Done {
		t.Fatal(post, e)
	}
	h, e := s.StatusHistory(owner, c.ID, 10)
	if e != nil || len(h) != 2 || h[0].To != "done" || h[0].Source != "manual" {
		t.Fatal(h, e)
	}
	unassigned, e := s.Put(owner, Put{Title: "Unassigned"})
	if e != nil {
		t.Fatal(e)
	}
	reject := func(c Card) {
		t.Helper()
		if _, e := s.appendBrowserReply(c.ID, "No writer", "bad", PostMetadata{ReplyDisposition: ReplyQueueAgent, Kind: CommentInformation, ExpectedRevision: &c.Revision}, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrConflict) {
			t.Fatal(c.ID, e)
		}
	}
	reject(unassigned)
	c = makeCard("multiple owner actions", CommentAction)
	if _, e = s.AppendEventWithMetadata(p, c.ID, "Another owner decision", false, nil, "second", PostMetadata{Kind: CommentAction, NextActor: NextOwner, ExpectedRevision: &c.Revision}); e != nil {
		t.Fatal(e)
	}
	thread, e := s.Get(owner, c.ID, 0, 100)
	if e != nil {
		t.Fatal(e)
	}
	if choice, e := s.defaultReplyDisposition(thread.Card); e != nil || choice != ReplyUnchanged {
		t.Fatal(choice, e)
	}
	c = makeCard("read-only", CommentInformation)
	if _, e = s.db.Exec("UPDATE agents SET can_write=0 WHERE id=?", p.ID); e != nil {
		t.Fatal(e)
	}
	reject(c)
	if _, e = s.db.Exec("UPDATE agents SET can_write=1,revoked=1 WHERE id=?", p.ID); e != nil {
		t.Fatal(e)
	}
	reject(c)
	if _, e = s.db.Exec("UPDATE agents SET revoked=0 WHERE id=?", p.ID); e != nil {
		t.Fatal(e)
	}
	for _, status := range []string{"abandoned", "failed", "hold", "skipped"} {
		c = makeCard(status, CommentInformation)
		current, e := s.Update(owner, Update{ID: c.ID, ExpectedRevision: &c.Revision, Status: &status, StatusReason: "Owner choice"})
		if e != nil {
			t.Fatal(e)
		}
		reject(current)
		post, e := s.appendBrowserReply(current.ID, "Record decision without route change", "report", PostMetadata{ReplyDisposition: ReplyUnchanged, Kind: CommentInformation, ExpectedRevision: &current.Revision}, nil, DefaultAttachmentLimits())
		if e != nil || post.CardStatus != status || post.Done {
			t.Fatal(post, e)
		}
		if _, e = s.appendBrowserReply(current.ID, "False complete", "complete", PostMetadata{ReplyDisposition: ReplyComplete, Kind: CommentInformation, ExpectedRevision: &current.Revision}, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrConflict) {
			t.Fatal(status, e)
		}
	}
	// Even the owner of another tenant cannot use a receipt or card ID to
	// cross the physical tenant store boundary.
	other, _ := newStore(t)
	if _, e = other.appendBrowserReply(c.ID, "other tenant", "report", PostMetadata{ReplyDisposition: ReplyUnchanged, Kind: CommentInformation, ExpectedRevision: &c.Revision}, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
}

func TestReplyScheduleAtomicReceiptAndFrozenDue(t *testing.T) {
	s, clock := newStore(t)
	p, _ := agent(t, s, "assigned", "project:scheduling")
	c, e := s.PutWithInitialPostKind(p, Put{Title: "Schedule reply", Namespace: "project:scheduling", ExternalID: "schedule-reply", Tags: []string{"project:scheduling"}, NextActor: NextOwner}, "Initial context", CommentInformation)
	if e != nil {
		t.Fatal(e)
	}
	prefs, e := readScheduleSettings(s.db, owner)
	if e != nil {
		t.Fatal(e)
	}
	due := clock.Add(time.Hour).UnixMilli()
	conf := scheduleConfirmation{CardID: c.ID, Revision: c.Revision, DueMS: due, PreferenceVersion: prefs.Version, Zone: prefs.Zone.String(), Status: "inbox", Actor: NextAssignedAgent}
	meta := PostMetadata{Kind: CommentAction, ReplyDisposition: ReplySchedule, ExpectedRevision: &c.Revision, ReplySchedule: &conf}
	if _, e = s.AppendEventWithMetadata(p, c.ID, "spoof", false, nil, "no", meta); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	other, _ := newStore(t)
	if _, e = other.appendBrowserReply(c.ID, "foreign", "foreign", meta, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	// Inject failure after the comment, attachment and timer were written.
	if _, e = s.db.Exec("CREATE TRIGGER fail_reply_schedule_receipt BEFORE INSERT ON mutation_receipts BEGIN SELECT RAISE(ABORT,'fixture'); END"); e != nil {
		t.Fatal(e)
	}
	file := FileInput{Name: "evidence.txt", Size: 3, SHA256: hash("abc"), Reader: strings.NewReader("abc")}
	if _, e = s.appendEventMetadataFiles(owner, c.ID, "wake and examine", false, nil, []FileInput{file}, "schedule-reply", nil, DefaultAttachmentLimits(), meta); e == nil {
		t.Fatal("failed receipt committed")
	}
	th, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || len(th.Posts) != 1 || th.Card.Status != "inbox" || th.Card.Revision != c.Revision || th.Card.Schedule != nil {
		t.Fatal(th, e)
	}
	var n int
	if e = s.db.QueryRow("SELECT COUNT(*) FROM timed_actions WHERE card_id=?", c.ID).Scan(&n); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	if _, e = s.db.Exec("DROP TRIGGER fail_reply_schedule_receipt"); e != nil {
		t.Fatal(e)
	}
	file.Reader = strings.NewReader("abc")
	post, e := s.appendEventMetadataFiles(owner, c.ID, "wake and examine", false, nil, []FileInput{file}, "schedule-reply", nil, DefaultAttachmentLimits(), meta)
	if e != nil || post.ScheduleTimerID == "" || post.CardStatus != "scheduled" || post.IntendedActor != NextAssignedAgent || len(post.Attachments) != 1 || post.Done {
		t.Fatal(post, e)
	}
	th, e = s.Get(owner, c.ID, 0, 100)
	if e != nil || len(th.Posts) != 2 || th.Card.Schedule.DueMS != due || th.Card.Schedule.ReturnActor != NextAssignedAgent {
		t.Fatal(th, e)
	}
	// Ordinary reply on scheduled card leaves timer and disposition unchanged.
	unchanged := PostMetadata{Kind: CommentInformation, ReplyDisposition: ReplyUnchanged, ExpectedRevision: &th.Card.Revision}
	if _, e = s.appendBrowserReply(c.ID, "Keep current schedule", "unchanged", unchanged, nil, DefaultAttachmentLimits()); e != nil {
		t.Fatal(e)
	}
	if _, e = s.appendBrowserReply(c.ID, "stale", "stale", meta, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if _, e = s.setUserTimezone(owner, "Asia/Tokyo", false); e != nil {
		t.Fatal(e)
	}
	*clock = clock.Add(2 * time.Hour)
	if ids, e := s.ProcessDueTimers(10); e != nil || len(ids) != 1 {
		t.Fatal(ids, e)
	}
	file.Reader = strings.NewReader("abc")
	retry, e := s.appendEventMetadataFiles(owner, c.ID, "wake and examine", false, nil, []FileInput{file}, "schedule-reply", nil, DefaultAttachmentLimits(), meta)
	if e != nil || retry.ID != post.ID || retry.ScheduleTimerID != post.ScheduleTimerID {
		t.Fatal(retry, e)
	}
	th, e = s.Get(owner, c.ID, 0, 100)
	if e != nil || len(th.Posts) != 3 || th.Card.Status != "inbox" || th.Card.NextActor != NextAssignedAgent || th.Card.OpenActions != 1 {
		t.Fatal(th, e)
	}
	if e = s.db.QueryRow("SELECT COUNT(*) FROM timed_actions WHERE card_id=?", c.ID).Scan(&n); e != nil || n != 1 {
		t.Fatal(n, e)
	}
}

func TestReplyScheduleBlockedAndStalePreview(t *testing.T) {
	s, clock := newStore(t)
	c, e := s.Put(owner, Put{Title: "Blocked prerequisite", Status: "blocked", StatusReason: "Fixture waiting reason"})
	if e != nil {
		t.Fatal(e)
	}
	prefs, e := readScheduleSettings(s.db, owner)
	if e != nil {
		t.Fatal(e)
	}
	conf := scheduleConfirmation{CardID: c.ID, Revision: c.Revision, DueMS: clock.Add(time.Hour).UnixMilli(), PreferenceVersion: prefs.Version, Zone: prefs.Zone.String(), Status: "inbox", Actor: NextOwner}
	meta := PostMetadata{Kind: CommentInformation, ReplyDisposition: ReplySchedule, ExpectedRevision: &c.Revision, ReplySchedule: &conf}
	if _, e = s.appendBrowserReply(c.ID, "No prerequisite proof", "bad", meta, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	conf.Status = "blocked"
	if _, e = s.setUserTimezone(owner, "Asia/Tokyo", false); e != nil {
		t.Fatal(e)
	}
	if _, e = s.appendBrowserReply(c.ID, "Stale preview", "bad", meta, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	th, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || len(th.Posts) != 0 || th.Card.Schedule != nil || th.Card.Status != "blocked" {
		t.Fatal(th, e)
	}
	prefs, e = readScheduleSettings(s.db, owner)
	if e != nil {
		t.Fatal(e)
	}
	conf.PreferenceVersion = prefs.Version
	conf.Zone = prefs.Zone.String()
	post, e := s.appendBrowserReply(c.ID, "Check without asserting success", "good", meta, nil, DefaultAttachmentLimits())
	if e != nil || post.CardStatus != "scheduled" || post.ScheduleTimerID == "" {
		t.Fatal(post, e)
	}
	th, e = s.Get(owner, c.ID, 0, 100)
	if e != nil || th.Card.Schedule.ReturnStatus != "blocked" {
		t.Fatal(th, e)
	}
	conf.Status = "inbox"
	conf.Revision = th.Card.Revision
	meta.ExpectedRevision = &th.Card.Revision
	if _, e = s.appendBrowserReply(c.ID, "Do not erase block", "bad-2", meta, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	*clock = clock.Add(time.Hour)
	if ids, e := s.ProcessDueTimers(10); e != nil || len(ids) != 1 {
		t.Fatal(ids, e)
	}
	th, e = s.Get(owner, c.ID, 0, 100)
	if e != nil || len(th.Posts) != 1 || th.Card.Status != "blocked" {
		t.Fatal(th, e)
	}
}

func TestReplyCompletionCannotTreatSkippedActionAsSuccess(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "writer", "project:waived-reply")
	c, e := s.PutWithInitialPostKind(p, Put{Title: "Waived step", Namespace: "project:waived-reply", ExternalID: "waiver", Tags: []string{"project:waived-reply"}, NextActor: NextOwner}, "Optional action", CommentAction)
	if e != nil {
		t.Fatal(e)
	}
	thread, e := s.Get(owner, c.ID, 0, 100)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.SetPostResolution(owner, c.ID, thread.Posts[0].ID, ResolutionInput{Done: true, Outcome: "skipped", Evidence: "Optional step waived"}); e != nil {
		t.Fatal(e)
	}
	thread, e = s.Get(owner, c.ID, 0, 100)
	if e != nil {
		t.Fatal(e)
	}
	if (pageData{Card: thread.Card}).ReplyCompleteReason() == "" {
		t.Fatal("reply completion should require explicit verified outcome")
	}
	rev := thread.Card.Revision
	if _, e = s.appendBrowserReply(c.ID, "Not evidence of success", "false-completion", PostMetadata{ReplyDisposition: ReplyComplete, Kind: CommentInformation, ExpectedRevision: &rev}, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	after, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || after.Card.Revision != rev || after.Card.Status != "inbox" || len(after.Posts) != len(thread.Posts) {
		t.Fatal(after, e)
	}
}

func TestReplyRecoveryRequiresStaleUncommittedEvent(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	p, _ := agent(t, s, "recovery", "project:recovery")
	c, e := s.PutWithInitialPostKind(p, Put{Title: "Recovery fixture", Namespace: "project:recovery", ExternalID: "recovery", Tags: []string{"project:recovery"}, NextActor: NextOwner}, "Review", CommentInformation)
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	h := app.Handler()
	root := "/cards/" + c.ID
	post := func(path, event string, revision int64, body, disposition, csrf string) *httptest.ResponseRecorder {
		v := url.Values{"csrf": {csrf}, "reply_event": {event}, "reply_revision": {fmt.Sprint(revision)}, "body": {body}, "reply_disposition": {disposition}, "post_kind": {CommentInformation}}
		req := httptest.NewRequest("POST", "https://example.test"+root+path, strings.NewReader(v.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", "https://example.test")
		req.Header.Set("X-Wall-Reply", "1")
		req.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	// An unchanged or unknown in-flight attempt is not safe to replace.
	w := post("/reply-recovery", "uncommitted", c.Revision, "", "", session.CSRF)
	if w.Code != 409 || w.Header().Get("X-Wall-Reply-Recovery") != "not_stale" {
		t.Fatal(w.Code, w.Header())
	}
	w = post("/posts", "committed", c.Revision, "An actual saved reply", ReplyQueueAgent, session.CSRF)
	if w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	receipt := w.Header().Get("X-Wall-Reply-Post")
	th, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || th.Card.Revision <= c.Revision {
		t.Fatal(th, e)
	}
	// Exact committed retries still return the original receipt before revision checks.
	w = post("/posts", "committed", c.Revision, "An actual saved reply", ReplyQueueAgent, session.CSRF)
	if w.Code != 204 || w.Header().Get("X-Wall-Reply-Post") != receipt {
		t.Fatal(w.Code, w.Header())
	}
	w = post("/posts", "committed", c.Revision, "Changed payload", ReplyQueueAgent, session.CSRF)
	if w.Code != 409 || w.Header().Get("X-Wall-Reply-Conflict") != "event_input_conflict" {
		t.Fatal(w.Code, w.Header())
	}
	w = post("/reply-recovery", "committed", c.Revision, "", "", session.CSRF)
	if w.Code != 409 || w.Header().Get("X-Wall-Reply-Recovery") != "receipt_exists" {
		t.Fatal(w.Code, w.Header())
	}
	// Stale submissions reject repeatedly without appending. Reloading
	// and retrying the same event cannot change this, exactly as reported.
	for i := 0; i < 2; i++ {
		w = post("/posts", "uncommitted", c.Revision, "Keep my draft", ReplyComplete, session.CSRF)
		if w.Code != 409 || w.Header().Get("X-Wall-Reply-Conflict") != "revision_changed" {
			t.Fatal(w.Code, w.Header())
		}
	}
	w = post("/reply-recovery", "uncommitted", c.Revision, "", "", "wrong")
	if w.Code != 403 || w.Header().Get("X-Wall-Reply-Recovery") != "" {
		t.Fatal(w.Code, w.Header())
	}
	w = post("/reply-recovery", "uncommitted", c.Revision, "", "", session.CSRF)
	if w.Code != 204 || w.Header().Get("X-Wall-Reply-Recovery") != "stale_uncommitted" {
		t.Fatal(w.Code, w.Header())
	}
	two, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || len(two.Posts) != 2 || two.Card.Revision != th.Card.Revision || two.Card.NextActor != th.Card.NextActor {
		t.Fatal(two, e)
	}
	// Even if an original network retry arrives late, stale revision fences it.
	w = post("/posts", "uncommitted", c.Revision, "Keep my draft", ReplyComplete, session.CSRF)
	if w.Code != 409 {
		t.Fatal(w.Code)
	}
	w = post("/posts", "revised-event", th.Card.Revision, "Keep my draft", ReplyUnchanged, session.CSRF)
	if w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	three, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || len(three.Posts) != 3 || three.Card.NextActor != th.Card.NextActor || three.Card.Status != th.Card.Status {
		t.Fatal(three, e)
	}
}
