package wall

import (
	"bytes"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/arran4/wall/docs"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const helpSite = "https://arran4.github.io/wall/"

type helpDocument struct {
	Path, Title, File string
}

// The files are embedded from the repository, not the installation data
// directory. Only the explicit public user documents are routable.
var helpDocuments = []helpDocument{
	{"/help", "Getting started", "getting-started.md"},
	{"/help/workflows", "Workflows", "workflows.md"},
	{"/help/agents", "Working with agents", "agents.md"},
	{"/help/demonstration", "Demonstration", "demonstration.md"},
	{"/help/rules", "Linked card rules", "relations.md"},
	{"/help/resources", "External resources", "resources.md"},
	{"/help/formatting", "Message formatting", "message-formatting.md"},
	{"/help/navigation", "Navigation", "site-map.md"},
	{"/help/install", "Installation", "install.md"},
	{"/help/cli", "Command-line access", "cli.md"},
	{"/help/mcp", "MCP integration", "mcp.md"},
	{"/help/reconciliation", "Source reconciliation", "reconciliation.md"},
	{"/help/database", "Database", "database.md"},
	{"/help/releases", "Releases", "releases.md"},
}

func helpImageName(name string) bool {
	switch name {
	case "demo-queue.png", "demo-card.png", "demo-rules.png":
		return true
	default:
		return false
	}
}

// Redirect local Markdown links (including fragments) to the corresponding
// installed document. Image paths can only point at the bundled public
// demonstration assets, never an uploaded image, remote tracker or live card.
func helpURL(destination string, image bool) string {
	u, err := url.Parse(destination)
	if err != nil {
		return ""
	}
	if image {
		name, ok := strings.CutPrefix(u.Path, "images/")
		if !ok || u.IsAbs() || u.Host != "" || u.RawQuery != "" || u.Fragment != "" || !helpImageName(name) {
			return ""
		}
		return "/help/images/" + name
	}
	if u.IsAbs() || u.Host != "" || u.Path == "" {
		return destination
	}
	for _, doc := range helpDocuments {
		if u.Path == doc.File {
			u.Path = doc.Path
			return u.String()
		}
	}
	return destination
}

// Unlike untrusted discussion markup, bundled public documentation has
// heading anchors and local sample figures. Goldmark still escapes unsafe raw
// HTML and dangerous destinations; it never reads installed user content.
func renderHelpMarkdown(source []byte, origin, mode string) (template.HTML, error) {
	md := goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithParserOptions(parser.WithAutoHeadingID()))
	node := md.Parser().Parse(text.NewReader(source))
	err := ast.Walk(node, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			switch n := n.(type) {
			case *ast.Link:
				n.Destination = []byte(helpURL(string(n.Destination), false))
			case *ast.Image:
				n.Destination = []byte(helpURL(string(n.Destination), true))
			}
		}
		return ast.WalkContinue, nil
	})
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err = md.Renderer().Render(&buf, source, node); err != nil {
		return "", err
	}
	// Keep the installed help's existing code-copy affordance while
	// preserving documentation anchors and sample figures.
	container := element("div")
	nodes, err := html.ParseFragment(&buf, container)
	if err != nil {
		return "", err
	}
	for _, n := range nodes {
		container.AppendChild(n)
	}
	var walk func(*html.Node)
	walk = func(parent *html.Node) {
		for n := parent.FirstChild; n != nil; {
			next := n.NextSibling
			walk(n)
			if n.DataAtom == atom.A && externalLinkNewTab(origin, nodeAttr(n, "href"), mode, false) {
				setAttr(n, "target", "_blank")
				setAttr(n, "rel", "noopener noreferrer")
			}
			if n.DataAtom == atom.Pre && n.FirstChild != nil && n.FirstChild.DataAtom == atom.Code {
				code := n.FirstChild
				label := "Code"
				if lang := strings.TrimPrefix(nodeAttr(code, "class"), "language-"); lang != "" {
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
			n = next
		}
	}
	walk(container)
	buf.Reset()
	for n := container.FirstChild; n != nil; n = n.NextSibling {
		if err := html.Render(&buf, n); err != nil {
			return "", err
		}
	}
	return template.HTML(buf.String()), nil
}

func (a *App) userHelp(w http.ResponseWriter, r *http.Request) {
	for _, doc := range helpDocuments {
		if doc.Path != r.URL.Path {
			continue
		}
		source, err := docs.HelpFiles.ReadFile(doc.File)
		if err != nil {
			break
		}
		mode := externalLinksExisting
		if _, err := a.session(r); err == nil {
			mode = a.readExternalLinkMode()
		}
		body, err := renderHelpMarkdown(source, a.cfg.BaseURL, mode)
		if err != nil {
			break
		}
		data := struct {
			Title, Online, Path string
			ExternalLinkMode    string
			Documents           []helpDocument
			Body                template.HTML
		}{
			Title: doc.Title, Online: helpSite + strings.TrimSuffix(doc.File, ".md") + ".html",
			Path: doc.Path, Documents: helpDocuments, Body: body, ExternalLinkMode: mode,
		}
		var buf bytes.Buffer
		if err = a.tmpl.ExecuteTemplate(&buf, "user-help.gohtml", data); err != nil {
			break
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(buf.Bytes())
		return
	}
	for _, doc := range helpDocuments {
		if doc.Path == r.URL.Path {
			http.Error(w, "Documentation unavailable", http.StatusInternalServerError)
			return
		}
	}
	http.NotFound(w, r)
}

func (a *App) userHelpImage(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !helpImageName(name) {
		http.NotFound(w, r)
		return
	}
	data, err := docs.HelpFiles.ReadFile("images/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(data)
}
