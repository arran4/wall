#!/usr/bin/env bash
set -euo pipefail
# Test the built archives, not a fresh source build.
cd "$(dirname "$0")/../dist"
sha256sum -c checksums.txt
shopt -s nullglob
amd=(wall*linux*amd64.tar.gz)
arm=(wall*linux*arm64.tar.gz)
[[ "${#amd[@]}" == 1 && "${#arm[@]}" == 1 ]]
scratch="$(mktemp -d)"
pid=
trap 'if [[ -n "$pid" ]]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi; rm -rf -- "$scratch"' EXIT
mkdir "$scratch/amd" "$scratch/arm"
tar -xzf "${amd[0]}" -C "$scratch/amd"
tar -xzf "${arm[0]}" -C "$scratch/arm"
test -x "$scratch/amd/wall"
test -x "$scratch/arm/wall"
cmp ../skills/wall/SKILL.md "$scratch/amd/skills/wall/SKILL.md"
cmp ../skills/wall/SKILL.md "$scratch/arm/skills/wall/SKILL.md"
sh ../scripts/test-skill.sh "$scratch/amd/wall" "$scratch/amd/skills/wall/SKILL.md"
file "$scratch/arm/wall" | grep -q 'ARM aarch64'
expected="$(jq -er '.tag | strings | select(length>0)' metadata.json)"
[[ "$("$scratch/amd/wall" version)" == "$expected" ]]
WALL_BOOTSTRAP_TOKEN=synthetic-ci-only-bootstrap-token "$scratch/amd/wall" serve \
  -data-dir "$scratch/data" -listen 127.0.0.1:18089 -base-url http://localhost:18089 >"$scratch/server.log" 2>&1 &
pid=$!
for _ in $(seq 1 40); do
  if curl -fsS http://127.0.0.1:18089/healthz | grep -qx ok; then
    page="$(curl -fsS http://127.0.0.1:18089/login)"
    grep -Fq '<footer><a href="https://github.com/arran4/wall">Wall</a> ' <<< "$page"
    if [[ "$expected" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
      grep -Fq "href=\"https://github.com/arran4/wall/releases/tag/$expected\">$expected</a>" <<< "$page"
    else
      grep -Fq ">Wall</a> $expected</footer>" <<< "$page"
    fi
    if [[ "${1:-}" == --browser ]]; then
      node ../scripts/test-browser-forms.mjs http://localhost:18089
    fi
    sh ../scripts/test-cli.sh "$scratch/amd/wall"
    sh ../scripts/test-scenario-cli.sh "$scratch/amd/wall"
    sh ../scripts/test-agent-cli.sh "$scratch/amd/wall"
    sh ../scripts/test-cli-web.sh "$scratch/amd/wall"
    exit 0
  fi
  sleep 0.5
done
cat "$scratch/server.log"
exit 1
