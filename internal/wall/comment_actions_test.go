package wall

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
)

func TestCommentActionMenuHasSingleAllowedFormSetAndUniqueIDs(t *testing.T) {
	s, _ := newStore(t)
	app, e := NewApp(s, Config{BaseURL: "http://localhost", BootstrapToken: "synthetic-menu-bootstrap-token"})
	if e != nil {
		t.Fatal(e)
	}
	cases := []struct {
		name     string
		post     Post
		forms    int
		skip     bool
		classify bool
	}{
		{"open action", Post{Kind: CommentAction}, 2, true, true},
		{"folded resolved", Post{Kind: CommentAction, Done: true, Folded: true}, 1, false, true},
		{"skipped", Post{Kind: CommentAction, Done: true, ResolutionOutcome: "skipped"}, 1, false, true},
		{"superseded", Post{Kind: CommentAction, Done: true, ResolutionOutcome: "superseded", FollowUpPostID: 43, FollowUpPostURL: "/cards/synthetic-card?after=42#post-43"}, 1, false, true},
		{"private legacy", Post{Kind: CommentLegacy, Private: true}, 1, false, true},
		{"information", Post{Kind: CommentInformation}, 0, false, true},
		{"summary", Post{Kind: CommentSummary, Folded: true}, 0, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.post.ID = 42
			var out bytes.Buffer
			if e := app.tmpl.ExecuteTemplate(&out, "discussion-post.gohtml", newDiscussionPostView(tc.post, "synthetic-card", "csrf-synthetic", "", 5, time.UTC, externalLinksExisting)); e != nil {
				t.Fatal(e)
			}
			root, e := html.Parse(strings.NewReader(out.String()))
			if e != nil {
				t.Fatal(e)
			}
			attr := func(n *html.Node, k string) string {
				for _, a := range n.Attr {
					if a.Key == k {
						return a.Val
					}
				}
				return ""
			}
			has := func(n *html.Node, k string) bool {
				for _, a := range n.Attr {
					if a.Key == k {
						return true
					}
				}
				return false
			}
			var menus []*html.Node
			ids := map[string]bool{}
			var walk func(*html.Node)
			walk = func(n *html.Node) {
				if id := attr(n, "id"); id != "" {
					if ids[id] {
						t.Fatal("duplicate id", id)
					}
					ids[id] = true
				}
				if has(n, "data-comment-menu") {
					menus = append(menus, n)
					if has(n, "open") {
						t.Fatal("menu initially expanded")
					}
				}
				if n.Data == "details" && attr(n, "id") == "post-42" && has(n, "open") {
					t.Fatal("fold initially open")
				}
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					walk(c)
				}
			}
			walk(root)
			if strings.Count(out.String(), `data-comment-label-editor`) != 1 || strings.Count(out.String(), `name="expected_post_labels"`) != 1 || strings.Contains(out.String(), `<select name="kind"`) || strings.Contains(out.String(), `type="number" name="follow_up_post_id"`) {
				t.Fatal("semantic role, replacement and labels must be distinct", out.String())
			}
			if strings.Contains(out.String(), "data-comment-role-editor") != tc.classify || strings.Contains(out.String(), `name="expected_kind"`) != tc.classify || strings.Count(out.String(), `name="expected_kind"`) > 1 || strings.Contains(out.String(), `data-dialog-editor data-comment-label-editor`) {
				t.Fatal("role and label controls must be distinct anchored disclosures", out.String())
			}
			expectedResolution := ""
			if tc.post.Kind == CommentAction || tc.post.Kind == CommentLegacy {
				expectedResolution = "Open"
				if tc.post.Done {
					expectedResolution = "Done"
					if tc.post.ResolutionOutcome == "skipped" {
						expectedResolution = "Skipped"
					}
					if tc.post.ResolutionOutcome == "superseded" {
						expectedResolution = "Superseded"
					}
				}
			}
			if expectedResolution == "" {
				if strings.Contains(out.String(), "data-comment-resolution") {
					t.Fatal("non-action acquired artificial task state")
				}
			} else if !strings.Contains(out.String(), `data-comment-resolution`) || !strings.Contains(out.String(), ">"+expectedResolution+"</button>") {
				t.Fatal("missing independent task resolution", out.String())
			}
			if tc.post.ResolutionOutcome == "superseded" && !strings.Contains(out.String(), "Replacement #43") {
				t.Fatal("replacement link missing")
			}
			if tc.post.Private && strings.Contains(out.String(), `value="action"`) {
				t.Fatal("private action option exposed")
			}
			if len(menus) != 1 || strings.Count(out.String(), "data-comment-menu-bottom") != 1 {
				t.Fatal("one shared menu and one bottom trigger required", len(menus))
			}
			for _, menu := range menus {
				var body bytes.Buffer
				if e = html.Render(&body, menu); e != nil {
					t.Fatal(e)
				}
				text := body.String()
				if strings.Count(text, "data-comment-action") != tc.forms || strings.Count(text, `value="csrf-synthetic"`) != tc.forms || strings.Count(text, `name="discussion_after" value="5"`) != tc.forms {
					t.Fatal("wrong scoped form count", text)
				}
				if strings.Contains(text, `value="skipped"`) != tc.skip || strings.Contains(text, `name="expected_kind"`) || !strings.Contains(text, "data-comment-copy") || !strings.Contains(text, "data-local-menu") || strings.Contains(text, "data-dialog-editor") || !strings.Contains(text, "data-comment-reply") || !strings.Contains(text, "data-fork-trigger") {
					t.Fatal("wrong available action", text)
				}
				if tc.post.Private && strings.Contains(text, `value="action"`) {
					t.Fatal("private action option exposed")
				}
			}
		})
	}
}

func TestReplacementChoicesAreScopedBoundedAndReadOnly(t *testing.T) {
	s, _ := newStore(t)
	c, e := s.Put(owner, Put{Title: "Replacement"})
	if e != nil {
		t.Fatal(e)
	}
	appendAction := func(id, body string, kind string) Post {
		t.Helper()
		p, e := s.AppendEventWithMetadata(owner, id, body, false, nil, "", PostMetadata{Kind: kind})
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	old := appendAction(c.ID, "Old action", CommentAction)
	if choices, next, e := s.replacementChoices(owner, c.ID, old.ID, 0); e != nil || len(choices) != 0 || next != 0 {
		t.Fatal(choices, next, e)
	}
	info := appendAction(c.ID, "Do not list information", CommentInformation)
	resolved := appendAction(c.ID, "Do not list resolved action", CommentAction)
	if e = s.SetPostDoneWithEvidence(owner, c.ID, resolved.ID, true, "verified"); e != nil {
		t.Fatal(e)
	}
	other, e := s.Put(owner, Put{Title: "Other card"})
	if e != nil {
		t.Fatal(e)
	}
	wrong := appendAction(other.ID, "Do not leak other card", CommentAction)
	var first Post
	for i := 0; i < 51; i++ {
		p := appendAction(c.ID, fmt.Sprintf("Corrected action %d", i), CommentAction)
		if i == 0 {
			first = p
		}
	}
	agent, _ := agent(t, s, "agent", "pilot:replacement")
	if _, _, e = s.replacementChoices(agent, c.ID, old.ID, 0); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if _, _, e = s.replacementChoices(owner, other.ID, old.ID, 0); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	choices, next, e := s.replacementChoices(owner, c.ID, old.ID, 0)
	if e != nil || len(choices) != 50 || next <= first.ID {
		t.Fatal(len(choices), next, e)
	}
	for _, v := range choices {
		if v.ID == info.ID || v.ID == resolved.ID || v.ID == wrong.ID || v.Author == "" || !strings.Contains(v.Excerpt, "Corrected action") {
			t.Fatal(v)
		}
	}
	page, end, e := s.replacementChoices(owner, c.ID, old.ID, next)
	if e != nil || len(page) != 1 || page[0].ID != first.ID || end != 0 {
		t.Fatal(page, end, e)
	}
	thread, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || thread.Posts[0].Done || thread.Card.OpenActions != 52 {
		t.Fatal(thread.Card, e)
	}
	if _, e = s.SetPostResolution(owner, c.ID, old.ID, ResolutionInput{Done: true, Outcome: "superseded", FollowUpPostID: wrong.ID, Evidence: "wrong card"}); !errors.Is(e, ErrConflict) && !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	if _, e = s.SetPostResolution(owner, c.ID, old.ID, ResolutionInput{Done: true, Outcome: "superseded", FollowUpPostID: first.ID, Evidence: "replacement"}); e != nil {
		t.Fatal(e)
	}
	thread, e = s.Get(owner, c.ID, 0, 100)
	if e != nil || thread.Card.OpenActions != 51 || thread.Posts[0].ResolutionOutcome != "superseded" {
		t.Fatal(thread.Card, e)
	}
}

func TestReplacementPickerNativeFallbackAndAuthorization(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-menu-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-menu-password")
	if e != nil {
		t.Fatal(e)
	}
	c, e := s.Put(owner, Put{Title: "Replacement fallback"})
	if e != nil {
		t.Fatal(e)
	}
	old, e := s.AppendEventWithMetadata(owner, c.ID, "Attempt", false, nil, "", PostMetadata{Kind: CommentAction})
	if e != nil {
		t.Fatal(e)
	}
	next, e := s.AppendEventWithMetadata(owner, c.ID, "Corrected <script> command", false, nil, "", PostMetadata{Kind: CommentAction})
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	path := fmt.Sprintf("/cards/%s/posts/%d", c.ID, old.ID)
	request := func(method, path string, authenticated bool, fields url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(fields.Encode()))
		r.Header.Set("Origin", "http://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if authenticated {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	if w := request("GET", path+"/replacement", false, nil); w.Code != 303 || !strings.Contains(w.Header().Get("Location"), "/login?next=") {
		t.Fatal(w.Code, w.Header())
	}
	w := request("GET", path+"/replacement", true, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), fmt.Sprintf("<option value=\"%d\">", next.ID)) || !strings.Contains(w.Body.String(), "Corrected &lt;script&gt; command") || strings.Contains(w.Body.String(), `type="number" name="follow_up_post_id"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	th, e := s.Get(owner, c.ID, 0, 10)
	if e != nil || th.Posts[0].Done || th.Card.OpenActions != 2 {
		t.Fatal(th, e)
	}
	fields := url.Values{"csrf": {session.CSRF}, "discussion_after": {"0"}, "done": {"1"}, "resolution_outcome": {"superseded"}, "follow_up_post_id": {strconv.FormatInt(next.ID, 10)}, "resolution_evidence": {"Corrected command replaces attempt"}}
	w = request("POST", path+"/done", true, fields)
	if w.Code != 303 || w.Header().Get("Location") != fmt.Sprintf("/cards/%s#post-%d", c.ID, old.ID) {
		t.Fatal(w.Code, w.Header())
	}
	th, e = s.Get(owner, c.ID, 0, 10)
	if e != nil || th.Card.Status != "inbox" || th.Card.OpenActions != 1 || th.Posts[0].ResolutionOutcome != "superseded" || th.Posts[1].Done {
		t.Fatal(th, e)
	}
}
