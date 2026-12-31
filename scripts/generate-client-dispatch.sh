#!/bin/sh
# Generate only Wall's client dispatcher. Preserve the existing hand-written
# server flag parser and its backwards-compatible binary entrypoint.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT HUP INT TERM
mkdir -p "$scratch/internal/wallclient"
cp "$root/go.mod" "$root/go.sum" "$scratch/"
cp "$root"/internal/wallclient/*.go "$scratch/internal/wallclient/"
cp -R "$root/skills" "$scratch/skills"
go run github.com/arran4/go-subcommand/cmd/gosubc@v0.0.38 generate \
  --dir "$scratch" --path internal/wallclient --separate-dispatch \
  --dispatcher-package dispatch --project-provenance=false --timestamp=false \
  --emit-go-generate=false --regenerate-command 'go generate ./internal/wallclient'
# The generated main/process/dispatcher adapter is intentionally not copied.
# Only these generator-owned directories and error type are copied.
for name in dispatch templates; do
  rm -rf -- "$root/cmd/wall/$name"
  cp -R "$scratch/cmd/wall/$name" "$root/cmd/wall/$name"
done
cp "$scratch/cmd/errors.go" "$root/cmd/errors.go"
