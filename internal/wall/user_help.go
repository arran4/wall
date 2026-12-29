package wall

import (
	"bytes"
	"html/template"
	"net/http"
	"strings"

	"github.com/arran4/wall/docs"
)

const helpSite = "https://arran4.github.io/wall/"

// Only the two explicitly embedded public documents are rendered here. Their
// source remains canonical Markdown; the ordinary docs build renders it too.
// Rewrite Markdown's repository-relative links for this in-app location.
func helpMarkdown(body string) string {
	return strings.NewReplacer(
		"](relations.md)", "](/help/rules)",
		"](getting-started.md)", "](/help)",
		"](install.md)", "]("+helpSite+"install.html)",
		"](message-formatting.md)", "]("+helpSite+"message-formatting.html)",
		"](mcp.md)", "]("+helpSite+"mcp.html)",
		"](resources.md)", "]("+helpSite+"resources.html)",
	).Replace(body)
}

func (a *App) userHelp(w http.ResponseWriter, r *http.Request) {
	title, body, online := "Getting started", docs.GettingStarted, helpSite+"getting-started.html"
	if r.URL.Path == "/help/rules" {
		title, body, online = "Linked card rules", docs.RuleReference, helpSite+"relations.html"
	}
	data := struct {
		Title, Online string
		Body          template.HTML
	}{
		Title: title, Online: online,
		Body: renderPostMarkdown(Post{Body: helpMarkdown(body)}, a.cfg.BaseURL).HTML,
	}
	var buf bytes.Buffer
	if err := a.tmpl.ExecuteTemplate(&buf, "user-help.gohtml", data); err != nil {
		http.Error(w, "Documentation unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.Bytes())
}
