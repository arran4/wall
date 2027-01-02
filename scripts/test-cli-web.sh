#!/bin/sh
# Exercise a compiled Wall archive/binary with an isolated server, synthetic
# owner, separate scoped token, and actual generated CLI commands.
set -eu
set +x
umask 077
bin=$(realpath "${1:?usage: test-cli-web.sh WALL_BINARY}")
port=${WALL_CLI_TEST_PORT:-18090}
base="http://127.0.0.1:$port"
scratch=$(mktemp -d)
pid=
cli_pid=
trap 'if [ -n "$cli_pid" ]; then kill "$cli_pid" 2>/dev/null || true; fi; if [ -n "$pid" ]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi; rm -rf -- "$scratch"' EXIT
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
export XDG_CONFIG_HOME="$scratch/config"
"$bin" auth login --hostname "$base" --web --no-browser --card "$base/cards/$card" --permission append --duration 1h --device-name "CLI web smoke" >"$scratch/identity.json" 2>"$scratch/device.log" &
cli_pid=$!
for _ in $(seq 1 40); do
  code=$(sed -n 's/.*enter code \([a-f0-9]*\)\..*/\1/p' "$scratch/device.log"|head -1)
  [ "${#code}" = 12 ] && break
  sleep .2
done
[ "${#code}" = 12 ]
curl -fsS -b "$cookie" "$base/cli-login" >"$scratch/consent.html"
grep -q 'Authorize Wall CLI' "$scratch/consent.html"
curl -fsS -b "$cookie" -H "Origin: $base" --data-urlencode "csrf=$csrf" --data-urlencode "code=$code" --data-urlencode 'decision=lookup' "$base/cli-login" >"$scratch/review.html"
grep -q 'Step 2 of 2' "$scratch/review.html"
grep -q 'CLI web smoke' "$scratch/review.html"
grep -q '1 hour (short)' "$scratch/review.html"

curl -fsS -b "$cookie" -H "Origin: $base" --data-urlencode "csrf=$csrf" \
 --data-urlencode "code=$code" --data-urlencode 'name=CLI web smoke' \
 --data-urlencode 'scope=card' --data-urlencode "card_id=$card" --data-urlencode 'lifetime_minutes=60' \
 --data-urlencode 'permission=append' --data-urlencode 'decision=approve' "$base/cli-login" >"$scratch/complete.html"
grep -q 'CLI decision recorded' "$scratch/complete.html"
wait "$cli_pid"
cli_pid=
jq -e --arg id "$card" '.account=="fixture" and .scope==["post:append"] and .credential.card_id==$id' "$scratch/identity.json" >/dev/null
! grep -Eq "wall_cli_[0-9a-f]{64}" "$scratch/identity.json" "$scratch/device.log" "$scratch/complete.html" "$scratch/server.log"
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
"$bin" auth logout --hostname "$base"
if "$bin" auth status --hostname "$base" >/dev/null 2>&1; then
  echo 'CLI remained signed in after revocation' >&2; exit 1
fi
echo 'PASS: compiled Wall browser-mediated CLI login, scoped multipart append/replay, attachment bytes, owner attribution, logout'
