#!/usr/bin/env bash
set -euo pipefail
# The Wall gate owns publication readiness; git-tag-inc owns version selection
# and immutable tag preparation. Test the real CLI against a disposable remote.
cd "$(dirname "$0")/.."
root="$PWD"
scratch="$(mktemp -d)"
trap 'rm -rf -- "$scratch"' EXIT
git init -q --bare "$scratch/remote.git"
git init -q -b main "$scratch/work"
cd "$scratch/work"
git -c user.name=Fixture -c user.email=fixture@example.test commit --allow-empty -qm fixture
git remote add origin "$scratch/remote.git"
git push -q -u origin main
sha="$(git rev-parse HEAD)"
check() {
  local expected="$1" actual
  actual="$(git-tag-inc --remote origin --stable-base --print-version-only patch)"
  [[ "$actual" == "$expected" ]] || { printf 'Expected %s, got %s\n' "$expected" "$actual" >&2; exit 1; }
}
check v0.0.1
for tag in v1.9.99 v1.10.2 v2.0.0-rc.1; do git tag "$tag"; done
git push -q origin --tags
check v1.10.3
latest="$(git ls-remote --tags --refs origin | cut -f2 | sed 's,^refs/tags/,,' | bash "$root/scripts/release-version.sh")"
[[ "$latest" == v1.10.2 ]]
actual="$(git-tag-inc --remote origin --branch main --commit "$sha" --tag v1.10.3 --push)"
[[ "$actual" == v1.10.3 ]]
[[ "$(git ls-remote origin refs/tags/v1.10.3 | cut -f1)" == "$sha" ]]
git -c user.name=Fixture -c user.email=fixture@example.test commit --allow-empty -qm advance
git push -q origin main
if git-tag-inc --remote origin --branch main --commit "$sha" --tag v1.10.4 --push >/dev/null 2>&1; then
  echo "Stale verified commit unexpectedly accepted" >&2; exit 1
fi
[[ -z "$(git ls-remote origin refs/tags/v1.10.4)" ]]
printf 'Release version and exact tag lease cases passed\n'
