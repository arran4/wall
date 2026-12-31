#!/usr/bin/env bash
# No network calls, live tags, releases, or Discussion mutations.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
export FIXTURE_DIR="$work"
export GITHUB_REPOSITORY=fixture/wall
mkdir "$work/bin" "$work/git"
cat >"$work/bin/gh" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
case "$*" in
  "api --method POST repos/fixture/wall/releases/generate-notes "*)
    [[ "$*" == *"tag_name=v0.0.2"* && "$*" == *"previous_tag_name=v0.0.1"* && "$*" == *"target_commitish=$(cat "$FIXTURE_DIR/tag-head")"* ]]
    cat "$FIXTURE_DIR/native.json"
    ;;
  "api --paginate --slurp repos/fixture/wall/pulls?state=all&per_page=100")
    cat "$FIXTURE_DIR/prs.json"
    ;;
  "api graphql "*)
    cat "$FIXTURE_DIR/categories.json"
    ;;
  "api repos/fixture/wall/releases/tags/v0.0.2")
    cat "$FIXTURE_DIR/release.json"
    ;;
  *)
    echo "Unrecognized mock request: $*" >&2; exit 97 ;;
esac
MOCK
chmod +x "$work/bin/gh"
export PATH="$work/bin:$PATH"
cd "$work/git"
git init -q -b main
git config user.name Fixture
git config user.email fixture@example.invalid
git commit -qm root --allow-empty
old="$(git rev-parse HEAD)"
git tag v0.0.1
git switch -qc outside
git commit -qm unrelated --allow-empty
outside="$(git rev-parse HEAD)"
git tag v0.0.9
git switch -q main
git switch -qc source
git commit -qm source --allow-empty
source="$(git rev-parse HEAD)"
git switch -q main
git merge -q --no-ff source -m integration
integrated="$(git rev-parse HEAD)"
git commit -qm squash --allow-empty
squashed="$(git rev-parse HEAD)"
git commit -qm direct --allow-empty
target="$(git rev-parse HEAD)"
git tag v0.0.2
git tag v0.0.2-rc.1
git tag v0.0.3
printf '%s' "$target" >"$work/tag-head"
jq -n '{body:"## What’s Changed\n* Integrated in https://github.com/fixture/wall/pull/12\n\n**Full Changelog**: old-placeholder\n"}' >"$work/native.json"
jq -n --arg old "$old" --arg source "$source" --arg integrated "$integrated" --arg outside "$outside" --arg squashed "$squashed" --arg target "$target" '
  def pr($n;$title;$head;$merge;$merged):
    {number:$n,title:$title,html_url:("https://github.com/fixture/wall/pull/"+($n|tostring)),head:{sha:$head},merge_commit_sha:$merge,merged_at:$merged};
  [[pr(12;"Integration";$integrated;$integrated;"2026-01-01"),pr(123;"Source snapshot";$source;null;null),
    pr(15;"Already in previous";$old;null;null),pr(17;"Squash from elsewhere";$outside;$squashed;"2026-01-01")],
   [pr(18;"Outside range";$outside;null;null),pr(19;"Unmerged test merge";$outside;$target;null),
    pr(123;"Source snapshot";$source;null;null)]]
' >"$work/prs.json"
bash "$root/scripts/release-notes.sh" v0.0.2 >"$work/notes"
grep -Fq 'https://github.com/fixture/wall/pull/12' "$work/notes"
grep -Fq '[#123](https://github.com/fixture/wall/pull/123)' "$work/notes"
grep -Fq '[#17](https://github.com/fixture/wall/pull/17)' "$work/notes"
[[ "$(grep -Fc '[#123]' "$work/notes")" == 1 ]]
! grep -Fq '[#12]' "$work/notes"
! grep -Eq '\[#(15|18|19)\]' "$work/notes"
! grep -Fq old-placeholder "$work/notes"
grep -Fq 'https://github.com/fixture/wall/compare/v0.0.1...v0.0.2' "$work/notes"
grep -Fq 'direct commits' "$work/notes"
bash "$root/scripts/release-notes.sh" v0.0.2 v0.0.1 >"$work/explicit"
cmp "$work/notes" "$work/explicit"
if bash "$root/scripts/release-notes.sh" v0.0.2 v0.0.9 >/dev/null 2>&1; then echo "Nonancestor base accepted" >&2; exit 1; fi
if bash "$root/scripts/release-notes.sh" v0.0.2 v0.0.3 >/dev/null 2>&1; then echo "Higher tag accepted" >&2; exit 1; fi
bash "$root/scripts/release-notes.sh" v0.0.1 >"$work/first"
grep -Fq 'First stable release' "$work/first"
grep -Fq 'https://github.com/fixture/wall/commits/v0.0.1' "$work/first"
# No partial/malformed PR inventory silently accepted.
cp "$work/prs.json" "$work/prs.saved"
printf '{"wrong":"shape"}\n' >"$work/prs.json"
if bash "$root/scripts/release-notes.sh" v0.0.2 >/dev/null 2>&1; then echo "Invalid PR inventory accepted" >&2; exit 1; fi
mv "$work/prs.saved" "$work/prs.json"
printf '%s\n' '{"data":{"repository":{"discussionCategories":{"nodes":[{"name":"Announcements"},{"name":"Release Announcements"}]}}}}' >"$work/categories.json"
bash "$root/scripts/release-discussion.sh" check Announcements
bash "$root/scripts/release-discussion.sh" check 'Release Announcements'
if bash "$root/scripts/release-discussion.sh" check Unknown >/dev/null 2>&1; then echo "Missing category accepted" >&2; exit 1; fi
printf '%s\n' '{"errors":[{"message":"denied"}]}' >"$work/categories.json"
if bash "$root/scripts/release-discussion.sh" check Announcements >/dev/null 2>&1; then echo "Failed category query accepted" >&2; exit 1; fi
printf '%s\n' '{"tag_name":"v0.0.2","draft":false,"prerelease":false,"discussion_url":"https://github.com/fixture/wall/discussions/3"}' >"$work/release.json"
[[ "$(bash "$root/scripts/release-discussion.sh" verify v0.0.2)" == "https://github.com/fixture/wall/discussions/3" ]]
printf '%s\n' '{"tag_name":"v0.0.2","draft":false,"prerelease":false}' >"$work/release.json"
if bash "$root/scripts/release-discussion.sh" verify v0.0.2 >/dev/null 2>&1; then echo "Missing discussion accepted" >&2; exit 1; fi
echo "PASS: exact stable release range, native PR notes, additional integrated/squashed PRs, deduplication, first release, unmatched changes, category and linked-discussion verification"
