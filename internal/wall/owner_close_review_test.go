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

func TestOwnerCloseReviewAtomic(t *testing.T) {
	s, _ := newStore(t)
	agentP, _ := agent(t, s, "close review agent", "access:review")
	c, e := s.Put(owner, Put{Title: "Owner close review", NextActor: NextOwner, Tags: []string{"access:review"}})
	if e != nil {
		t.Fatal(e)
	}
	add := func(body, kind string, private bool) Post {
		t.Helper()
		actor := owner
		if private {
			actor = agentP
		}
		p, e := s.AppendEventWithMetadata(actor, c.ID, body, private, nil, "", PostMetadata{Kind: kind})
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	first := add("Required task", CommentAction, false)
	second := add("Optional alternative", CommentAction, false)
	legacy := add("Old unclassified step", CommentLegacy, false)
	private := add("Private note", CommentLegacy, true)
	add("Information", CommentInformation, false)
	c, snap, e := s.closeReview(owner, c.ID)
	if e != nil || len(snap.Posts) != 3 {
		t.Fatal(snap, e)
	}
	in := closeReviewInput{Revision: c.Revision, Snapshot: snap.Digest(), Reason: "Required operation verified", Navigation: navStay, Choices: []closeReviewChoice{{first.ID, "completed", "Verified by owner"}, {second.ID, "skipped", "Optional alternative unnecessary"}}}
	if _, e = s.applyCloseReview(owner, c.ID, "review", in); !errors.Is(e, ErrOpenActions) {
		t.Fatal(e)
	}
	fresh, e := s.Get(owner, c.ID, 0, 50)
	if e != nil || fresh.Card.OpenActions != 2 || fresh.Card.OpenLegacyComments != 1 || fresh.Card.Status == "done" {
		t.Fatal(fresh.Card, e)
	}
	in.Choices = append(in.Choices, closeReviewChoice{legacy.ID, "completed", "Checked old output"}, closeReviewChoice{private.ID, "skipped", "Must never be writable"})
	if _, e = s.applyCloseReview(owner, c.ID, "review", in); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	in.Choices = in.Choices[:3]
	if _, e = s.applyCloseReview(Principal{ID: "agent"}, c.ID, "review", in); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	// Ordinary individual resolution does not necessarily advance card revision.
	// The complete snapshot guard must still reject an independently resolved post.
	if _, e = s.SetPostResolution(owner, c.ID, second.ID, ResolutionInput{Done: true, Outcome: "skipped", Evidence: "Optional previous waiver"}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.applyCloseReview(owner, c.ID, "review", in); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	c, snap, e = s.closeReview(owner, c.ID)
	if e != nil {
		t.Fatal(e)
	}
	in.Revision, in.Snapshot = c.Revision, snap.Digest()
	in.Choices = []closeReviewChoice{{first.ID, "completed", "Verified by owner"}, {legacy.ID, "skipped", "Old optional step waived"}}
	one, e := s.applyCloseReview(owner, c.ID, "review", in)
	if e != nil || one.Revision <= c.Revision {
		t.Fatal(one, e)
	}
	two, e := s.applyCloseReview(owner, c.ID, "review", in)
	if e != nil || one != two {
		t.Fatal(two, e)
	}
	in.Reason = "Changed reason"
	if _, e = s.applyCloseReview(owner, c.ID, "review", in); !errors.Is(e, errMutationEventConflict) {
		t.Fatal(e)
	}
	fresh, e = s.Get(owner, c.ID, 0, 50)
	if e != nil || fresh.Card.Status != "done" || fresh.Card.NextActor != NextNone || fresh.Card.OpenActions != 0 || fresh.Card.SkippedActions != 2 || fresh.Card.StatusReason != "Required operation verified" {
		t.Fatal(fresh.Card, e)
	}
	for _, p := range fresh.Posts {
		switch p.ID {
		case first.ID:
			if p.ResolutionOutcome != "completed" || p.ResolvedBy != owner.ID || p.ResolvedEvidence != "Verified by owner" {
				t.Fatal(p)
			}
		case legacy.ID:
			if p.ResolutionOutcome != "skipped" || p.ResolvedEvidence != "Old optional step waived" {
				t.Fatal(p)
			}
		case private.ID:
			if p.Done {
				t.Fatal("private note resolved")
			}
		}
	}
	var history int
	if e = s.db.QueryRow("SELECT COUNT(*) FROM post_resolution_history WHERE post_id IN (?,?,?)", first.ID, second.ID, legacy.ID).Scan(&history); e != nil || history != 3 {
		t.Fatal(history, e)
	}
}

func TestOwnerCloseReviewHTTP(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-close-review-password"); e != nil {
		t.Fatal(e)
	}
	cookie, sess, e := s.Login("synthetic-close-review-password")
	if e != nil {
		t.Fatal(e)
	}
	agentP, _ := agent(t, s, "close review agent", "access:review")
	c, e := s.Put(owner, Put{Title: "Owner review page", NextActor: NextOwner, Tags: []string{"access:review"}})
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.AppendEventWithMetadata(owner, c.ID, "Visible required task", false, nil, "", PostMetadata{Kind: CommentAction})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.AppendEventWithMetadata(agentP, c.ID, "PRIVATE SENTINEL", true, nil, "", PostMetadata{Kind: CommentLegacy}); e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://wall.example"})
	if e != nil {
		t.Fatal(e)
	}
	do := func(method, path string, form url.Values, auth bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://wall.example"+path, strings.NewReader(form.Encode()))
		if auth {
			req.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		}
		req.Header.Set("Origin", "http://wall.example")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, req)
		return w
	}
	path := "/cards/" + c.ID + "/close-review"
	queue := pageData{View: "queue", Search: "=Status(inbox)", Card: c}
	reviewURL, e := url.Parse(queue.CloseReviewURL())
	if e != nil {
		t.Fatal(e)
	}
	token := reviewURL.Query().Get("origin")
	origin, e := parseQueueOrigin(token)
	if e != nil || origin.ID != c.ID || origin.Search != queue.Search || reviewURL.Query().Get("navigation") != navBack {
		t.Fatal(reviewURL, e)
	}

	w := do("GET", path, nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Visible required task") || strings.Contains(w.Body.String(), "PRIVATE SENTINEL") || !strings.Contains(w.Body.String(), "Optional step waived") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = do("GET", "/cards/"+c.ID, nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), "data-close-review-dialog") || !strings.Contains(w.Body.String(), "Review and close…") {
		t.Fatal(w.Code)
	}
	if w = do("GET", "/?q="+url.QueryEscape(queue.Search), nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), "navigation=back") || !strings.Contains(w.Body.String(), "Review and close…") {
		t.Fatal(w.Code, "missing queue review link")
	}
	if w = do("GET", path, nil, false); w.Code != 303 {
		t.Fatal(w.Code)
	}
	c, snap, e := s.closeReview(owner, c.ID)
	if e != nil {
		t.Fatal(e)
	}
	raw := fmt.Sprint(p.ID)
	form := url.Values{"csrf": {sess.CSRF}, "revision": {fmt.Sprint(c.Revision)}, "snapshot": {snap.Digest()}, "event": {"test-owner-close"}, "reason": {"Verified objective"}, "origin": {token}, "navigation": {"back"}, "post_id": {raw}, "outcome_" + raw: {"completed"}, "evidence_" + raw: {"Verified required step"}}
	if w = do("POST", path, form, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	form.Set("csrf", "wrong")
	if w = do("POST", path, form, true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	form.Set("csrf", sess.CSRF)
	if w = do("POST", path, form, true); w.Code != 303 || w.Header().Get("Location") != origin.BackURL() {
		t.Fatal(w.Code, w.Header().Get("Location"), w.Body.String())
	}
	if w = do("POST", path, form, true); w.Code != 303 {
		t.Fatal(w.Code)
	}
	if w = do("GET", "/cards/"+c.ID, nil, true); w.Code != 200 || strings.Contains(w.Body.String(), "data-close-review-dialog") {
		t.Fatal(w.Code)
	}
}

func TestOwnerCloseReviewStaleBody(t *testing.T) {
	s, _ := newStore(t)
	c, e := s.Put(owner, Put{Title: "Stale body guard"})
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.AppendEventWithMetadata(owner, c.ID, "Old required task", false, nil, "", PostMetadata{Kind: CommentAction})
	if e != nil {
		t.Fatal(e)
	}
	c, snap, e := s.closeReview(owner, c.ID)
	if e != nil {
		t.Fatal(e)
	}
	in := closeReviewInput{Revision: c.Revision, Snapshot: snap.Digest(), Reason: "Verified", Choices: []closeReviewChoice{{p.ID, "completed", "Verified old task"}}}
	if e = s.editOwnerComment(owner, c.ID, p.ID, 1, "Changed required task"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.applyCloseReview(owner, c.ID, "old-body", in); !errors.Is(e, ErrConflict) {
		t.Fatal("stale body accepted", e)
	}
	fresh, e := s.Get(owner, c.ID, 0, 20)
	if e != nil || fresh.Card.Status == "done" || fresh.Card.OpenActions != 1 {
		t.Fatal(fresh.Card, e)
	}
}
