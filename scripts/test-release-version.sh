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

# Exercise Wall's publication policy around the real shared tag mutation.
# Stand in only for GitHub release metadata and the image registry.
mkdir -p "$scratch/bin" scripts
cp "$root/scripts/prepare-release.sh" "$root/scripts/release-version.sh" scripts/
cat >"$scratch/bin/gh" <<'GH'
#!/usr/bin/env bash
set -eu
[[ "$1" == api ]]
cat "$FIXTURE_RELEASES"
GH
cat >"$scratch/bin/docker" <<'DOCKER'
#!/usr/bin/env bash
set -eu
[[ "$1 $2 $3" == "buildx imagetools inspect" && "$4" == "$FIXTURE_IMAGE" ]]
DOCKER
chmod +x "$scratch/bin/"*
export PATH="$scratch/bin:$PATH" GITHUB_REPOSITORY=example/wall
export FIXTURE_RELEASES="$scratch/releases.json" FIXTURE_IMAGE=unavailable
printf '[[]]\n' > "$FIXTURE_RELEASES"
gate() { bash scripts/prepare-release.sh "$1" "$2" "$sha"; }
[[ "$(gate release-patch refs/heads/main)" == v0.0.1 ]]
if gate release-patch refs/heads/main >/dev/null 2>&1; then
  echo "Increment skipped a missing previous release" >&2; exit 1
fi
[[ "$(gate publish-tag refs/tags/v0.0.1)" == v0.0.1 ]]
printf '[[{"tag_name":"v0.0.1","draft":false,"prerelease":false,"assets":[{"name":"checksums.txt"},{"name":"amd64.tar.gz"},{"name":"arm64.tar.gz"}]}]]\n' > "$FIXTURE_RELEASES"
if gate release-patch refs/heads/main >/dev/null 2>&1; then
  echo "Increment skipped unavailable previous image" >&2; exit 1
fi
export FIXTURE_IMAGE=ghcr.io/example/wall:v0.0.1
[[ "$(gate release-patch refs/heads/main)" == v0.0.2 ]]
[[ "$(git ls-remote origin refs/tags/v0.0.2 | cut -f1)" == "$sha" ]]
if gate publish-tag refs/tags/v0.0.1 >/dev/null 2>&1; then
  echo "Old or published tag recovery accepted" >&2; exit 1
fi
printf '[[{"tag_name":"v0.0.2","draft":false,"prerelease":false,"assets":[{"name":"checksums.txt"},{"name":"amd64.tar.gz"},{"name":"arm64.tar.gz"}]}]]\n' > "$FIXTURE_RELEASES"
export FIXTURE_IMAGE=ghcr.io/example/wall:v0.0.2
git tag v09.0.0
git push -q origin refs/tags/v09.0.0
if gate release-patch refs/heads/main >/dev/null 2>&1; then
  echo "Ambiguous noncanonical version accepted" >&2; exit 1
fi
[[ -z "$(git ls-remote origin refs/tags/v9.0.1)" ]]
git push -q origin :refs/tags/v09.0.0
git tag -d v09.0.0 >/dev/null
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
