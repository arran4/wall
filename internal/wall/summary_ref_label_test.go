package wall

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
)

func TestSummarySourceLabelsRetainExactLink(t *testing.T) {
	s, _ := newStore(t)
	app, e := NewApp(s, Config{BaseURL: "http://localhost", BootstrapToken: "synthetic-summary-ref-bootstrap-token"})
	if e != nil {
		t.Fatal(e)
	}
	chat := "https://chatgpt.com/g/g-p-abc/c/" + strings.Repeat("x", 120) + "?message_id=original#reply"
	github := "https://github.com/arran4/wall/pull/238/changes?x=1"
	generic := "https://example.org/" + strings.Repeat("path", 80)
	p := Post{ID: 42, Kind: CommentSummary, Body: "[A useful descriptive label](https://example.org/" + strings.Repeat("a", 100) + ")", SourceRefs: []string{chat, github, generic, "source:" + strings.Repeat("x", 100)}}
	var b bytes.Buffer
	if e = app.tmpl.ExecuteTemplate(&b, "discussion-post.gohtml", newDiscussionPostView(p, "synthetic-card", "test", "", 0, time.UTC, externalLinksExisting)); e != nil {
		t.Fatal(e)
	}
	root, e := html.Parse(strings.NewReader(b.String()))
	if e != nil {
		t.Fatal(e)
	}
	links := map[string]string{chat: "ChatGPT message", github: "arran4/wall PR #238", generic: summaryRefLabel(generic)}
	seen := 0
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Data == "a" {
			var href, title string
			for _, a := range n.Attr {
				if a.Key == "href" {
					href = a.Val
				}
				if a.Key == "title" {
					title = a.Val
				}
			}
			if label, ok := links[href]; ok {
				if title != href || n.FirstChild == nil || n.FirstChild.Data != label || len([]rune(label)) > 64 {
					t.Fatal("link or label changed", href, title, label)
				}
				seen++
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	if seen != 3 || !strings.Contains(b.String(), "A useful descriptive label") || !strings.Contains(b.String(), "summary-sources") {
		t.Fatal("missing source links or descriptive markdown", seen)
	}
}
