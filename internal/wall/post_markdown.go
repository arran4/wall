package wall

import (
	"bytes"
	"html/template"
	"net/url"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	goldhtml "github.com/yuin/goldmark/renderer/html"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

type renderedPost struct {
	HTML        template.HTML
	Images      []ImageRef
	Attachments []AttachmentRef
}

type markdownAttachment struct {
	path, name string
	image      bool
	download   bool
}

func textNode(value string) *html.Node { return &html.Node{Type: html.TextNode, Data: value} }

func element(tag string, attrs ...string) *html.Node {
	n := &html.Node{Type: html.ElementNode, Data: tag, DataAtom: atom.Lookup([]byte(tag))}
	for i := 0; i+1 < len(attrs); i += 2 {
		n.Attr = append(n.Attr, html.Attribute{Key: attrs[i], Val: attrs[i+1]})
	}
	return n
}

func nodeAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func setAttr(n *html.Node, key, value string) {
	for i := range n.Attr {
		if n.Attr[i].Key == key {
			n.Attr[i].Val = value
			return
		}
	}
	n.Attr = append(n.Attr, html.Attribute{Key: key, Val: value})
}
func markdownBlock(label, copyLabel string, wrap bool) (*html.Node, *html.Node) {
	section := element("section", "class", "post-block", "data-post-block", "")
	tools := element("div", "class", "post-block-tools")
	l := element("span", "class", "post-block-label")
	l.AppendChild(textNode(label))
	tools.AppendChild(l)
	b := element("button", "type", "button", "data-post-copy", "", "aria-label", copyLabel)
	b.AppendChild(textNode("Copy"))
	tools.AppendChild(b)
	if wrap {
		b = element("button", "type", "button", "data-post-wrap", "", "aria-pressed", "false")
		b.AppendChild(textNode("Wrap lines"))
		tools.AppendChild(b)
	}
	b = element("button", "type", "button", "data-post-expand", "", "aria-haspopup", "dialog")
	b.AppendChild(textNode("View full"))
	tools.AppendChild(b)
	tools.AppendChild(element("span", "class", "post-block-status", "data-post-status", "", "role", "status", "aria-live", "polite"))
	section.AppendChild(tools)
	return section, tools
}

// Markdown is parsed with raw HTML disabled. Its renderer escapes all user
// text and attributes and blocks dangerous links; the DOM pass only adds known
// markup and replaces image sources with authenticated same-post references.
// No remote image can load, and no user-supplied HTML is marked trusted.
func renderPostMarkdown(post Post, origin, mode string) renderedPost {
	out := renderedPost{Images: post.Images, Attachments: post.Attachments}
	files := map[string]markdownAttachment{}
	names := map[string][]markdownAttachment{}
	for _, im := range post.Images {
		ref := markdownAttachment{path: "/images/" + im.ID, name: im.Name, image: true}
		files[ref.path] = ref
		names[ref.name] = append(names[ref.name], ref)
	}
	for _, attachment := range post.Attachments {
		ref := markdownAttachment{path: "/attachments/" + attachment.ID, name: attachment.Name, image: attachment.InlineImage(), download: true}
		files[ref.path] = ref
		names[ref.name] = append(names[ref.name], ref)
	}
	lookup := func(source string) (markdownAttachment, bool) {
		if name, ok := strings.CutPrefix(source, "attachment:"); ok {
			decoded, e := url.PathUnescape(name)
			if e != nil || len(names[decoded]) != 1 {
				return markdownAttachment{}, false
			}
			return names[decoded][0], true
		}
		source = strings.TrimPrefix(source, origin)
		ref, ok := files[source]
		return ref, ok
	}
	var buf bytes.Buffer
	md := goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithRendererOptions(goldhtml.WithHardWraps(), goldhtml.WithXHTML()))
	if e := md.Convert([]byte(post.Body), &buf); e != nil {
		out.HTML = template.HTML(template.HTMLEscapeString(post.Body))
		return out
	}
	container := element("div")
	nodes, e := html.ParseFragment(&buf, container)
	if e != nil {
		out.HTML = template.HTML(template.HTMLEscapeString(post.Body))
		return out
	}
	for _, node := range nodes {
		container.AppendChild(node)
	}
	used := map[string]bool{}
	var walk func(*html.Node)
	walk = func(parent *html.Node) {
		for n := parent.FirstChild; n != nil; {
			next := n.NextSibling
			walk(n)
			switch n.DataAtom {
			case atom.Img:
				ref, ok := lookup(nodeAttr(n, "src"))
				if !ok || !ref.image {
					// Render alt text rather than an external tracker or a
					// missing/ambiguous local file.
					parent.InsertBefore(textNode(nodeAttr(n, "alt")), n)
					parent.RemoveChild(n)
				} else {
					used[ref.path] = true
					setAttr(n, "src", ref.path)
					setAttr(n, "loading", "lazy")
				}
			case atom.A:
				href := nodeAttr(n, "href")
				if ref, ok := lookup(href); ok {
					used[ref.path] = true
					if ref.download {
						setAttr(n, "href", ref.path+"?download=1")
					} else {
						setAttr(n, "href", ref.path)
					}
				} else if strings.HasPrefix(href, "attachment:") {
					setAttr(n, "href", "")
				}
				if externalLinkNewTab(origin, nodeAttr(n, "href"), mode, false) {
					setAttr(n, "target", "_blank")
				}
				setAttr(n, "rel", "noreferrer noopener")
			case atom.Table:
				// Keep the actual semantic table and its natural column
				// layout in a separate scrollable formatting context.
				block := element("div")
				setAttr(block, "class", "markdown-table-scroll")
				setAttr(block, "tabindex", "0")
				setAttr(block, "role", "region")
				setAttr(block, "aria-label", "Scrollable Markdown table")
				parent.InsertBefore(block, n)
				parent.RemoveChild(n)
				block.AppendChild(n)
			case atom.Pre:
				if code := n.FirstChild; code != nil && code.DataAtom == atom.Code {
					lang := strings.TrimPrefix(nodeAttr(code, "class"), "language-")
					label := "Code"
					if lang == "copy" {
						label = "Copy text"
					} else if lang != "" {
						label += " · " + lang
					}
					block, _ := markdownBlock(label, "Copy code block", true)
					setAttr(n, "class", "post-block-scroll")
					setAttr(n, "tabindex", "0")
					setAttr(n, "aria-label", "Scrollable code block")
					setAttr(code, "data-post-text", "")
					parent.InsertBefore(block, n)
					parent.RemoveChild(n)
					block.AppendChild(n)
				}
			case atom.Blockquote:
				block, _ := markdownBlock("Quote", "Copy quoted text", false)
				setAttr(block, "class", "post-block post-quote")
				setAttr(n, "class", "post-quote-text")
				setAttr(n, "data-post-text", "")
				parent.InsertBefore(block, n)
				parent.RemoveChild(n)
				block.AppendChild(n)
			}
			n = next
		}
	}
	walk(container)
	buf.Reset()
	for n := container.FirstChild; n != nil; n = n.NextSibling {
		if e = html.Render(&buf, n); e != nil {
			out.HTML = template.HTML(template.HTMLEscapeString(post.Body))
			return out
		}
	}
	out.HTML = template.HTML(buf.String())
	out.Images = nil
	for _, im := range post.Images {
		if !used["/images/"+im.ID] {
			out.Images = append(out.Images, im)
		}
	}
	out.Attachments = nil
	for _, attachment := range post.Attachments {
		if !used["/attachments/"+attachment.ID] {
			out.Attachments = append(out.Attachments, attachment)
		}
	}
	return out
}
