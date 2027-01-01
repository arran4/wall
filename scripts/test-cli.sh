#!/bin/sh
# Exercise a compiled Wall archive/binary with an isolated server, synthetic
# owner, separate scoped token, and actual generated CLI commands.
set -eu
set +x
umask 077
bin=$(realpath "${1:?usage: test-cli.sh WALL_BINARY}")
port=${WALL_CLI_TEST_PORT:-18090}
base="http://127.0.0.1:$port"
scratch=$(mktemp -d)
pid=
trap 'if [ -n "$pid" ]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi; rm -rf -- "$scratch"' EXIT
if curl -sS --max-time 1 "$base/healthz" >/dev/null 2>&1; then
  echo "CLI smoke port is already occupied; stop." >&2
  exit 1
fi
WALL_BOOTSTRAP_TOKEN=synthetic-cli-only-bootstrap-token "$bin" serve \
  -data-dir "$scratch/data" -listen "127.0.0.1:$port" -base-url "$base" \
  -attachment-max-file-bytes 1048576 -attachment-max-total-bytes 1048576 >"$scratch/server.log" 2>&1 &
pid=$!
ready=false
for _ in $(seq 1 30); do
  kill -0 "$pid" || { cat "$scratch/server.log" >&2; exit 1; }
  if curl -fsS --max-time 2 "$base/healthz" 2>/dev/null | grep -qx ok; then ready=true; break; fi
  sleep .2
done
[ "$ready" = true ]
cookie="$scratch/cookies"
curl -fsS -o /dev/null -c "$cookie" -H "Origin: $base" \
  --data-urlencode 'username=fixture' --data-urlencode 'token=synthetic-cli-only-bootstrap-token' \
  --data-urlencode 'password=synthetic-cli-password-123' --data-urlencode 'confirm=synthetic-cli-password-123' "$base/bootstrap"
curl -fsS -b "$cookie" "$base/settings/account" >"$scratch/account.html"
csrf=$(sed -n 's/.*name="csrf" value="\([a-f0-9]*\)".*/\1/p' "$scratch/account.html"|head -1)
[ "${#csrf}" = 64 ]
curl -fsS -D "$scratch/card-headers" -o /dev/null -b "$cookie" -H "Origin: $base" \
  --data-urlencode "csrf=$csrf" --data-urlencode 'title=CLI fixture' \
  --data-urlencode 'body=Initial fixture' --data-urlencode 'status=inbox' "$base/cards"
card=$(sed -n 's|^[Ll]ocation: /cards/\([a-f0-9]*\).*|\1|p' "$scratch/card-headers" | tr -d '\r'|head -1)
[ "${#card}" = 32 ]
sleep 1.1
curl -fsS -b "$cookie" -H "Origin: $base" --data-urlencode "csrf=$csrf" \
  --data-urlencode 'name=CLI smoke fixture' --data-urlencode 'scope=card' \
  --data-urlencode "card_id=$card" --data-urlencode 'days=30' \
  --data-urlencode 'current=synthetic-cli-password-123' "$base/account/cli-tokens" >"$scratch/issued.html"
token=$(grep -Eo 'wall_cli_[0-9a-f]{64}' "$scratch/issued.html"|head -1)
[ "${#token}" = 73 ]
export XDG_CONFIG_HOME="$scratch/config"
# No token value in the command arguments, stdout or logs.
printf '%s\n' "$token" | "$bin" auth login --hostname "$base" --with-token >"$scratch/identity.json"
jq -e --arg id "$card" '.account=="fixture" and .scope==["post:append"] and .credential.card_id==$id' "$scratch/identity.json" >/dev/null
! grep -Eq "wall_cli_[0-9a-f]{64}" "$scratch/identity.json"
unset token
"$bin" auth status --hostname "$base" >"$scratch/status.json"
printf 'first file' >"$scratch/first.log"
printf 'second file' >"$scratch/second.log"
printf 'Owner CLI smoke proof' >"$scratch/body.md"
"$bin" post add --body-file "$scratch/body.md" \
  --event-id cli-smoke-one --attach "$scratch/first.log" --attach "$scratch/second.log" "$base/cards/$card" >"$scratch/post.json"
jq -e '.id>0 and (.attachments|length)==2 and .replayed==false' "$scratch/post.json" >/dev/null
"$bin" post add --hostname "$base" --body-file "$scratch/body.md" \
  --event-id cli-smoke-one --attach "$scratch/first.log" --attach "$scratch/second.log" "$card" >"$scratch/replay.json"
jq -e --argjson original "$(jq -r .id "$scratch/post.json")" '.id==$original and .replayed==true' "$scratch/replay.json" >/dev/null
first=$(jq -r '.attachments[0].url' "$scratch/post.json")
second=$(jq -r '.attachments[1].url' "$scratch/post.json")
[ "$(curl -fsS -b "$cookie" "$first")" = 'first file' ]
[ "$(curl -fsS -b "$cookie" "$second")" = 'second file' ]
curl -fsS -b "$cookie" "$base/cards/$card" >"$scratch/card.html"
grep -Fq 'via CLI' "$scratch/card.html"
if "$bin" attachment list "$base/cards/$card" >/dev/null 2>&1; then
  echo 'Append-only CLI could list attachments' >&2; exit 1
fi
"$bin" auth logout --hostname "$base"
if "$bin" auth status --hostname "$base" >/dev/null 2>&1; then
  echo 'CLI remained signed in after revocation' >&2; exit 1
fi
# Existing append credential must remain append-only after upgrade.
sleep 1.1
curl -fsS -b "$cookie" -H "Origin: $base" --data-urlencode "csrf=$csrf" \
  --data-urlencode 'name=CLI read smoke fixture' --data-urlencode 'scope=card' \
  --data-urlencode "card_id=$card" --data-urlencode 'days=30' --data-urlencode 'permission=read' \
  --data-urlencode 'current=synthetic-cli-password-123' "$base/account/cli-tokens" >"$scratch/read-issued.html"
token=$(grep -Eo 'wall_cli_[0-9a-f]{64}' "$scratch/read-issued.html"|head -1)
[ "${#token}" = 73 ]
printf '%s\n' "$token" | "$bin" auth login --hostname "$base" --with-token >"$scratch/read-identity.json"
unset token
jq -e '.scope==["attachment:read"]' "$scratch/read-identity.json" >/dev/null
"$bin" attachment list "$base/cards/$card" >"$scratch/list.json"
aid=$(jq -er --arg id "$(jq -r '.attachments[0].id' "$scratch/post.json")" '.evidence[]|select(.id==$id)|.id' "$scratch/list.json")
sum=$(sha256sum "$scratch/first.log"|cut -d ' ' -f1)
"$bin" attachment download --output "$scratch/download.log" --sha256 "$sum" "$base/cards/$card" "$aid" >"$scratch/download.json"
jq -e --arg id "$aid" --arg sum "$sum" '.attachment_id==$id and .sha256==$sum and .size_bytes==10' "$scratch/download.json" >/dev/null
cmp "$scratch/first.log" "$scratch/download.log"
if "$bin" attachment download --output "$scratch/download.log" "$base/cards/$card" "$aid" >/dev/null 2>&1; then
  echo 'CLI overwrote an existing destination' >&2; exit 1
fi
if "$bin" post add --body-file "$scratch/body.md" --event-id cli-read-denied "$base/cards/$card" >/dev/null 2>&1; then
  echo 'Read-only CLI appended a comment' >&2; exit 1
fi
"$bin" auth logout --hostname "$base"
echo 'PASS: compiled Wall CLI login, scoped multipart append/replay, attachment listing/download, read-only scope, exact digest, no overwrite, owner attribution, logout'
