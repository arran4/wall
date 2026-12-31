#!/usr/bin/env bash
# Read-only category preflight and post-publish verification. The release
# publisher alone requests the actual native release discussion attachment.
set -euo pipefail
: "${GITHUB_REPOSITORY:?repository owner/name}"
repo="$GITHUB_REPOSITORY"
case "${1:?check or verify}" in
  check)
    category="${2:?discussion category}"
    gh api graphql -f query='query($owner:String!,$name:String!){repository(owner:$owner,name:$name){discussionCategories(first:25){nodes{name}}}}' \
      -f owner="${repo%/*}" -f name="${repo#*/}" |
      jq -e --arg category "$category" '
        ((.errors // []) | length) == 0 and
        ([.data.repository.discussionCategories.nodes[]? | select(.name == $category)] | length) == 1
      ' >/dev/null || { echo "Release discussion category '$category' is unavailable; no tag prepared." >&2; exit 1; }
    ;;
  verify)
    tag="${2:?published tag}"
    gh api "repos/$repo/releases/tags/$tag" |
      jq -er --arg repo "$repo" --arg tag "$tag" '
        select(.tag_name == $tag and .draft == false and .prerelease == false)
        | .discussion_url
        | select(type=="string" and startswith("https://github.com/"+$repo+"/discussions/"))
        | select(ltrimstr("https://github.com/"+$repo+"/discussions/") | test("^[1-9][0-9]*$"))
      ' || { echo "Published release discussion link not verified; inspect the existing release before retrying." >&2; exit 1; }
    ;;
  *)
    echo "Usage: release-discussion.sh check CATEGORY | verify TAG" >&2; exit 2 ;;
esac
