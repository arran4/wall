#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
out="${1:?output directory required}"
mkdir -p "$out"
render() {
  local source="$1" target="$2" title="$3"
  pandoc --from=gfm --to=html5 --standalone --wrap=none \
    --template=docs/site/page.html --lua-filter=docs/site/links.lua \
    --metadata title="$title" --output "$out/$target" "$source"
}
# The Markdown used on GitHub is the source of the generated site too.
render README.md index.html Wall
render docs/getting-started.md getting-started.html 'Getting started'
render docs/install.md install.html Installation
render docs/message-formatting.md message-formatting.html 'Message formatting'
render docs/cli.md cli.html 'Owner command-line access'
render docs/mcp.md mcp.html 'MCP integration'
render docs/reconciliation.md reconciliation.html 'Source reconciliation'
render docs/relations.md relations.html 'Linked card actions'
render docs/resources.md resources.html 'External resource actions'
render docs/releases.md releases.html 'Release workflow'
touch "$out/.nojekyll"
python3 scripts/check-docs.py "$out"
