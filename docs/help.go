// Package docs exposes the same user Markdown used to build GitHub Pages.
package docs

import _ "embed"

//go:embed getting-started.md
var GettingStarted string

//go:embed relations.md
var RuleReference string
