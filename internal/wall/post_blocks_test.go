package wall

import (
	"bytes"
	"html/template"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestPostBlocks(t *testing.T) {
	tests := []struct {
		name, body string
		want       []postBlock
	}{
		{"plain and HTML literal", "hello <b>world</b>\n", []postBlock{{Kind: "text", Text: "hello <b>world</b>\n"}}},
		{"whitespace", "before\n\n```sh\n\n\tprintf 'x'  \n\n```\nafter", []postBlock{
			{Kind: "text", Text: "before\n\n"}, {Kind: "code", Language: "sh", Text: "\n\tprintf 'x'  \n\n"}, {Kind: "text", Text: "after"},
		}},
		{"copy and quote", "> one\n>   two\n>\n>\tthree\n```copy\nexact  \n```", []postBlock{
			{Kind: "quote", Text: "one\n  two\n\nthree\n"}, {Kind: "copy", Text: "exact  \n"},
		}},
		{"long fence", "````text\n```\n> not quoted\n````", []postBlock{{Kind: "code", Language: "text", Text: "```\n> not quoted\n"}}},
		{"unclosed", "first\n```go\n> not a quote\nend", []postBlock{{Kind: "text", Text: "first\n```go\n> not a quote\nend"}}},
		{"CRLF", "```\r\n\tstuff \r\n```\r\n", []postBlock{{Kind: "code", Text: "\tstuff \r\n"}}},
		{"shell and invalid fence", ">>> shell prompt\n```<script>\nnext", []postBlock{{Kind: "text", Text: ">>> shell prompt\n```<script>\nnext"}}},
		{"empty block", "```\n```", []postBlock{{Kind: "code"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := postBlocks(tt.body); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}

func walkPostHTML(n *html.Node, fn func(*html.Node)) {
	fn(n)
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		walkPostHTML(c, fn)
	}
}

func postHTMLText(n *html.Node) string {
	var b strings.Builder
	walkPostHTML(n, func(v *html.Node) {
		if v.Type == html.TextNode {
			b.WriteString(v.Data)
		}
	})
	return b.String()
}

func readPostHTML(t *testing.T, body string) *html.Node {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func postTextNodes(t *testing.T, doc *html.Node) []string {
	t.Helper()
	var got []string
	walkPostHTML(doc, func(n *html.Node) {
		if n.Type != html.ElementNode {
			return
		}
		if n.Data == "script" || n.Data == "img" {
			t.Fatalf("unexpected executable or image element %s in post text", n.Data)
		}
		for _, a := range n.Attr {
			if a.Key == "data-post-text" {
				got = append(got, postHTMLText(n))
			}
		}
	})
	return got
}

func TestPostBlocksTemplateEscapesAndKeepsCopyText(t *testing.T) {
	tmpl, err := template.New("post").Funcs(template.FuncMap{"postBlocks": postBlocks}).ParseFS(assets, "templates/post-body.gohtml")
	if err != nil {
		t.Fatal(err)
	}
	body := "<script>alert(1)</script>\n```sh\n\n\tprintf '<img onerror=x>'  \n```\n> <script>literal quote</script>\n```copy\nCommand & text\n```"
	var b bytes.Buffer
	if err := tmpl.ExecuteTemplate(&b, "post-body.gohtml", body); err != nil {
		t.Fatal(err)
	}
	doc := readPostHTML(t, b.String())
	want := []string{"\n\tprintf '<img onerror=x>'  \n", "<script>literal quote</script>\n", "Command & text\n"}
	if got := postTextNodes(t, doc); !reflect.DeepEqual(got, want) {
		t.Fatalf("copy text = %#v, want %#v", got, want)
	}
	var copies, wraps, scrolls, quotes int
	walkPostHTML(doc, func(n *html.Node) {
		if n.Type != html.ElementNode {
			return
		}
		if n.Data == "blockquote" {
			quotes++
		}
		for _, a := range n.Attr {
			switch a.Key {
			case "data-post-copy":
				if n.Data != "button" {
					t.Fatal("copy control is not a native button")
				}
				copies++
			case "data-post-wrap":
				wraps++
			case "tabindex":
				if n.Data == "pre" && a.Val == "0" {
					scrolls++
				}
			}
		}
	})
	if copies != 3 || wraps != 2 || quotes != 1 || scrolls != 2 {
		t.Fatalf("copy=%d wrap=%d quote=%d keyboard-scroll=%d", copies, wraps, quotes, scrolls)
	}
}

func TestPostBlocksCardFragmentAndEmbeddedAssets(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Bootstrap("synthetic-test-password"); err != nil {
		t.Fatal(err)
	}
	token, _, err := s.Login("synthetic-test-password")
	if err != nil {
		t.Fatal(err)
	}
	card, err := s.Put(owner, Put{Title: "Synthetic issue"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Append(owner, card.ID, "```copy\n\tcommand  \n```", false, nil); err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(s, Config{BaseURL: "http://example.test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/cards/"+card.ID, nil)
	req.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
	req.Header.Set("X-Wall-Fragment", "1")
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if got := postTextNodes(t, readPostHTML(t, w.Body.String())); !reflect.DeepEqual(got, []string{"\tcommand  \n"}) {
		t.Fatalf("copy text in actual fragment: %#v", got)
	}
	entries, err := assets.ReadDir("templates")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		var mime string
		switch {
		case strings.HasSuffix(name, ".css"):
			mime = "text/css; charset=utf-8"
		case strings.HasSuffix(name, ".js"), strings.HasSuffix(name, ".mjs"):
			mime = "application/javascript; charset=utf-8"
		case strings.HasSuffix(name, ".svg"):
			mime = "image/svg+xml"
		default:
			continue
		}
		w = httptest.NewRecorder()
		app.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/assets/"+name, nil))
		expected, err := assets.ReadFile("templates/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != mime || !bytes.Equal(w.Body.Bytes(), expected) {
			t.Fatalf("embedded asset %s not served exactly", name)
		}
	}
}
