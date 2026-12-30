#!/usr/bin/env bash
set -euo pipefail
tag="${1:?stable tag}"
candidate="${2:?candidate directory}"
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
version="${tag#v}"
repo="${GITHUB_REPOSITORY:?}"
recipe="wall-cli-bin-$version.ebuild"
index=pull-packager-index.json
test -f "$candidate/$recipe"
test -f "$candidate/$index"
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
gh release view "$tag" --repo "$repo" --json tagName,isDraft,isPrerelease,assets |
  jq -e --arg tag "$tag" --arg recipe "$recipe" --arg index "$index" '
    .tagName==$tag and .isDraft and (.isPrerelease|not) and
    ([.assets[].name]|index($recipe)!=null and index($index)!=null and index("checksums.txt")!=null) and
    ([.assets[].name|select(endswith(".tar.gz"))]|length==2)' >/dev/null
gh release download "$tag" --repo "$repo" --pattern "$recipe" --pattern "$index" --pattern checksums.txt \
  --pattern "wall_${version}_linux_*.tar.gz" --dir "$scratch"
cmp "$candidate/$recipe" "$scratch/$recipe"
cmp "$candidate/$index" "$scratch/$index"
cmp dist/checksums.txt "$scratch/checksums.txt"
hash=$(sha256sum "$scratch/$recipe"|cut -d' ' -f1)
jq -e --arg tag "$tag" --arg recipe "$recipe" --arg hash "$hash" '
  .tag==$tag and ([.files[].target]|unique)==["ebuild"] and
  (.files|length)==1 and .files[0].asset==$recipe and .files[0].sha256==$hash' "$scratch/$index" >/dev/null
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
  for member in wall LICENSE README.md docs/cli.md; do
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
  source "$scratch/$recipe"
  src_install
)
test ! -e "$scratch/image/usr/bin/wall"
cmp "$scratch/native/wall" "$scratch/image/usr/bin/wall-cli"
[[ $("$scratch/image/usr/bin/wall-cli" version) == "$tag" ]]
"$scratch/image/usr/bin/wall-cli" post add --help 2>&1 | grep -F -- '--event-id' 
echo "PASS: exact draft archive, indexed Gentoo recipe and native CLI metadata"
