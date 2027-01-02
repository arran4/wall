package wall

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestFooterChoicesCommitAndFreshOrigin(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-footer-password"); e != nil {
		t.Fatal(e)
	}
	tok, sess, e := s.Login("synthetic-footer-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	p, _ := agent(t, s, "Writer", "access:footer")
	assignment := &CardAssignment{AgentID: p.ID, Tag: "access:footer"}
	add := func(title string, assign *CardAssignment) Card {
		t.Helper()
		c, e := s.Capture(Put{Title: title, Tags: []string{"access:footer"}}, "", assign)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	a, b, c, d, last := add("Footer A", nil), add("Footer B", nil), add("Footer C", assignment), add("Footer D", assignment), add("Footer E", nil)
	o := queueOrigin{Search: `=AND(Text("Footer") ActionFor(owner)) OrderBy(title,asc)`, Name: "Owner queue", Path: "/", Opened: 111}
	req := func(method, path string, values url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://example.test"+path, strings.NewReader(values.Encode()))
		r.Header.Set("Origin", "https://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	action := func(card Card, origin queueOrigin, choice string, revision int64) *httptest.ResponseRecorder {
		t.Helper()
		return req("POST", card.URL+"/footer-action", url.Values{"csrf": {sess.CSRF}, "expected_revision": {strconv.FormatInt(revision, 10)}, "origin": {origin.token()}, "footer_action": {choice}})
	}
	pref := func(want string) {
		t.Helper()
		v, e := s.footerPreference(owner)
		if e != nil || v != want {
			t.Fatal(v, e)
		}
	}
	get := func(id string) Card {
		t.Helper()
		v, e := s.Get(owner, id, 0, 1)
		if e != nil {
			t.Fatal(e)
		}
		return v.Card
	}
	path := func(w *httptest.ResponseRecorder, want string) {
		t.Helper()
		u, e := url.Parse(w.Header().Get("Location"))
		if w.Code != 303 || e != nil || u.Path != want {
			t.Fatal(w.Code, u, w.Body.String(), e)
		}
	}
	pref(footerNext)
	w := req("GET", originCardURL(a, o), nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `data-footer-mode="reply"`) || !strings.Contains(w.Body.String(), "Next in current search") || !strings.Contains(w.Body.String(), `data-action-once aria-describedby="footer-remembered"> This time only`) || strings.Contains(w.Body.String(), `data-action-once checked`) {
		t.Fatal(w.Code)
	}
	w = req("GET", originCardURL(b, o), nil)
	if w.Code != 200 || get(b.ID).Revision != b.Revision {
		t.Fatal("navigation mutated card", w.Code)
	}
	pref(footerNext)
	w = action(a, o.forCard(a), footerCloseNext, a.Revision+1)
	if w.Code != 409 {
		t.Fatal("stale action", w.Code)
	}
	pref(footerNext)
	w = action(a, o.forCard(a), footerCloseNext, a.Revision)
	path(w, b.URL)
	pref(footerCloseNext)
	if get(a.ID).Status != "done" || get(b.ID).Revision != b.Revision {
		t.Fatal("close or target changed")
	}
	u, _ := url.Parse(w.Header().Get("Location"))
	origin, e := parseQueueOrigin(u.Query().Get("origin"))
	if e != nil || origin.ID != b.ID || origin.Opened != o.Opened || origin.Search != o.Search {
		t.Fatal(origin, e)
	}
	w = req("GET", originCardURL(b, o), nil)
	if !strings.Contains(w.Body.String(), `data-footer-mode="reply"`) || strings.Contains(w.Body.String(), `name="footer_action"`) {
		t.Fatal("legacy global close preference must not become the new primary")
	}
	// A separate tab chooses back while preserving its own descending query.
	reverse := queueOrigin{Search: `=AND(Text("Footer") ActionFor(owner)) OrderBy(title,desc)`, Name: "Reverse", Path: "/", Opened: 222}.forCard(b)
	w = action(b, reverse, footerCloseBack, b.Revision)
	if w.Code != 303 || w.Header().Get("Location") != reverse.BackURL() {
		t.Fatal(w.Code, w.Header())
	}
	pref(footerCloseBack)
	w = action(c, o.forCard(c), footerAgentNext, c.Revision)
	path(w, d.URL)
	pref(footerAgentNext)
	if x := get(c.ID); x.Status != "inbox" || x.NextActor != NextAssignedAgent {
		t.Fatal(x)
	}
	if get(d.ID).Revision != d.Revision {
		t.Fatal("successor mutated")
	}
	w = req("GET", originCardURL(c, o), nil)
	if !strings.Contains(w.Body.String(), `data-footer-mode="reply"`) || strings.Contains(w.Body.String(), `name="footer_action"`) {
		t.Fatal("legacy global agent preference must not be surfaced as an action")
	}
	w = action(d, o.forCard(d), footerAgentBack, d.Revision)
	if w.Code != 303 || w.Header().Get("Location") != o.BackURL() {
		t.Fatal(w.Code, w.Header())
	}
	pref(footerAgentBack)
	if get(d.ID).NextActor != NextAssignedAgent {
		t.Fatal(get(d.ID))
	}
	w = action(last, o.forCard(last), footerAgentNext, last.Revision)
	if w.Code != 409 {
		t.Fatal("ineligible agent handoff", w.Code)
	}
	pref(footerAgentBack)
	// Explicit reset and no-next fallback: preference only, not the card.
	w = action(last, o.forCard(last), footerNext, last.Revision)
	if w.Code != 303 || w.Header().Get("Location") != o.BackURL() || get(last.ID).Revision != last.Revision {
		t.Fatal(w.Code, w.Header(), get(last.ID))
	}
	pref(footerNext)
	w = action(last, o.forCard(last), footerCloseNext, last.Revision)
	if w.Code != 303 || w.Header().Get("Location") != o.BackURL() {
		t.Fatal(w.Code, w.Header())
	}
	pref(footerCloseNext)
	if _, e = s.applyFooterAction(p, c.ID, get(c.ID).Revision, footerCloseBack); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	other, _ := newStore(t)
	if v, e := other.footerPreference(owner); e != nil || v != footerNext {
		t.Fatal(v, e)
	}
}

func TestFooterGuardsAndPreferenceRollback(t *testing.T) {
	s, now := newStore(t)
	p, _ := agent(t, s, "Writer", "access:footer")
	assign := &CardAssignment{AgentID: p.ID, Tag: "access:footer"}
	add := func(title, status string) Card {
		t.Helper()
		c, e := s.Capture(Put{Title: title, Status: status, StatusReason: fixtureWaitingReason(status), Tags: []string{"access:footer"}}, "", assign)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	for _, status := range []string{"blocked", "hold"} {
		c := add(status, status)
		for _, choice := range []string{footerCloseBack, footerAgentNext} {
			if _, e := s.applyFooterAction(owner, c.ID, c.Revision, choice); !errors.Is(e, ErrConflict) {
				t.Fatal(status, choice, e)
			}
		}
	}
	c := add("scheduled", "inbox")
	timer, e := s.ScheduleCard(owner, ScheduleInput{CardID: c.ID, ExpectedRevision: c.Revision, EventID: "timer", DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: NextOwner}})
	if e != nil {
		t.Fatal(e)
	}
	for _, choice := range []string{footerCloseNext, footerAgentBack} {
		if _, e = s.applyFooterAction(owner, c.ID, timer.Card.Revision, choice); !errors.Is(e, ErrConflict) {
			t.Fatal(choice, e)
		}
	}
	open := add("open", "inbox")
	if _, e = s.AppendEventWithMetadata(owner, open.ID, "Action", false, nil, "action", PostMetadata{Kind: CommentAction}); e != nil {
		t.Fatal(e)
	}
	th, e := s.Get(owner, open.ID, 0, 1)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.applyFooterAction(owner, open.ID, th.Card.Revision, footerCloseNext); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	legacy := add("legacy", "inbox")
	if _, e = s.AppendEventWithMetadata(owner, legacy.ID, "Unclassified", false, nil, "legacy", PostMetadata{Kind: CommentLegacy}); e != nil {
		t.Fatal(e)
	}
	th, e = s.Get(owner, legacy.ID, 0, 1)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.applyFooterAction(owner, legacy.ID, th.Card.Revision, footerCloseNext); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	revoked := add("revoked", "inbox")
	if e = s.Revoke(p.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.applyFooterAction(owner, revoked.ID, revoked.Revision, footerAgentBack); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	closeCard, e := s.Put(owner, Put{Title: "Rollback"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(`CREATE TRIGGER fail_footer_pref BEFORE INSERT ON user_preferences WHEN NEW.name='footer_action' BEGIN SELECT RAISE(ABORT,'synthetic preference failure'); END`); e != nil {
		t.Fatal(e)
	}
	if _, e = s.applyFooterAction(owner, closeCard.ID, closeCard.Revision, footerCloseNext); e == nil {
		t.Fatal("preference failure committed")
	}
	th, e = s.Get(owner, closeCard.ID, 0, 1)
	if e != nil || th.Card.Status != "inbox" || th.Card.Revision != closeCard.Revision {
		t.Fatal(th, e)
	}
	if pref, e := s.footerPreference(owner); e != nil || pref != footerNext {
		t.Fatal(pref, e)
	}
}

func TestFooterPreviousDispositionLinkedAndDirectional(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Bootstrap("synthetic-previous-password"); err != nil {
		t.Fatal(err)
	}
	token, session, err := s.Login("synthetic-previous-password")
	if err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	p, _ := agent(t, s, "Writer", "access:previous")
	assign := &CardAssignment{AgentID: p.ID, Tag: "access:previous"}
	add := func(title string) Card {
		t.Helper()
		c, err := s.Capture(Put{Title: title, Tags: []string{"access:previous"}}, "", assign)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	a, b, c := add("Previous A"), add("Previous B"), add("Previous C")
	origin := queueOrigin{Search: `=AND(Text("Previous") ActionFor(owner)) OrderBy(title,asc)`, Name: "Previous fixture", Path: "/", Opened: 123}
	get := func(card Card) Card {
		t.Helper()
		th, err := s.Get(owner, card.ID, 0, 1)
		if err != nil {
			t.Fatal(err)
		}
		return th.Card
	}
	req := func(method, path string, values url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://example.test"+path, strings.NewReader(values.Encode()))
		r.Header.Set("Origin", "https://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	action := func(card Card, choice string, rev int64) *httptest.ResponseRecorder {
		t.Helper()
		return req("POST", card.URL+"/footer-action", url.Values{"csrf": {session.CSRF}, "expected_revision": {strconv.FormatInt(rev, 10)}, "origin": {origin.forCard(card).token()}, "footer_action": {choice}})
	}
	destination := func(w *httptest.ResponseRecorder, card Card) {
		t.Helper()
		u, err := url.Parse(w.Header().Get("Location"))
		if err != nil || w.Code != http.StatusSeeOther || u.Path != card.URL {
			t.Fatal(w.Code, w.Header(), err)
		}
		got, err := parseQueueOrigin(u.Query().Get("origin"))
		if err != nil || got.ID != card.ID || got.Search != origin.Search || got.Opened != origin.Opened {
			t.Fatal(got, err)
		}
	}
	// Previous commits the current card, not its predecessor. Preserve the
	// original query even though the current card falls out of owner inbox.
	if w := action(b, footerClosePrevious, b.Revision+1); w.Code != 409 {
		t.Fatal("stale previous action", w.Code)
	}
	destination(action(b, footerClosePrevious, b.Revision), a)
	if get(b).Status != "done" || get(a).Revision != a.Revision || get(c).Revision != c.Revision {
		t.Fatal("wrong card mutated")
	}
	w := req("GET", originCardURL(a, origin), nil)
	if !strings.Contains(w.Body.String(), `data-footer-mode="reply"`) || strings.Contains(w.Body.String(), `name="footer_action"`) {
		t.Fatal("legacy preference auto-selected an action")
	}
	w = req("GET", originCardURL(b, origin), nil)
	html := w.Body.String()
	if !strings.Contains(html, `data-option-close-reason="This card is already closed or terminal."`) ||
		!strings.Contains(html, "Previous in current search") || !strings.Contains(html, "Next in current search") {
		t.Fatal("closed card did not retain harmless directional navigation")
	}
	destination(action(get(b), footerPrevious, get(b).Revision), a)
	if get(b).Status != "done" || get(a).Revision != a.Revision {
		t.Fatal("previous preference-only reset mutated a card")
	}
	destination(action(c, footerAgentPrevious, c.Revision), a)
	if get(c).NextActor != NextAssignedAgent || get(a).Revision != a.Revision {
		t.Fatal("agent & previous routed the wrong card")
	}
	w = req("GET", originCardURL(a, origin), nil)
	if !strings.Contains(w.Body.String(), `data-footer-mode="reply"`) || strings.Contains(w.Body.String(), `name="footer_action"`) {
		t.Fatal("legacy assigned-agent preference auto-selected an action")
	}
	// First eligible card has no predecessor and returns to the source queue.
	w = action(a, footerPrevious, a.Revision)
	if w.Code != 303 || w.Header().Get("Location") != origin.BackURL() || get(a).Revision != a.Revision {
		t.Fatal("no predecessor did not return to queue", w.Code, w.Header())
	}
}
