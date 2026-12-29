package wall

import (
	"bytes"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestCommentActionMenusHaveIdenticalAllowedFormsAndUniqueIDs(t *testing.T) {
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
		{"open action", Post{Kind: CommentAction}, 5, true, true},
		{"folded resolved", Post{Kind: CommentAction, Done: true, Folded: true}, 3, false, true},
		{"private legacy", Post{Kind: CommentLegacy, Private: true}, 3, false, true},
		{"information", Post{Kind: CommentInformation}, 2, false, true},
		{"summary", Post{Kind: CommentSummary, Folded: true}, 1, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.post.ID = 42
			var out bytes.Buffer
			if e := app.tmpl.ExecuteTemplate(&out, "discussion-post.gohtml", newDiscussionPostView(tc.post, "synthetic-card", "csrf-synthetic", "", 5)); e != nil {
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
			if len(menus) != 2 {
				t.Fatal("two menus required", len(menus))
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
				if strings.Contains(text, `value="skipped"`) != tc.skip || strings.Contains(text, `name="expected_kind"`) != tc.classify || !strings.Contains(text, "data-comment-reply") || !strings.Contains(text, "data-fork-trigger") {
					t.Fatal("wrong available action", text)
				}
				if tc.post.Private && strings.Contains(text, `value="action"`) {
					t.Fatal("private action option exposed")
				}
			}
		})
	}
}
