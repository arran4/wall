package wall

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestForkFormFallback(t *testing.T) {
	s, _ := newStore(t)
	agent, _ := agent(t, s, "tester", "project:example")
	card, e := s.Put(owner, Put{Title: "Example", Status: "inbox", Tags: []string{"project:example"}})
	if e != nil {
		t.Fatal(e)
	}
	post, e := s.Append(agent, card.ID, "Private", true, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	const base = "https://example.test"
	app, e := NewApp(s, Config{BaseURL: base, CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	path := "/cards/" + card.ID + "/fork"
	request := func(method, path string, v url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(v.Encode()))
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		r.Header.Set("Origin", base)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	postID := strconv.FormatInt(post.ID, 10)
	w := request("GET", path+"?post_id="+postID, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "private-note fork starts untagged") || !strings.Contains(w.Body.String(), "name=\"post_id\" value=\""+postID+"\"") || strings.Contains(w.Body.String(), "<dialog") {
		t.Fatal(w.Code, w.Body.String())
	}
	v := url.Values{"csrf": {session.CSRF}, "post_id": {postID}, "title": {" "}}
	w = request("POST", path, v)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "Enter a discussion title") || !strings.Contains(w.Body.String(), "name=\"post_id\" value=\""+postID+"\"") {
		t.Fatal(w.Code, w.Body.String())
	}
	v.Set("title", "New fork")
	w = request("POST", path, v)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	child, e := s.Get(owner, strings.TrimPrefix(w.Header().Get("Location"), "/cards/"), 0, 10)
	if e != nil || child.Parent == nil || child.Parent.PostID != post.ID || len(child.Card.Tags) != 0 {
		t.Fatal(child, e)
	}
}
