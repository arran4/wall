package wall

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestAgentGrantManagement(t *testing.T) {
	s, _ := newStore(t)
	a, token, e := s.AddAgent("Before", []string{"agent:old"}, true)
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.Authenticate(token)
	if e != nil {
		t.Fatal(e)
	}
	old, e := s.Put(owner, Put{Title: "Old", Tags: []string{"agent:old"}})
	if e != nil {
		t.Fatal(e)
	}
	next, e := s.Put(owner, Put{Title: "New", Tags: []string{"agent:new"}})
	if e != nil {
		t.Fatal(e)
	}
	post, e := s.Append(p, old.ID, "Written before rename", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	changes, e := s.ListChanges(p, ChangeFilter{})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.UpdateAgent(a.ID, "After", []string{"agent:new"}, false, a.Revision); e != nil {
		t.Fatal(e)
	}
	if e = s.UpdateAgent(a.ID, "Stale", []string{"agent:old"}, true, a.Revision); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	current, write, e := s.authenticateDirect(token)
	if e != nil || write || current.Name != "After" || current.ID != p.ID {
		t.Fatal(current, write, e)
	}
	if _, e = s.Get(current, old.ID, 0, 20); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	if _, e = s.Get(current, next.ID, 0, 20); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Append(p, next.ID, "Stale in-flight write", false, nil); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	page, e := s.ListChanges(current, ChangeFilter{Cursor: changes.NextCursor})
	if e != nil || !page.ResyncRequired {
		t.Fatal(page, e)
	}
	thread, e := s.Get(owner, old.ID, 0, 20)
	if e != nil || len(thread.Posts) != 1 || thread.Posts[0].ID != post.ID || thread.Posts[0].Author != "Before" {
		t.Fatal(thread, e)
	}
	if e = s.Revoke(a.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.PurgeAgent(a.ID, 3); !errors.Is(e, ErrConflict) {
		t.Fatal("historical agent removed", e)
	}
	empty, emptyToken, e := s.AddAgent("Unused", []string{"agent:new"}, false)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.PurgeAgent(empty.ID, 1); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if e = s.Revoke(empty.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.PurgeAgent(empty.ID, 2); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Authenticate(emptyToken); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	agents, e := s.Agents()
	if e != nil || len(agents) != 1 || agents[0].Purgeable {
		t.Fatal(agents, e)
	}
}

func TestOAuthAgentGrantCanNarrowAndRetag(t *testing.T) {
	s, _ := newStore(t)
	redirect := "https://oauth-redirect.googleusercontent.com/r/synthetic"
	client, e := s.oauthRegister("Google", []string{redirect}, "gemini", "none", "")
	if e != nil {
		t.Fatal(e)
	}
	verifier := strings.Repeat("v", 43)
	resource := "https://example.test/mcp"
	req, e := s.oauthRequest(oauthRequest{Client: client, Name: "Google", Redirect: redirect, Challenge: pkce(verifier), Resource: resource, Scope: oauthScope})
	if e != nil {
		t.Fatal(e)
	}
	_, code, e := s.oauthConsent(req, nil, "agent:temporary", true, true, false)
	if e != nil {
		t.Fatal(e)
	}
	tokens, e := s.exchangeOAuth(code, client, redirect, verifier, resource)
	if e != nil {
		t.Fatal(e)
	}
	p, write, e := s.authenticateOAuth(tokens.Access, resource)
	if e != nil || !write {
		t.Fatal(e)
	}
	other, _, e := s.AddAgent("Other", []string{"agent:gemini"})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Revoke(other.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.UpdateAgent(p.ID, "Gemini", []string{"agent:gemini"}, false, 1); e != nil {
		t.Fatal(e)
	}
	p2, write, e := s.authenticateOAuth(tokens.Access, resource)
	if e != nil || write || p2.Name != "Gemini" || p.ID != p2.ID {
		t.Fatal(p2, write, e)
	}
	if e = s.UpdateAgent(p.ID, "Gemini", []string{"agent:gemini"}, true, 2); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	agents, e := s.Agents()
	if e != nil {
		t.Fatal(e)
	}
	for _, a := range agents {
		if a.ID == p.ID && (!a.OAuth || a.Write || len(a.Tags) != 1 || a.Tags[0] != "agent:gemini") {
			t.Fatal(a)
		}
	}
	if e = s.Revoke(p.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.PurgeAgent(p.ID, 3); !errors.Is(e, ErrConflict) {
		t.Fatal("OAuth history removed", e)
	}
}

func TestAgentAdminOwnerForm(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	agent, _, e := s.AddAgent("Pilot", []string{"agent:pilot"})
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	request := func(method, path string, values url.Values, authenticated bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://example.test"+path, strings.NewReader(values.Encode()))
		r.Header.Set("Origin", "https://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if authenticated {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	w := request("GET", "/agents", nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Choose existing access tags") || !strings.Contains(w.Body.String(), `name="selected_tag" value="agent:pilot" checked`) {
		t.Fatal(w.Code, w.Body)
	}
	path := "/agents/" + agent.ID + "/edit"
	values := url.Values{"revision": {"1"}, "name": {"Renamed"}, "permission": {"read"}, "selected_tag": {"agent:pilot"}, "tags": {"agent:extra"}}
	if w = request("POST", path, values, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w = request("POST", path, values, true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	values.Set("csrf", session.CSRF)
	if w = request("POST", path, values, true); w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	if w = request("POST", path, values, true); w.Code != 200 || !strings.Contains(w.Body.String(), `role="alert"`) {
		t.Fatal(w.Code, w.Body)
	}
}
