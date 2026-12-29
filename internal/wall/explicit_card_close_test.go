package wall

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestExplicitCardClosureInitialAppendBatchAndBrowser(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "writer", "project:test")
	initial, e := s.put(owner, Put{Title: "Initial resolution", NextActor: NextOwner}, "Verified initial action", nil, PostMetadata{Kind: CommentAction, Done: boolComment(true)}, nil, true)
	if e != nil || initial.Status != "inbox" || initial.NextActor != NextOwner || initial.OpenActions != 0 || initial.ActionCount != 1 {
		t.Fatal(initial, e)
	}
	c := relationPut(t, s, "Append source", "inbox", "project:test")
	target := relationPut(t, s, "Dependent", "blocked", "project:test")
	rule := relationAdd(t, s, Relation{SourceID: c.ID, TargetID: target.ID, Condition: Condition{Status: "done"}, Action: RelationAction{Status: "inbox"}})
	meta := PostMetadata{Kind: CommentAction, Done: boolComment(true), ResolutionEvidence: "Verified append"}
	done, e := s.AppendEventWithMetadata(p, c.ID, "Verified step", false, nil, "verified", meta)
	if e != nil || !done.Done || done.CardStatus != "inbox" || done.NextActor != NextOwner {
		t.Fatal(done, e)
	}
	item := CardBatch{Items: []CardBatchItem{{EventID: "verified-batch", CardID: c.ID, Posts: []BatchPost{{Body: "Verified second step", Kind: CommentAction, Done: boolComment(true), ResolutionEvidence: "Verified batch"}}}}}
	receipt, e := s.ApplyCardBatch(p, item)
	if e != nil || len(receipt.Items) != 1 || receipt.Items[0].Status != "applied" {
		t.Fatal(receipt, e)
	}
	replay, e := s.ApplyCardBatch(p, item)
	if e != nil || replay.Items[0].Status != "replayed" {
		t.Fatal(replay, e)
	}
	pending, e := s.AppendEventWithMetadata(p, c.ID, "Final step", false, nil, "pending", PostMetadata{Kind: CommentAction})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	submit := func(path string, fields url.Values) *httptest.ResponseRecorder {
		t.Helper()
		fields.Set("csrf", session.CSRF)
		r := httptest.NewRequest(http.MethodPost, "https://example.test"+path, strings.NewReader(fields.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://example.test")
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	current := relationGet(t, s, c.ID)
	if w := submit("/cards/"+c.ID+"/done", url.Values{"expected_revision": {fmt.Sprint(current.Revision)}}); w.Code != 409 {
		t.Fatal("premature close", w.Code)
	}
	if w := submit(fmt.Sprintf("/cards/%s/posts/%d/done", c.ID, pending.ID), url.Values{"done": {"1"}}); w.Code != 303 {
		t.Fatal("resolve", w.Code, w.Body)
	}
	current = relationGet(t, s, c.ID)
	if current.Status != "inbox" || current.NextActor != NextOwner || current.OpenActions != 0 || current.ActionCount != 3 || relationGet(t, s, target.ID).Status != "blocked" {
		t.Fatal(current)
	}
	var runs int
	if e = s.db.QueryRow("SELECT count(*) FROM relation_runs WHERE rule_id=?", rule.ID).Scan(&runs); e != nil || runs != 0 {
		t.Fatal("resolution activated rule", runs, e)
	}
	if w := submit("/cards/"+c.ID+"/done", url.Values{"expected_revision": {fmt.Sprint(current.Revision)}}); w.Code != 303 {
		t.Fatal("explicit close", w.Code, w.Body)
	}
	if relationGet(t, s, c.ID).Status != "done" || relationGet(t, s, target.ID).Status != "inbox" {
		t.Fatal("explicit close did not activate rule")
	}
}
