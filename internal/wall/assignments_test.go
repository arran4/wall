package wall

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestQuickCaptureAssignment(t *testing.T) {
	s, _ := newStore(t)
	first, tok, e := s.AddAgent("Reviewer", []string{"agent:review", "agent:shared"})
	if e != nil {
		t.Fatal(e)
	}
	peer, peerTok, e := s.AddAgent("Peer", []string{"agent:shared"})
	if e != nil {
		t.Fatal(e)
	}
	outside, outsideTok, e := s.AddAgent("Outside", []string{"agent:outside"})
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.Authenticate(tok)
	if e != nil {
		t.Fatal(e)
	}
	other, e := s.Authenticate(peerTok)
	if e != nil {
		t.Fatal(e)
	}
	third, e := s.Authenticate(outsideTok)
	if e != nil {
		t.Fatal(e)
	}
	body := "\n  A first line of the task\nMore details to triage"
	card, e := s.Capture(Put{Labels: []string{"needs-review"}}, body, &CardAssignment{AgentID: first.ID, Tag: "agent:shared"})
	if e != nil || card.Title != "A first line of the task" || card.Assignment == nil || !card.Assignment.Pending || len(card.Tags) != 1 || card.Tags[0] != "agent:shared" {
		t.Fatal(card, e)
	}
	ownerThread, e := s.Get(owner, card.ID, 0, 10)
	if e != nil || len(ownerThread.Posts) != 1 || ownerThread.Posts[0].Body != strings.TrimSpace(body) {
		t.Fatal(ownerThread, e)
	}
	for _, principal := range []Principal{p, other} {
		thread, e := s.Get(principal, card.ID, 0, 10)
		if e != nil {
			t.Fatal(e)
		}
		if principal.ID == p.ID && thread.Card.Assignment == nil || principal.ID == other.ID && thread.Card.Assignment != nil {
			t.Fatal(thread.Card)
		}
	}
	if _, e = s.Get(third, card.ID, 0, 10); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	for _, principal := range []Principal{p, other, third} {
		page, e := s.List(principal, Filter{Status: "all", TriagePending: true})
		if e != nil {
			t.Fatal(e)
		}
		want := 0
		if principal.ID == p.ID {
			want = 1
		}
		if len(page.Cards) != want {
			t.Fatal(page)
		}
	}
	if _, e = s.SetAssignment(other, card.ID, card.Revision, nil, true); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if _, e = s.SetAssignment(p, card.ID, card.Revision, &CardAssignment{AgentID: peer.ID, Tag: "agent:shared"}, false); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	c, e := s.SetAssignment(p, card.ID, card.Revision, nil, true)
	if e != nil || c.Assignment.Pending || c.Revision != card.Revision+1 {
		t.Fatal(c, e)
	}
	if _, e = s.SetAssignment(owner, c.ID, card.Revision, nil, false); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	c, e = s.SetAssignment(owner, c.ID, c.Revision, &CardAssignment{AgentID: outside.ID, Tag: "agent:outside"}, false)
	if e != nil || c.Assignment.AgentID != outside.ID || !c.Assignment.Pending || len(c.Tags) != 2 {
		t.Fatal(c, e)
	}
	if e = s.Revoke(outside.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.PurgeAgent(outside.ID, 2); !errors.Is(e, ErrConflict) {
		t.Fatal("assigned agent purged", e)
	}
	c, e = s.SetAssignment(owner, c.ID, c.Revision, nil, false)
	if e != nil || c.Assignment != nil || len(c.Tags) != 2 {
		t.Fatal(c, e)
	}
	if _, e = s.Capture(Put{}, body, &CardAssignment{AgentID: first.ID, Tag: "agent:outside"}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	page, e := s.List(owner, Filter{Status: "all"})
	if e != nil || len(page.Cards) != 1 {
		t.Fatal(page, e)
	}
	c, e = s.Capture(Put{}, strings.Repeat("🐦", 100), nil)
	if e != nil || len(c.Title) > 200 || !strings.HasSuffix(c.Title, "…") {
		t.Fatal(c, e)
	}
}

func TestCaptureNoJSOwnerForm(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	a, _, e := s.AddAgent("Reviewer", []string{"agent:review"})
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	h := app.Handler()
	req := func(method, path string, values url.Values, authenticated bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://example.test"+path, strings.NewReader(values.Encode()))
		r.Header.Set("Origin", "https://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if authenticated {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := req("GET", "/", nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Title (optional)") || !strings.Contains(w.Body.String(), ">Advanced</summary>") || strings.Contains(w.Body.String(), "name=\"post_done\"") || !strings.Contains(w.Body.String(), a.ID+"|agent:review") {
		t.Fatal(w.Code, w.Body)
	}
	values := url.Values{"body": {"Quick capture\nFurther text"}, "assignment": {a.ID + "|agent:review"}, "labels": {"triage"}, "post_done": {"1"}}
	if w = req("POST", "/cards", values, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w = req("POST", "/cards", values, true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	values.Set("csrf", session.CSRF)
	if w = req("POST", "/cards", values, true); w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	location := w.Header().Get("Location")
	thread, e := s.Get(owner, strings.TrimPrefix(location, "/cards/"), 0, 10)
	if e != nil || len(thread.Posts) != 1 || !thread.Posts[0].Done {
		t.Fatal(thread, e)
	}
	if w = req("GET", location, nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), "Awaiting triage by") || !strings.Contains(w.Body.String(), "Quick capture") {
		t.Fatal(w.Code, w.Body)
	}
	if w = req("GET", "/?view=triage", nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), "Quick capture") {
		t.Fatal(w.Code, w.Body)
	}
}

func TestAssignmentTableAdditiveCompatibility(t *testing.T) {
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	tx, e := db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	if e = applyLegacy(tx, 0, 17, true); e != nil {
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO cards(id,title,status,namespace,external_id,created,updated) VALUES('old','Old card','inbox','','',1,1); INSERT INTO tags VALUES('old','project:old')"); e != nil {
		t.Fatal(e)
	}
	reopened, e := OpenStore(db)
	if e != nil {
		t.Fatal(e)
	}
	thread, e := reopened.Get(owner, "old", 0, 10)
	if e != nil || thread.Card.Assignment != nil || thread.Card.Title != "Old card" || len(thread.Card.Tags) != 1 {
		t.Fatal(thread, e)
	}
	var v int
	if e = reopened.db.QueryRow("PRAGMA user_version").Scan(&v); e != nil || v != gooseBaselineVersion {
		t.Fatal(v, e)
	}
}

func TestCaptureActionMetadataAndAssignmentAtomic(t *testing.T) {
	s, _ := newStore(t)
	a, _, e := s.AddAgent("Review", []string{"agent:review"})
	if e != nil {
		t.Fatal(e)
	}
	assignment := &CardAssignment{AgentID: a.ID, Tag: "agent:review"}
	done := true
	if _, e = s.CaptureWithMetadata(Put{Title: "Invalid completed info"}, "Progress only", assignment, PostMetadata{Kind: CommentInformation, Done: &done}); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	if _, e = s.CaptureWithMetadata(Put{Title: "Invalid finished action", Status: "done"}, "Still open", assignment, PostMetadata{Kind: CommentAction}); !errors.Is(e, ErrOpenActions) {
		t.Fatal(e)
	}
	page, e := s.List(owner, Filter{Status: "all"})
	if e != nil || len(page.Cards) != 0 {
		t.Fatal(page, e)
	}
	c, e := s.CaptureWithMetadata(Put{}, "Review package", assignment, PostMetadata{Kind: CommentAction})
	if e != nil || c.Status != "inbox" || c.OpenActions != 1 || c.Assignment == nil || !c.Assignment.Pending {
		t.Fatal(c, e)
	}
	x, e := s.Get(owner, c.ID, 0, 10)
	if e != nil || len(x.Posts) != 1 || x.Posts[0].Kind != CommentAction || x.Posts[0].Done {
		t.Fatal(x, e)
	}
	c, e = s.CaptureWithMetadata(Put{}, "Already verified", nil, PostMetadata{Kind: CommentAction, Done: &done, ResolutionEvidence: "Verified exact result"})
	if e != nil || c.Status != "inbox" || c.NextActor != NextOwner || c.OpenActions != 0 {
		t.Fatal(c, e)
	}
	x, e = s.Get(owner, c.ID, 0, 10)
	if e != nil || !x.Posts[0].Done || x.Posts[0].ResolvedEvidence != "Verified exact result" || x.Posts[0].ResolutionOutcome != "completed" {
		t.Fatal(x, e)
	}
}
