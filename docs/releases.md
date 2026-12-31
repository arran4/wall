# Releases

Ordinary pushes to main and pull requests validate the code and container;
they never publish. A monthly check verifies the same graph without publishing.
Request a patch explicitly:

```sh
gh workflow run ci.yml --ref main -f mode=release-patch
```

The publisher starts only after workflow, code, documentation, snapshot archive
and container verification. It
checks the exact tested main commit, selects the next patch with the shared `git-tag-inc` tool from the highest
stable remote SemVer tag (first release: `v0.0.1`), requires the previous stable release and image to be complete (if present), verifies there is no
collision, pushes the tag without force, and uses one GoReleaser publisher to
produce the Linux archives, checksums and versioned GHCR image. Concurrent
release requests use the same concurrency group. No tag is ever rewritten.

## Recover a failed publication

If a stable tag was pushed but publishing did not finish, another patch
request stops instead of skipping that release. Inspect the Actions run,
check the exact tag and inspect any release and image already present. If
the latest stable tag exists and there is **no GitHub release** for it,
explicitly resume the verified immutable tag (substitute the actual tag):

```sh
gh workflow run ci.yml --ref v0.0.1 -f mode=publish-tag
```

Recovery retests the exact tag, requires it to be reachable from main and the
latest stable remote tag, and publishes only if no release record exists. If
a partial/draft or already-published release exists, stop and inspect its
assets and registry manifest; automatic recovery deliberately does not delete
or overwrite existing releases. Resolve that partial publication explicitly
before creating another patch. A failure before tag creation may instead be
retried with the normal patch command once the original cause is resolved.


## Indexed Gentoo binary package

Stable releases build the existing Linux amd64/arm64 archives and Docker
images as usual, but GoReleaser leaves the GitHub release in draft. The
pinned Pull Packager action renders and uploads the `app-misc/wall-cli-bin`
recipe and `pull-packager-index.json` from the exact tagged source.
The workflow compares published-to-draft archive and recipe bytes to the
local artifacts, checks the SHA-256 index and architecture-specific archive
members, verifies the Docker image manifest, and only then publishes the
completed release. This ensures release receivers see all assets together,
without a later index upload racing the published event.

No old tag or public release is modified. If the draft gate fails, inspect
the incomplete draft and exact tag before resolving it manually; do not
rerun a new release over it. The indexed Gentoo receiver generates a reviewable
overlay package update after publication. Install with your normal Gentoo
package workflow after that recipe is merged. The package installs the same archive binary as `wall-cli` to avoid the
existing util-linux `wall` utility. It supports the server and the [owner CLI](cli.md).

## Pull request notes and release discussion

The same publisher generates GitHub's PR-based release notes for the exact
stable tag and its preceding stable ancestor. It also lists additional source
PRs whose exact heads or verified merge commits are included in the release
range, including PRs integrated through a PR forest. These are not claimed
to have been merged individually. Direct commits and changes without PR
metadata remain accessible through the complete change-range link.

The publisher checks the discussion category before creating a tag. It uses
GitHub's native release discussion option in the final draft-publication
step, after the package index and image checks. The default category is
`Announcements`; set the repository variable `WALL_RELEASE_DISCUSSION_CATEGORY`
to another existing category if needed. Publication verifies the release's
linked discussion URL. Existing releases are not republished on retry.

For a read-only preview from a full checkout with GitHub CLI access:

```sh
GITHUB_REPOSITORY=arran4/wall bash scripts/release-notes.sh v0.0.8 v0.0.7
```

GitHub's generate-notes endpoint returns text without saving a release. For
an older published release, review this preview and its current release
metadata first. Only with explicit approval, edit the notes of the existing
mutable release (not its tag or artifacts); GitHub's update-release API can
also attach a discussion by category, and ignores that parameter if a
linked discussion already exists. No old release is altered automatically.
