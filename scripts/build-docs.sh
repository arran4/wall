#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
out="$(realpath -m "${1:?output directory required}")"
mkdir -p "$out"
# README and docs/*.md remain the canonical Markdown on GitHub, in-app and
# on Pages. Create Hugo front matter only in a disposable staging directory.
site="$(mktemp -d)"
trap 'rm -rf -- "$site"' EXIT
cp -R docs/site/. "$site/"
mkdir -p "$site/content" "$site/static/images"
cp docs/images/*.png "$site/static/images/"
render() {
  local source="$1" name="$2" title="$3" url="$4"
  {
    printf -- '---\ntitle: "%s"\nurl: "%s"\n---\n' "$title" "$url"
    cat "$source"
  } > "$site/content/$name.md"
}
render README.md _index Wall /
render docs/getting-started.md getting-started 'Getting started' /getting-started.html
render docs/workflows.md workflows 'Workflows and best practices' /workflows.html
render docs/agents.md agents 'Working with agents' /agents.html
render docs/demonstration.md demonstration 'Demonstration' /demonstration.html
render docs/install.md install Installation /install.html
render docs/message-formatting.md message-formatting 'Message formatting' /message-formatting.html
render docs/cli.md cli 'Command-line access' /cli.html
render docs/mcp.md mcp 'MCP integration' /mcp.html
render docs/reconciliation.md reconciliation 'Source reconciliation' /reconciliation.html
render docs/relations.md relations 'Linked card actions' /relations.html
render docs/resources.md resources 'External resource actions' /resources.html
render docs/database.md database 'Database and migrations' /database.html
render docs/site-map.md site-map Navigation /site-map.html
render docs/releases.md releases 'Release workflow' /releases.html
hugo --source "$site" --destination "$out"
touch "$out/.nojekyll"
python3 scripts/check-docs.py "$out"
