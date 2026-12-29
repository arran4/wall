package wall

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestDiscussionMutationsRetainPageAndDurableHistory(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-test-password"); e != nil {
		t.Fatal(e)
	}
	token, sess, e := s.Login("synthetic-test-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	c, e := s.Put(owner, Put{Title: "History proof"})
	if e != nil {
		t.Fatal(e)
	}
	var posts []Post
	for _, body := range []string{"First context", "Second context", "Preflight complete", "Later owner decision"} {
		p, e := s.AppendEventWithMetadata(owner, c.ID, body, false, nil, "", PostMetadata{Kind: CommentAction})
		if e != nil {
			t.Fatal(e)
		}
		posts = append(posts, p)
	}
	path := "/cards/" + c.ID
	origin := pageData{Search: "=Status(inbox)", QueueButtons: []queueButton{{Name: "Inbox", Current: true}}}.QueueCardURL(c)
	parsed, e := url.Parse(origin)
	if e != nil {
		t.Fatal(e)
	}
	originToken := parsed.Query().Get("origin")
	request := func(method, route string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		if form == nil {
			form = url.Values{}
		}
		form.Set("csrf", sess.CSRF)
		form.Set("origin", originToken)
		r := httptest.NewRequest(method, "https://example.test"+path+route, strings.NewReader(form.Encode()))
		r.Header.Set("Origin", "https://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	mustRedirect := func(w *httptest.ResponseRecorder, after, fragment string) {
		t.Helper()
		u, e := url.Parse(w.Header().Get("Location"))
		if w.Code != 303 || e != nil || u.Path != path || u.Query().Get("after") != after || u.Query().Get("origin") != originToken || u.Fragment != fragment {
			t.Fatal(w.Code, w.Header().Get("Location"), e)
		}
	}
	third := fmt.Sprintf("/posts/%d/done", posts[2].ID)
	anchor := fmt.Sprintf("post-%d", posts[2].ID)
	mustRedirect(request("POST", third, url.Values{"done": {"1"}, "discussion_after": {"0"}}), "", anchor)
	thread, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || thread.Card.Status != "inbox" || thread.Card.OpenActions != 3 || thread.Posts[3].Done {
		t.Fatal(thread, e)
	}
	after := strconv.FormatInt(posts[0].ID, 10)
	mustRedirect(request("POST", third, url.Values{"done": {"0"}, "discussion_after": {after}}), after, anchor)
	if w := request("POST", third, url.Values{"done": {"1"}, "discussion_after": {"-1"}}); w.Code != 400 {
		t.Fatal(w.Code)
	}
	kind := fmt.Sprintf("/posts/%d/kind", posts[2].ID)
	mustRedirect(request("POST", kind, url.Values{"expected_kind": {"action"}, "kind": {"information"}, "discussion_after": {after}}), after, anchor)
	mustRedirect(request("POST", "/posts", url.Values{"body": {"Paged reply"}, "discussion_after": {after}}), after, "reply")
	thread, e = s.Get(owner, c.ID, 0, 100)
	if e != nil || len(thread.Posts) != 5 || thread.Card.Status != "inbox" || thread.Posts[3].Done {
		t.Fatal(thread, e)
	}
	for i, p := range posts {
		if thread.Posts[i].ID != p.ID || thread.Posts[i].Body != p.Body {
			t.Fatal("durable post changed", thread.Posts[i], p)
		}
	}
	page, e := s.Get(owner, c.ID, posts[0].ID, 100)
	if e != nil || len(page.Posts) != 4 || page.Posts[0].ID != posts[1].ID {
		t.Fatal(page, e)
	}
	if got := postURL(c.ID, posts[2].ID); got != fmt.Sprintf("%s?after=%d#post-%d", path, posts[2].ID-1, posts[2].ID) {
		t.Fatal(got)
	}
}
