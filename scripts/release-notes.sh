#!/usr/bin/env bash
# Read-only preview: GitHub generates native PR notes without storing a release.
# Supplement exact source/merge heads that are reachable in this tag range.
set -euo pipefail
: "${GITHUB_REPOSITORY:?repository owner/name}"
tag="${1:?stable tag}"
previous="${2:-}"
repo="$GITHUB_REPOSITORY"
stable='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
fail() { echo "$*" >&2; exit 1; }
[[ "$repo" =~ ^[a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+$ ]] || fail "Invalid repository name"
[[ "$tag" =~ $stable ]] || fail "Use an exact stable tag"
[[ "$(git rev-parse --is-shallow-repository)" == false ]] || fail "Fetch complete release history first"
commit="$(git rev-parse --verify "refs/tags/$tag^{commit}")"
if [[ -z "$previous" ]]; then
  # Only lower stable tags reachable from this exact target, never a newer
  # tag on another branch or a prerelease.
  tags="$(git tag --merged "$commit" --sort=version:refname)"
  while IFS= read -r candidate; do
    [[ "$candidate" == "$tag" ]] && break
    if [[ "$candidate" =~ $stable ]]; then previous="$candidate"; fi
  done <<<"$tags"
fi
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
range=("$commit")
compare="https://github.com/$repo/commits/$tag"
if [[ -n "$previous" ]]; then
  [[ "$previous" =~ $stable && "$previous" != "$tag" ]] || fail "Invalid previous stable tag"
  prev_commit="$(git rev-parse --verify "refs/tags/$previous^{commit}")"
  git merge-base --is-ancestor "$prev_commit" "$commit" || fail "Previous tag is not reachable from target"
  [[ "$(printf '%s\n%s\n' "$previous" "$tag" | LC_ALL=C sort -V | tail -1)" == "$tag" ]] || fail "Previous tag must be lower than target"
  range=("$prev_commit..$commit")
  compare="https://github.com/$repo/compare/$previous...$tag"
  # Explicit base uses the release range, even when previewing an older
  # published version. The endpoint returns notes but does not create/update
  # any release.
  gh api --method POST "repos/$repo/releases/generate-notes" \
    -f tag_name="$tag" -f target_commitish="$commit" -f previous_tag_name="$previous" \
    >"$work/native.json"
  jq -er '.body | strings' "$work/native.json" >"$work/native.md"
else
  # An initial release has no prior stable tag. Avoid an implicit comparison
  # with a later published release when previewing a historical first tag.
  printf '## First stable release\n' >"$work/native.md"
fi
git rev-list "${range[@]}" >"$work/commits"
# One paginated metadata inventory, not one API request for each commit. A
# closed/unmerged or open source PR is listed only if its exact head is present
# in the release range; this is evidence of included snapshot, not PR merge.
gh api --paginate --slurp "repos/$repo/pulls?state=all&per_page=100" >"$work/prs.json"
jq -e 'type=="array" and all(.[];type=="array") and
  all(.[][]; (.number|type=="number") and (.title|type=="string") and
    (.html_url|type=="string") and (.head.sha|type=="string"))' "$work/prs.json" >/dev/null
# The native API normally emits canonical PR URLs. Avoid prefix matching:
# #12 is not #123. Build a set of exact URL numbers, including empty result.
jq -Rn --rawfile native "$work/native.md" --arg repo "$repo" '
  [$native | scan("https://github[.]com/"+($repo|gsub("[.]";"[.]"))+"/pull/[0-9]+") | split("/") | last | tonumber]
  | unique' >"$work/native-ids.json"
jq -r --rawfile commits "$work/commits" --slurpfile listed "$work/native-ids.json" --arg repo "$repo" '
  ($commits | split("\n") | map(select(length>0)) | map({key:.,value:true}) | from_entries) as $included
  | [ .[][] | select($included[.head.sha] == true or
       (.merged_at != null and (.merge_commit_sha|type=="string") and $included[.merge_commit_sha] == true)) ]
  | unique_by(.number) | sort_by(.number)
  | map(select(.number as $n | ($listed[0] | index($n)) == null))
  | .[] | "* [" + ("#" + (.number|tostring)) + "](https://github.com/" + $repo + "/pull/" + (.number|tostring) + ") — " +
    (.title | gsub("[\\r\\n\\t]+";" ") | gsub("&";"&amp;") | gsub("<";"&lt;") | gsub(">";"&gt;"))
' "$work/prs.json" >"$work/sources.md"
# Keep GitHub native grouping/contributor notes, but replace the boilerplate
# compare line with the exact range so unmatched/direct commits are discoverable.
sed '/^\*\*Full Changelog\*\*:/d' "$work/native.md"
if [[ -s "$work/sources.md" ]]; then
  printf '\n## Additional included source PRs\n\n'
  printf 'These exact PR heads or merged commits are present in this release range. A source PR may have been integrated through a stacked/aggregate branch rather than merged individually.\n\n'
  cat "$work/sources.md"
fi
printf '\n## Complete change range\n\n'
printf 'PR notes summarize associated work; direct commits, integration bookkeeping and changes without exact PR metadata are available in the [complete changes](%s).\n' "$compare"
