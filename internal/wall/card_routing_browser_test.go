package wall

import (
	"bytes"
	"errors"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestAgentPreferenceDoesNotSendAndDirectOfferClaims(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "Gemini", "project:routing")
	b, _ := agent(t, s, "Gemini", "project:routing")
	reader, _ := agent(t, s, "Reader", "project:routing")
	if _, e := s.db.Exec("UPDATE agents SET can_write=0 WHERE id=?", reader.ID); e != nil {
		t.Fatal(e)
	}
	c, e := s.PutWithInitialPostKind(a, Put{Title: "Routing preference", Namespace: "project:routing", ExternalID: "routing-pref", Tags: []string{"project:routing"}, NextActor: NextOwner}, "Review", CommentAction)
	if e != nil {
		t.Fatal(e)
	}
	get := func() Card {
		t.Helper()
		v, e := s.Get(owner, c.ID, 0, 100)
		if e != nil {
			t.Fatal(e)
		}
		return v.Card
	}
	before := get()
	if e = s.setAgentPreference(c.ID, before.Revision, reader.ID); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if e = s.setAgentPreference(c.ID, before.Revision, b.ID); e != nil {
		t.Fatal(e)
	}
	named := get()
	if named.PreferredAgent != b.ID || named.NextActor != NextOwner || named.Assignment == nil || named.Assignment.AgentID != a.ID || named.ClaimPending || len(named.Tags) != 1 {
		t.Fatal(named)
	}
	if e = s.setAgentPreference(c.ID, named.Revision, firstAvailableAgent); e != nil {
		t.Fatal(e)
	}
	preferred := get()
	if preferred.PreferredAgent != firstAvailableAgent || preferred.NextActor != NextOwner || preferred.Assignment.AgentID != a.ID || preferred.ClaimPending {
		t.Fatal(preferred)
	}
	if e = s.sendCard(c.ID, named.Revision, "agent", firstAvailableAgent); !errors.Is(e, ErrConflict) {
		t.Fatal("stale send", e)
	}
	if e = s.sendCard(c.ID, preferred.Revision, "agent", firstAvailableAgent); e != nil {
		t.Fatal(e)
	}
	offered := get()
	if !offered.ClaimPending || offered.Assignment != nil || offered.NextActor != NextNone || offered.Status != "inbox" || offered.PreferredAgent != firstAvailableAgent {
		t.Fatal(offered)
	}
	if e = s.setAgentPreference(c.ID, offered.Revision, b.ID); e != nil {
		t.Fatal(e)
	}
	unchanged := get()
	if !unchanged.ClaimPending || unchanged.Assignment != nil || unchanged.NextActor != NextNone {
		t.Fatal(unchanged)
	}
	if _, e = s.ClaimCard(a, ClaimCardInput{c.ID, unchanged.Revision, "claim-direct"}); e != nil {
		t.Fatal(e)
	}
	claimed := get()
	if claimed.Assignment == nil || claimed.Assignment.AgentID != a.ID || claimed.NextActor != NextAssignedAgent || claimed.PreferredAgent != b.ID {
		t.Fatal(claimed)
	}
	if e = s.sendCard(c.ID, claimed.Revision, "agent", b.ID); e != nil {
		t.Fatal(e)
	}
	sent := get()
	if sent.Assignment.AgentID != b.ID || sent.NextActor != NextAssignedAgent || sent.ClaimPending {
		t.Fatal(sent)
	}
	if e = s.sendCard(c.ID, sent.Revision, NextOwner, ""); e != nil {
		t.Fatal(e)
	}
	returned := get()
	if returned.NextActor != NextOwner || returned.Assignment.AgentID != b.ID {
		t.Fatal(returned)
	}
	// Preference does not authorize override of lifecycle and no post is manufactured.
	blocked := "blocked"
	if _, e = s.Update(owner, Update{ID: c.ID, Status: &blocked, ExpectedRevision: &returned.Revision, StatusReason: "Waiting on external dependency"}); e != nil {
		t.Fatal(e)
	}
	if e = s.sendCard(c.ID, get().Revision, "agent", a.ID); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	thread, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || len(thread.Posts) != 1 || thread.Card.Status != "blocked" {
		t.Fatal(thread, e)
	}
}

func TestDerivedQueuePillKeepsWireStatesAndFriendlyChoices(t *testing.T) {
	s, _ := newStore(t)
	app, e := NewApp(s, Config{BaseURL: "http://localhost", BootstrapToken: "synthetic-routing-bootstrap-token"})
	if e != nil {
		t.Fatal(e)
	}
	a, _ := agent(t, s, "Gemini", "project:routing")
	b, _ := agent(t, s, "Gemini", "project:routing")
	c, e := s.PutWithInitialPostKind(a, Put{Title: "Queue", Namespace: "project:routing", ExternalID: "routing-queue", Tags: []string{"project:routing"}, NextActor: NextOwner}, "Review", CommentAction)
	if e != nil {
		t.Fatal(e)
	}
	choices, e := s.assignmentChoices()
	if e != nil {
		t.Fatal(e)
	}
	d := pageData{Card: c, View: "card", AssignmentChoices: choices, CSRF: "test"}
	if d.QueuePillLabel() != "My queue" || d.NextDisplay() != "you" {
		t.Fatal(d.QueuePillLabel(), d.NextDisplay())
	}
	for _, ch := range d.ReplyAgentChoices() {
		if !strings.Contains(d.AgentChoiceLabel(ch), ch.AgentID[:8]) {
			t.Fatal(ch)
		}
	}
	var render bytes.Buffer
	if e = app.tmpl.ExecuteTemplate(&render, "status-pill.gohtml", d); e != nil {
		t.Fatal(e)
	}
	for _, part := range []string{`class="pill state-pill inbox"`, `data-next-actor="owner"`, `Next: you`, `value="route_agent"`, `value="first_available"`, `name="preferred_agent"`} {
		if !strings.Contains(render.String(), part) {
			t.Fatal("missing", part)
		}
	}
	if e = s.sendCard(c.ID, c.Revision, "agent", b.ID); e != nil {
		t.Fatal(e)
	}
	v, e := s.Get(owner, c.ID, 0, 100)
	if e != nil {
		t.Fatal(e)
	}
	d.Card = v.Card
	if d.QueuePillLabel() != "Gemini" || d.NextDisplay() != "Gemini" || d.Card.Status != "inbox" || d.Card.NextActor != NextAssignedAgent {
		t.Fatal(d.Card, d.QueuePillLabel())
	}
	if e = s.sendCard(c.ID, v.Card.Revision, "agent", firstAvailableAgent); e != nil {
		t.Fatal(e)
	}
	v, e = s.Get(owner, c.ID, 0, 100)
	if e != nil {
		t.Fatal(e)
	}
	d.Card = v.Card
	if d.QueuePillLabel() != "Any agent" || d.NextDisplay() != "any agent" || d.Card.NextActor != NextNone {
		t.Fatal(d.Card, d.QueuePillLabel())
	}
}

func TestContextualBlockerUsesCanonicalPrerequisite(t *testing.T) {
	s, _ := newStore(t)
	app, e := NewApp(s, Config{BaseURL: "http://localhost", BootstrapToken: "synthetic-routing-bootstrap-token"})
	if e != nil {
		t.Fatal(e)
	}
	source, e := s.Put(owner, Put{Title: "Prerequisite"})
	if e != nil {
		t.Fatal(e)
	}
	target, e := s.Put(owner, Put{Title: "Dependent", NextActor: NextOwner})
	if e != nil {
		t.Fatal(e)
	}
	form := url.Values{"status": {"blocked"}, "expected_revision": {strconv.FormatInt(target.Revision, 10)}, "blocker_source": {source.ID}, "blocker_return_actor": {"owner"}}
	request := httptest.NewRequest("POST", "/cards/"+target.ID+"/update", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.SetPathValue("id", target.ID)
	if e = request.ParseForm(); e != nil {
		t.Fatal(e)
	}
	w := httptest.NewRecorder()
	app.updateCard(w, request, Session{})
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	v, e := s.Get(owner, target.ID, 0, 10)
	if e != nil || v.Card.Status != "blocked" || len(v.Prerequisites) != 1 || len(v.Prerequisites[0].Members) != 1 || v.Prerequisites[0].Members[0].SourceID != source.ID {
		t.Fatal(v, e)
	}
	done := "done"
	if _, e = s.Update(owner, Update{ID: source.ID, ExpectedRevision: &source.Revision, Status: &done}); e != nil {
		t.Fatal(e)
	}
	v, e = s.Get(owner, target.ID, 0, 10)
	if e != nil || v.Card.Status != "inbox" || v.Card.NextActor != NextOwner || !v.Prerequisites[0].Released {
		t.Fatal(v, e)
	}
}
