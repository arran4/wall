#!/bin/sh
# Native executable's offline help, export and create-only install.
set -eu
bin=$(realpath "${1:?usage: test-skill.sh WALL_BINARY [SKILL_MD]}")
reference=${2:-}
[ -z "$reference" ] || reference=$(realpath "$reference")
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT HUP INT TERM
mkdir "$scratch/home" "$scratch/project"
export HOME="$scratch/home"
export XDG_CONFIG_HOME="$scratch/config"
cd "$scratch/project"
"$bin" skill >/dev/null 2>&1
[ ! -e .agents ] && [ ! -e "$XDG_CONFIG_HOME" ]
"$bin" skill export > "$scratch/export.md"
grep -Fxq 'name: wall' "$scratch/export.md"
grep -Fq 'owner and agent informational append' "$scratch/export.md"
[ -z "$reference" ] || cmp "$scratch/export.md" "$reference"
[ ! -e .agents ] && [ ! -e "$XDG_CONFIG_HOME" ]
"$bin" skill export --output "$scratch/export"
cmp "$scratch/export.md" "$scratch/export/wall/SKILL.md"
"$bin" skill install
cmp "$scratch/export.md" .agents/skills/wall/SKILL.md
printf '%s\n' 'local adjustment' > .agents/skills/wall/SKILL.md
if "$bin" skill install; then echo 'overwrote local skill' >&2; exit 1; fi
grep -Fxq 'local adjustment' .agents/skills/wall/SKILL.md
"$bin" skill install --scope user --agent codex
cmp "$scratch/export.md" "$HOME/.codex/skills/wall/SKILL.md"
[ ! -e "$XDG_CONFIG_HOME" ]
echo 'PASS: compiled Wall CLI skill export/install and create-only offline protection'
