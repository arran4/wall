#!/usr/bin/env bash
# Exercise the publisher's draft verifier, with no network or release mutation.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT
export GITHUB_REPOSITORY=fixture/wall
export FIXTURE_RELEASE="$work/release"
mkdir "$work/bin" "$work/dist" "$work/candidate" "$FIXTURE_RELEASE" "$work/contents"
cat >"$work/bin/gh" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
case "$1:$2" in
 release:view)
   [[ "$3" == v0.1.0 ]]
   find "$FIXTURE_RELEASE" -maxdepth 1 -type f -printf '%f\n' | jq -Rn '[inputs|{name:.}]|{tagName:"v0.1.0",isDraft:true,isPrerelease:false,assets:.}'
   ;;
 release:download)
   [[ "$3" == v0.1.0 ]]
   shift 3
   patterns=(); dest=
   while (( $# )); do
     case "$1" in
       --repo) [[ "$2" == fixture/wall ]]; shift 2;;
       --pattern) patterns+=("$2"); shift 2;;
       --dir) dest=$2; shift 2;;
       *) exit 97;;
     esac
   done
   [[ -d "$dest" ]]
   shopt -s nullglob
   for pattern in "${patterns[@]}"; do
     files=("$FIXTURE_RELEASE"/$pattern)
     (( ${#files[@]} > 0 ))
     cp -- "${files[@]}" "$dest/"
   done
   ;;
 *) exit 97;;
esac
MOCK
chmod +x "$work/bin/gh"
export PATH="$work/bin:$PATH"
cd "$work"
recipe=wall-cli-bin-0.1.0.ebuild
metadata="$recipe.metadata.xml"
index=pull-packager-index.json
mkdir -p contents/docs contents/skills/wall
printf '%s\n' 'synthetic docs' > contents/README.md
cp contents/README.md contents/LICENSE
cp contents/README.md contents/docs/cli.md
printf '%s\n' 'synthetic bundled skill' > contents/skills/wall/SKILL.md
# A minimal ARM64 ELF fixture exercises inventory/architecture without
# a cross-compiler; the native fixture implements only the tested CLI contract.
# GoReleaser archives use root-relative member names.
for arch in amd64 arm64; do
  if [[ "$arch" == amd64 ]]; then
    cat >contents/wall <<'NATIVE'
#!/usr/bin/env bash
case "$*" in
 version) echo v0.1.0;;
 'post add --help') echo --event-id;;
 *) exit 1;;
esac
NATIVE
  else
    printf '%s' 'f0VMRgIBAQAAAAAAAAAAAAIAtwABAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAEAAOAAAAEAAAAAAAA==' | base64 -d > contents/wall
  fi
  chmod +x contents/wall
  tar -C contents -czf "dist/wall_0.1.0_linux_$arch.tar.gz" wall README.md LICENSE docs/cli.md skills/wall/SKILL.md
done
(cd dist; sha256sum *.tar.gz > checksums.txt)
cat >"candidate/$recipe" <<'RECIPE'
EAPI=8
LICENSE="AGPL-3"
KEYWORDS="~amd64 ~arm64"
SRC_URI="
 amd64? ( https://github.com/fixture/wall/releases/download/v0.1.0/wall_0.1.0_linux_amd64.tar.gz )
 arm64? ( https://github.com/fixture/wall/releases/download/v0.1.0/wall_0.1.0_linux_arm64.tar.gz )"
src_install() {
  newbin wall wall-cli
  dodoc README.md LICENSE docs/*.md
  insinto /usr/share/wall/skills/wall
  doins skills/wall/SKILL.md
}
RECIPE
cat >"candidate/$metadata" <<'XML'
<?xml version="1.0" encoding="UTF-8"?>
<pkgmetadata>
  <maintainer type="person"><email>fixture@example.invalid</email></maintainer>
  <upstream><remote-id type="github">fixture/wall</remote-id></upstream>
</pkgmetadata>
XML
jq -n --arg recipe "$recipe" --arg rh "$(sha256sum "candidate/$recipe"|cut -d' ' -f1)" \
  --arg meta "$metadata" --arg mh "$(sha256sum "candidate/$metadata"|cut -d' ' -f1)" '
  {version:1,repository:"fixture/wall",tag:"v0.1.0",files:[
   {target:"ebuild",asset:$recipe,path:("app-misc/wall-cli-bin/"+$recipe),sha256:$rh},
   {target:"gentoo-metadata",asset:$meta,path:"app-misc/wall-cli-bin/metadata.xml",sha256:$mh}
  ]}' > "candidate/$index"
cp dist/* candidate/* "$FIXTURE_RELEASE/"
verify() { bash "$root/scripts/verify-package-draft.sh" v0.1.0 candidate; }
reject() { if verify >"$work/failure.log" 2>&1; then echo "Unexpectedly accepted $1"; exit 1; fi; }
verify
mv "$FIXTURE_RELEASE/$metadata" "$work/meta.saved"
reject "missing published metadata"
mv "$work/meta.saved" "$FIXTURE_RELEASE/$metadata"
printf 'tamper\n' >>"$FIXTURE_RELEASE/$metadata"
reject "mismatched published metadata"
cp "candidate/$metadata" "$FIXTURE_RELEASE/$metadata"
cp "candidate/$index" "$work/index.saved"
jq '.files[1].path="app-misc/unrelated/metadata.xml"' "$work/index.saved" >"candidate/$index"
cp "candidate/$index" "$FIXTURE_RELEASE/$index"
reject "wrong metadata package"
cp "$work/index.saved" "candidate/$index"
cp "candidate/$index" "$FIXTURE_RELEASE/$index"
jq '.files[1].sha256="not-its-checksum"' "$work/index.saved" >"candidate/$index"
cp "candidate/$index" "$FIXTURE_RELEASE/$index"
reject "wrong metadata checksum"
cp "$work/index.saved" "candidate/$index"
cp "candidate/$index" "$FIXTURE_RELEASE/$index"
verify >/dev/null
echo 'PASS: draft verifier covers companion, exact checksums, package identity and installed CLI skill.'
