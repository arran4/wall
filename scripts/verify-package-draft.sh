#!/usr/bin/env bash
set -euo pipefail
tag="${1:?stable tag}"
candidate="${2:?candidate directory}"
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
version="${tag#v}"
repo="${GITHUB_REPOSITORY:?}"
recipe="wall-cli-bin-$version.ebuild"
metadata="$recipe.metadata.xml"
index=pull-packager-index.json
test -f "$candidate/$recipe"
test -f "$candidate/$index"
test -f "$candidate/$metadata"
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
gh release view "$tag" --repo "$repo" --json tagName,isDraft,isPrerelease,assets |
  jq -e --arg tag "$tag" --arg recipe "$recipe" --arg metadata "$metadata" --arg index "$index" '
    .tagName==$tag and .isDraft and (.isPrerelease|not) and
    ([.assets[].name]|index($recipe)!=null and index($metadata)!=null and index($index)!=null and index("checksums.txt")!=null) and
    ([.assets[].name|select(endswith(".tar.gz"))]|length==2)' >/dev/null
gh release download "$tag" --repo "$repo" --pattern "$recipe" --pattern "$metadata" --pattern "$index" --pattern checksums.txt \
  --pattern "wall_${version}_linux_*.tar.gz" --dir "$scratch"
cmp "$candidate/$recipe" "$scratch/$recipe"
cmp "$candidate/$index" "$scratch/$index"
cmp "$candidate/$metadata" "$scratch/$metadata"
cmp dist/checksums.txt "$scratch/checksums.txt"
hash=$(sha256sum "$scratch/$recipe"|cut -d' ' -f1)
metadata_hash=$(sha256sum "$scratch/$metadata"|cut -d' ' -f1)
jq -e --arg repo "$repo" --arg tag "$tag" --arg recipe "$recipe" --arg hash "$hash" \
  --arg metadata "$metadata" --arg metadata_hash "$metadata_hash" '
  .version==1 and .repository==$repo and .tag==$tag and
  (.files|length)==2 and
  ([.files[]|{target,asset,path,sha256}]|sort_by(.target))==([
    {target:"ebuild",asset:$recipe,path:("app-misc/wall-cli-bin/"+$recipe),sha256:$hash},
    {target:"gentoo-metadata",asset:$metadata,path:"app-misc/wall-cli-bin/metadata.xml",sha256:$metadata_hash}
  ]|sort_by(.target))' "$scratch/$index" >/dev/null
# Pull Packager generates and validates the native XML. Require the paired
# maintainer/upstream declaration, rather than duplicating the contact value.
grep -E '<maintainer type="(person|project)">' "$scratch/$metadata"
grep -E '<email>[^<]+</email>' "$scratch/$metadata"
grep -F "<remote-id type=\"github\">$repo</remote-id>" "$scratch/$metadata"
bash -n "$scratch/$recipe"
grep -Fx 'EAPI=8' "$scratch/$recipe"
grep -Fx 'LICENSE="AGPL-3"' "$scratch/$recipe"
grep -Fx 'KEYWORDS="~amd64 ~arm64"' "$scratch/$recipe"
grep -F 'newbin wall wall-cli' "$scratch/$recipe"
for arch in amd64 arm64; do
  archive="wall_${version}_linux_${arch}.tar.gz"
  cmp "dist/$archive" "$scratch/$archive"
  grep -F "https://github.com/$repo/releases/download/$tag/$archive" "$scratch/$recipe"
  inventory=$(tar -tzf "$scratch/$archive")
  for member in wall LICENSE README.md docs/cli.md skills/wall/SKILL.md; do
    grep -Fx "$member" <<<"$inventory"
  done
done
(cd "$scratch"; sha256sum -c checksums.txt)
mkdir "$scratch/native" "$scratch/arm"
tar -xzf "$scratch/wall_${version}_linux_amd64.tar.gz" -C "$scratch/native"
tar -xzf "$scratch/wall_${version}_linux_arm64.tar.gz" -C "$scratch/arm"
file "$scratch/arm/wall"|grep -F 'ARM aarch64'
[[ $("$scratch/native/wall" version) == "$tag" ]]
# Exercise the exact recipe's simple install function with safe staging
# helpers. Never install into the runner's real /usr/bin or replace util-linux wall.
(
  cd "$scratch/native"
  image="$scratch/image"
  P="wall-cli-bin-$version"
  WORKDIR="$scratch/native"
  newbin() { install -Dm755 "$1" "$image/usr/bin/$2"; }
  dodoc() { for source in "$@"; do install -Dm644 "$source" "$image/usr/share/doc/wall-cli-bin/$(basename "$source")"; done; }
  insinto() { [[ "$1" == /usr/share/wall/skills/wall ]]; ins_dest="$image$1"; }
  doins() { [[ -n "${ins_dest:-}" && "$#" == 1 && "$1" == skills/wall/SKILL.md ]]; install -Dm644 "$1" "$ins_dest/$(basename "$1")"; }
  source "$scratch/$recipe"
  src_install
)
test ! -e "$scratch/image/usr/bin/wall"
cmp "$scratch/native/wall" "$scratch/image/usr/bin/wall-cli"
cmp "$scratch/native/skills/wall/SKILL.md" "$scratch/image/usr/share/wall/skills/wall/SKILL.md"
[[ $("$scratch/image/usr/bin/wall-cli" version) == "$tag" ]]
"$scratch/image/usr/bin/wall-cli" post add --help 2>&1 | grep -F -- '--event-id'
echo "PASS: exact draft archive, indexed Gentoo recipe and native CLI metadata"
