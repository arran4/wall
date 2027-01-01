package wall

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestContextualOwnerQueueAtomic(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "routing alpha", "project:route-owner")
	b, _ := agent(t, s, "routing beta", "project:route-owner")
	c, e := s.PutWithInitialPostKind(a, Put{Title: "Context", Namespace: "project:route-owner", ExternalID: "context", Tags: []string{"project:route-owner"}, NextActor: NextOwner}, "Existing open task", CommentAction)
	if e != nil {
		t.Fatal(e)
	}
	get := func() Thread {
		t.Helper()
		got, e := s.Get(owner, c.ID, 0, 100)
		if e != nil {
			t.Fatal(e)
		}
		return got
	}
	// Put a card into an actual agent queue first, then move to my queue with a reply.
	if e = s.sendCard(c.ID, c.Revision, "agent", a.ID); e != nil {
		t.Fatal(e)
	}
	before := get()
	meta := PostMetadata{Kind: CommentAction, ReplyDisposition: ReplyQueueOwner, ExpectedRevision: &before.Card.Revision}
	post, e := s.appendBrowserReply(c.ID, "Owner will check", "owner-route", meta, nil, DefaultAttachmentLimits())
	if e != nil || post.NextActor != NextOwner || post.IntendedActor != NextOwner || post.CardStatus != "inbox" {
		t.Fatal(post, e)
	}
	after := get()
	if after.Card.Assignment == nil || after.Card.Assignment.AgentID != a.ID || after.Card.OpenActions != 2 || len(after.Posts) != len(before.Posts)+1 {
		t.Fatal(after)
	}
	if replay, e := s.appendBrowserReply(c.ID, "Owner will check", "owner-route", meta, nil, DefaultAttachmentLimits()); e != nil || replay.ID != post.ID || len(get().Posts) != len(after.Posts) {
		t.Fatal(replay, e)
	}
	if _, e = s.appendBrowserReply(c.ID, "Stale", "owner-stale", meta, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if _, e = s.AppendEventWithMetadata(b, c.ID, "Spoof owner move", false, nil, "spoof-owner", meta); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	// Selecting the current owner queue is an idempotent no-op, not an update.
	in := optionDispositionInput{Revision: after.Card.Revision, Disposition: ReplyQueueOwner, Navigation: navStay}
	receipt, e := s.applyOptionDisposition(c.ID, "same-owner", in)
	if e != nil || receipt.Revision != after.Card.Revision || len(get().Posts) != len(after.Posts) {
		t.Fatal(receipt, e)
	}
	// A real pending offer is cancelled atomically; the old eligible assignment is restored.
	if e = s.sendCard(c.ID, after.Card.Revision, "agent", firstAvailableAgent); e != nil {
		t.Fatal(e)
	}
	offered := get()
	if !offered.Card.ClaimPending {
		t.Fatal(offered)
	}
	in.Revision = offered.Card.Revision
	receipt, e = s.applyOptionDisposition(c.ID, "cancel-offer", in)
	routed := get()
	if e != nil || receipt.Revision <= offered.Card.Revision || routed.Card.ClaimPending || routed.Card.NextActor != NextOwner || routed.Card.Assignment == nil || routed.Card.Assignment.AgentID != a.ID || len(routed.Posts) != len(offered.Posts) {
		t.Fatal(receipt, e, routed)
	}
	if _, e = s.ClaimCard(b, ClaimCardInput{c.ID, offered.Card.Revision, "late-claim"}); e == nil {
		t.Fatal("cancelled offer claimed")
	}
	// No pending queue is explicit and does not close or resolve anything.
	in.Revision = routed.Card.Revision
	in.Disposition = ReplyQueueNone
	receipt, e = s.applyOptionDisposition(c.ID, "no-pending", in)
	none := get()
	if e != nil || none.Card.NextActor != NextNone || none.Card.Status != "inbox" || none.Card.OpenActions != 2 || len(none.Posts) != len(routed.Posts) {
		t.Fatal(receipt, e, none)
	}
	in.Revision = none.Card.Revision
	if replay, e := s.applyOptionDisposition(c.ID, "same-none", in); e != nil || replay.Revision != none.Card.Revision {
		t.Fatal(replay, e)
	}
}

func TestContextualQueueSameAgentAndClaimReply(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "sole", "project:single-context")
	c, e := s.PutWithInitialPostKind(a, Put{Title: "No-op", Namespace: "project:single-context", ExternalID: "single", Tags: []string{"project:single-context"}, NextActor: NextOwner}, "Review", CommentAction)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.sendCard(c.ID, c.Revision, "agent", a.ID); e != nil {
		t.Fatal(e)
	}
	get := func() Thread {
		t.Helper()
		v, e := s.Get(owner, c.ID, 0, 30)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	before := get()
	for _, destination := range []string{a.ID, firstAvailableAgent} {
		in := optionDispositionInput{Revision: before.Card.Revision, Disposition: ReplyQueueAgent, Agent: destination, Navigation: navStay}
		receipt, e := s.applyOptionDisposition(c.ID, "same-"+destination, in)
		if e != nil || receipt.Revision != before.Card.Revision {
			t.Fatal(receipt, e)
		}
	}
	// A newly eligible writer makes First available an explicit offer.
	_, _ = agent(t, s, "new peer", "project:single-context")
	if e = s.sendCard(c.ID, before.Card.Revision, "agent", firstAvailableAgent); e != nil {
		t.Fatal(e)
	}
	offer := get()
	if !offer.Card.ClaimPending {
		t.Fatal(offer)
	}
	meta := PostMetadata{Kind: CommentInformation, ReplyDisposition: ReplyQueueOwner, ExpectedRevision: &offer.Card.Revision}
	post, e := s.appendBrowserReply(c.ID, "Cancel this offer with context", "claim-reply", meta, nil, DefaultAttachmentLimits())
	restored := get()
	if e != nil || post.NextActor != NextOwner || restored.Card.ClaimPending || restored.Card.Assignment == nil || restored.Card.Assignment.AgentID != a.ID || len(restored.Posts) != len(offer.Posts)+1 {
		t.Fatal(post, e, restored)
	}
	meta.ReplyDisposition = ReplyQueueNone
	meta.ExpectedRevision = &restored.Card.Revision
	post, e = s.appendBrowserReply(c.ID, "Leave without pending route", "none-reply", meta, nil, DefaultAttachmentLimits())
	if e != nil || post.NextActor != NextNone || post.CardStatus != "inbox" || get().Card.OpenActions != 1 {
		t.Fatal(post, e, get())
	}
	for _, status := range []string{"blocked", "planned", "hold", "done", "scheduled"} {
		fake := get().Card
		fake.Status = status
		for _, action := range []string{ReplyQueueOwner, ReplyQueueNone} {
			if e = validateReplyDisposition(s.db, owner, fake, PostMetadata{ReplyDisposition: action, Kind: CommentInformation}); !errors.Is(e, ErrConflict) {
				t.Fatalf("%s %s unexpectedly accepted: %v", status, action, e)
			}
		}
	}
}

func TestContextualQueueBrowserEntryPoints(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	a, _ := agent(t, s, "Synthetic writer", "project:ctx-browser")
	c, e := s.PutWithInitialPostKind(a, Put{Title: "Contextual form", Namespace: "project:ctx-browser", ExternalID: "ctx", Tags: []string{"project:ctx-browser"}, NextActor: NextOwner}, "Review", CommentAction)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.sendCard(c.ID, c.Revision, "agent", a.ID); e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	h := app.Handler()
	path := "/cards/" + c.ID
	query := func() Thread {
		v, e := s.Get(owner, c.ID, 0, 20)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	request := func(method, path string, form url.Values, header string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://example.test"+path, strings.NewReader(form.Encode()))
		req.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		if method == "POST" {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Origin", "https://example.test")
		}
		if header != "" {
			req.Header.Set(header, "1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	w := request("GET", path, nil, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Move to my queue") || !strings.Contains(w.Body.String(), "Keep in current agent queue") {
		t.Fatal(w.Code, w.Body.String())
	}
	before := query()
	reply := url.Values{"csrf": {session.CSRF}, "reply_event": {"context-reply"}, "reply_revision": {fmt.Sprint(before.Card.Revision)}, "reply_disposition": {ReplyQueueOwner}, "reply_navigation": {"stay"}, "post_kind": {CommentInformation}, "body": {"Owner can handle this"}}
	w = request("POST", path+"/posts", reply, "X-Wall-Reply")
	if w.Code != 204 || query().Card.NextActor != NextOwner || len(query().Posts) != len(before.Posts)+1 {
		t.Fatal(w.Code, w.Body.String(), query())
	}
	after := query()
	if e = s.sendCard(c.ID, after.Card.Revision, "agent", a.ID); e != nil {
		t.Fatal(e)
	}
	queued := query()
	options := url.Values{"csrf": {session.CSRF}, "option_event": {"context-option"}, "option_revision": {fmt.Sprint(queued.Card.Revision)}, "reply_disposition": {ReplyQueueOwner}, "reply_navigation": {"stay"}}
	w = request("POST", path+"/options", options, "X-Wall-Options")
	if w.Code != 204 || query().Card.NextActor != NextOwner || len(query().Posts) != len(queued.Posts) {
		t.Fatal(w.Code, w.Body.String(), query())
	}
	// Exact options replay returns the receipt; a stale fresh event rejects.
	w = request("POST", path+"/options", options, "X-Wall-Options")
	if w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	options.Set("option_event", "new-stale")
	w = request("POST", path+"/options", options, "X-Wall-Options")
	if w.Code != 409 {
		t.Fatal(w.Code, w.Body.String())
	}
}
