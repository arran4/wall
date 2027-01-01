// Package docs exposes the same canonical Markdown and synthetic image assets
// that build the public documentation site.
package docs

import "embed"

//go:embed *.md images/*.png
var HelpFiles embed.FS

//go:embed getting-started.md
var GettingStarted string

//go:embed relations.md
var RuleReference string
