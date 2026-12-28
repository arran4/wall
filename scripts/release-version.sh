#!/usr/bin/env bash
# Read exact tag names from stdin. Ignore prereleases and non-SemVer tags.
set -euo pipefail
stable=()
while IFS= read -r tag || [[ -n "$tag" ]]; do
  if [[ "$tag" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
    stable+=("$tag")
  fi
done
latest=
if (( ${#stable[@]} )); then
  latest="$(printf '%s\n' "${stable[@]}" | LC_ALL=C sort -V | tail -n 1)"
fi
case "${1:-next}" in
  latest) printf '%s\n' "$latest" ;;
  next)
    if [[ -z "$latest" ]]; then
      printf 'v0.0.1\n'
    else
      patch="${latest##*.}"
      # Fail closed rather than wrap Bash integer arithmetic.
      [[ ${#patch} -le 9 ]] || { echo "Patch component too large" >&2; exit 1; }
      printf '%s.%d\n' "${latest%.*}" "$((10#$patch + 1))"
    fi
    ;;
  *) echo "Usage: release-version.sh [latest|next]" >&2; exit 2 ;;
esac
