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
