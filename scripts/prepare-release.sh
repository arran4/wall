#!/usr/bin/env bash
# Run only after verification on the checked-out GitHub Actions ref.
# Stdout is reserved for the final exact tag.
set -euo pipefail
mode="${1:?mode}"
ref="${2:?ref}"
sha="${3:?verified commit}"
: "${GITHUB_REPOSITORY:?repository}"
stable='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
fail() { echo "$*" >&2; exit 1; }
head="$(git rev-parse HEAD)"
[[ "$head" == "$(git rev-parse "$sha^{commit}")" ]] || fail "Checkout differs from the verified commit"
case "$mode" in
  release-patch) [[ "$ref" == refs/heads/main ]] || fail "release-patch requires main" ;;
  publish-tag) [[ "$ref" == refs/tags/* && "${ref#refs/tags/}" =~ $stable ]] || fail "publish-tag requires a stable existing tag ref" ;;
  *) fail "Unsupported mode: $mode" ;;
esac
git fetch origin --tags '+refs/heads/main:refs/remotes/origin/main' >&2
tags="$(git ls-remote --tags --refs origin | cut -f2 | sed 's,^refs/tags/,,')"
latest="$(printf '%s\n' "$tags" | bash scripts/release-version.sh)"
# A failed API or pagination request stops the release, rather than being
# mistaken for a missing release.
releases="$(gh api --paginate --slurp "repos/$GITHUB_REPOSITORY/releases?per_page=100")"
jq -e 'type=="array" and all(.[]; type=="array")' <<<"$releases" >/dev/null
release_count() {
  jq -r --arg tag "$1" '[.[][] | select(.tag_name==$tag)] | length' <<<"$releases"
}
if [[ "$mode" == release-patch ]]; then
  [[ "$(git rev-parse origin/main)" == "$head" ]] || fail "main advanced after verification"
  if [[ -n "$latest" ]]; then
    jq -e --arg tag "$latest" '[.[][] | select(.tag_name==$tag and (.draft|not) and (.prerelease|not) and ([.assets[].name] | index("checksums.txt") != null) and ([.assets[].name | select(endswith(".tar.gz"))] | length == 2))] | length == 1' <<<"$releases" >/dev/null ||
      fail "Latest stable tag $latest has no complete published release; inspect it and use publish-tag only if no release exists"
    docker buildx imagetools inspect "ghcr.io/$GITHUB_REPOSITORY:$latest" >&2 || fail "Latest stable image $latest is unavailable; inspect publication before incrementing"
  fi
  # The shared tool also understands noncanonical numeric spellings; Wall
  # publishes only strict stable SemVer. Refuse an ambiguous version base.
  while IFS= read -r candidate; do
    if [[ "$candidate" =~ ^v[+-]?[0-9]+\.[+-]?[0-9]+\.[0-9]+$ && ! "$candidate" =~ $stable ]]; then
      fail "Noncanonical release version $candidate needs inspection"
    fi
    if [[ "$candidate" =~ $stable && ! "$candidate" =~ ^v[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}$ ]]; then
      fail "Oversized release version $candidate needs inspection"
    fi
  done <<<"$tags"
  tag="$(git-tag-inc --remote origin --stable-base --print-version-only patch)"
  [[ "$tag" =~ $stable ]] || fail "Invalid computed tag"
  [[ "$(release_count "$tag")" == 0 ]] || fail "Release $tag already exists"
  [[ -z "$(git ls-remote --tags --refs origin "refs/tags/$tag")" ]] || fail "Remote tag $tag already exists"
  if git show-ref --verify --quiet "refs/tags/$tag"; then fail "Local tag $tag already exists"; fi
  [[ "$(git ls-remote origin refs/heads/main | cut -f1)" == "$head" ]] || fail "main advanced after verification"
  # Use the shared release tool with an exact validated tag; recheck the
  # inventory just before mutation so a concurrent release cannot be skipped.
  [[ "$(git ls-remote --tags --refs origin | cut -f2 | sed 's,^refs/tags/,,')" == "$tags" ]] || fail "Remote tags changed after verification"
  actual="$(git-tag-inc --remote origin --branch main --commit "$head" --tag "$tag" --push)"
  [[ "$actual" == "$tag" ]] || fail "Shared release tool returned an unexpected tag"
  # The shared remote-only operation need not leave a local tag for GoReleaser.
  # Fetch precisely that ref without force, then verify both local and remote.
  git fetch origin "refs/tags/$tag:refs/tags/$tag" >&2
else
  tag="${ref#refs/tags/}"
  [[ "$tag" == "$latest" ]] || fail "Recovery tag must be the latest stable remote tag"
  [[ "$(release_count "$tag")" == 0 ]] || fail "Release $tag already exists (possibly draft); inspect its assets before any manual recovery"
  git merge-base --is-ancestor "$head" origin/main || fail "Recovery tag is not reachable from main"
fi
# Verify the exact remote commit for lightweight or annotated tags.
remote="$(git ls-remote --tags origin "refs/tags/$tag" "refs/tags/$tag^{}" | awk -v tag="$tag" '$2=="refs/tags/"tag{raw=$1} $2=="refs/tags/"tag"^{}"{peeled=$1} END{print peeled?peeled:raw}')"
[[ "$remote" == "$head" && "$(git rev-parse "$tag^{commit}")" == "$head" ]] || fail "Remote tag does not point to the verified commit"
printf '%s\n' "$tag"
