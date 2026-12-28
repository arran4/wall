#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
check() {
  local expected="$1" input="$2" mode="${3:-next}" actual
  actual="$(printf '%s' "$input" | bash scripts/release-version.sh "$mode")"
  [[ "$actual" == "$expected" ]] || { printf 'Expected %s, got %s\n' "$expected" "$actual" >&2; exit 1; }
}
check v0.0.1 ''
check v0.0.1 $'v0.1.0-rc.1\nnot-a-version\nv01.2.3\n'
check v0.0.2 $'v0.0.1\n'
check v1.10.3 $'v1.9.99\nv1.10.2\nv2.0.0-rc.1\nv1.8.0\n'
check v4.0.1 $'v4.0.0\nv3.999.999'
check v1.2.10 $'v1.2.9\nv1.2.8\nv1.2.09\n'
check v1.2.9 $'v1.2.9\nv2.0.0-rc.1\n' latest
check '' $'v2.0.0-rc.1\n' latest
if printf '%s\n' v1.2.9999999999 | bash scripts/release-version.sh next >/dev/null 2>&1; then
  echo "Unexpected acceptance of overflowing patch" >&2; exit 1
fi
printf 'Release version cases passed\n'
