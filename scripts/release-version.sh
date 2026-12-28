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
printf '%s\n' "$latest"
