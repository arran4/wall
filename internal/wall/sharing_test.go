package wall

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestSharingNamedGrantAssignmentAndMembershipGuards(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Bootstrap("synthetic-owner-password"); err != nil {
		t.Fatal(err)
	}
	token, session, err := s.Login("synthetic-owner-password")
	if err != nil {
		t.Fatal(err)
	}
	a, _, err := s.AddAgent("Same name", []string{"agent:shared", "agent:a-only"}, true)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := s.AddAgent("Same name", []string{"agent:shared"}, false)
	if err != nil {
		t.Fatal(err)
	}
	c, _, err := s.AddAgent("Replacement", []string{"agent:replacement"}, true)
	if err != nil {
		t.Fatal(err)
	}
	card, err := s.Put(owner, Put{Title: "Sharing fixture", Status: "inbox", Tags: []string{"custom:unassociated", "agent:a-only"}, Labels: []string{"review"}, NextActor: NextOwner})
	if err != nil {
		t.Fatal(err)
	}
	get := func() Card {
		t.Helper()
		x, e := s.Get(owner, card.ID, 0, 1)
		if e != nil {
			t.Fatal(e)
		}
		return x.Card
	}
	snapshot := func(tag string) string {
		t.Helper()
		choices, e := s.assignmentChoices()
		if e != nil {
			t.Fatal(e)
		}
		return sharingSnapshot(choices, tag)
	}
	current := get()
	apply := func(action, selection, tag, fingerprint string, ack bool) (Card, error) {
		t.Helper()
		return s.editSharing(owner, card.ID, get().Revision, action, selection, tag, fingerprint, ack)
	}
	// Custom exact tags cannot bypass the named-principal membership preview.
	if _, err = apply("custom", "", "agent:shared", "", false); !errors.Is(err, ErrInvalid) {
		t.Fatal("associated custom grant accepted", err)
	}
	if _, err = s.editSharing(Principal{ID: a.ID}, card.ID, current.Revision, "add", a.ID+"|agent:shared", "", snapshot("agent:shared"), false); !errors.Is(err, ErrScope) {
		t.Fatal("agent wrote owner-only sharing", err)
	}
	if _, err = apply("add", a.ID+"|agent:shared", "", "wrong", false); !errors.Is(err, ErrConflict) {
		t.Fatal("invalid membership preview accepted", err)
	}
	if _, err = apply("add", a.ID+"|agent:shared", "", snapshot("agent:shared"), false); err != nil {
		t.Fatal(err)
	}
	x := get()
	if !contains(x.Tags, "agent:shared") || !contains(x.Tags, "custom:unassociated") || x.Assignment != nil || x.Status != current.Status || x.NextActor != NextOwner || !contains(x.Labels, "review") {
		t.Fatal("add changed unrelated card fields", x)
	}
	app, err := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	req := func(method, path string, form url.Values, browser bool, origin string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://example.test"+path, strings.NewReader(form.Encode()))
		if browser {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	path := "/cards/" + card.ID
	w := req("GET", path, nil, true, "")
	html := w.Body.String()
	for _, want := range []string{"Access +", `data-sharing-trigger="` + card.ID + `"`, `data-sharing-row="agent:shared"`, "Same name", a.ID, b.ID, "loses access if this grant is removed", "retains access via another grant", "Manage access and sharing", "sharing-agent-catalog", "Reassign agent", "Remove exact grant", "Include in query", "Exclude from query"} {
		if w.Code != 200 || !strings.Contains(html, want) {
			t.Fatal("missing sharing UI", want, w.Code)
		}
	}
	if strings.Count(html, `data-sharing-editor="`+card.ID+`"`) != 1 || strings.Contains(html, "Change exact access tag") {
		t.Fatal("duplicate editor or old free-text primary form")
	}
	w = req("GET", "/?q=Sharing", nil, true, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `data-sharing-trigger="`+card.ID+`"`) || strings.Count(w.Body.String(), `data-sharing-editor="`+card.ID+`"`) != 1 {
		t.Fatal("queue access editor", w.Code)
	}
	form := url.Values{"csrf": {session.CSRF}, "expected_revision": {strconv.FormatInt(x.Revision, 10)}, "action": {"reassign"}, "selection": {a.ID + "|agent:shared"}, "snapshot": {snapshot("agent:shared")}}
	if w = req("POST", path+"/sharing", form, false, "https://example.test"); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w = req("POST", path+"/sharing", form, true, "https://other.test"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	form.Set("csrf", "wrong")
	if w = req("POST", path+"/sharing", form, true, "https://example.test"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	form.Set("csrf", session.CSRF)
	if w = req("POST", path+"/sharing", form, true, "https://example.test"); w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	x = get()
	if x.Assignment == nil || x.Assignment.AgentID != a.ID || !x.Assignment.Reachable || !contains(x.Tags, "agent:a-only") || x.NextActor != NextOwner || x.Status != current.Status {
		t.Fatal("reassignment changed routing or grants", x)
	}
	if _, err = apply("remove", "", "agent:shared", snapshot("agent:shared"), false); !errors.Is(err, ErrInvalid) {
		t.Fatal("assigned grant removal not guarded", err)
	}
	if _, err = apply("remove", "", "agent:shared", snapshot("agent:shared"), true); err != nil {
		t.Fatal(err)
	}
	x = get()
	if contains(x.Tags, "agent:shared") || x.Assignment == nil || x.Assignment.Reachable || x.Assignment.AgentID != a.ID || x.NextActor != NextOwner || !contains(x.Tags, "agent:a-only") {
		t.Fatal("removal silently altered assignment or retained grant", x)
	}
	if _, err = apply("reassign", c.ID+"|agent:replacement", "", snapshot("agent:replacement"), false); err != nil {
		t.Fatal(err)
	}
	x = get()
	if x.Assignment == nil || x.Assignment.AgentID != c.ID || !x.Assignment.Reachable || !contains(x.Tags, "agent:replacement") || !contains(x.Tags, "agent:a-only") || x.NextActor != NextOwner {
		t.Fatal(x)
	}
	stale := snapshot("agent:shared")
	if _, _, err = s.AddAgent("Intervening agent", []string{"agent:shared"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err = apply("add", a.ID+"|agent:shared", "", stale, false); !errors.Is(err, ErrConflict) {
		t.Fatal("changed membership accepted", err)
	}
	if contains(get().Tags, "agent:shared") {
		t.Fatal("stale add exposed card")
	}
	if _, err = apply("custom", "", "custom:new", "", false); err != nil {
		t.Fatal(err)
	}
	if !contains(get().Tags, "custom:new") {
		t.Fatal("custom tag lost")
	}
}
