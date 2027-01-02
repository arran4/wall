#!/bin/sh
# Native agent CLI proof against an isolated real Wall server.
set -eu
set +x
umask 077
bin=$(realpath "${1:?usage: test-agent-cli.sh WALL_BINARY}")
port=${WALL_AGENT_CLI_TEST_PORT:-18092}
base="http://127.0.0.1:$port"
scratch=$(mktemp -d)
pid=
trap 'if [ -n "$pid" ]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi; rm -rf -- "$scratch"' EXIT
if curl -sS --max-time 1 "$base/healthz" >/dev/null 2>&1; then echo "Agent CLI smoke port occupied" >&2; exit 1; fi
WALL_BOOTSTRAP_TOKEN=synthetic-agent-cli-bootstrap "$bin" serve -data-dir "$scratch/data" -listen "127.0.0.1:$port" -base-url "$base" >"$scratch/server.log" 2>&1 &
pid=$!
ready=false
for _ in $(seq 1 30); do
  kill -0 "$pid" || { cat "$scratch/server.log" >&2; exit 1; }
  if curl -fsS --max-time 2 "$base/healthz" 2>/dev/null | grep -qx ok; then ready=true; break; fi
  sleep .2
done
[ "$ready" = true ]
cookie="$scratch/cookies"
curl -fsS -o /dev/null -c "$cookie" -H "Origin: $base" --data-urlencode 'username=agent-fixture' \
  --data-urlencode 'token=synthetic-agent-cli-bootstrap' --data-urlencode 'password=synthetic-cli-password-123' \
  --data-urlencode 'confirm=synthetic-cli-password-123' "$base/bootstrap"
curl -fsS -b "$cookie" "$base/settings/account" >"$scratch/account.html"
csrf=$(sed -n 's/.*name="csrf" value="\([a-f0-9]*\)".*/\1/p' "$scratch/account.html"|head -1)
[ "${#csrf}" = 64 ]
curl -fsS -D "$scratch/card-headers" -o /dev/null -b "$cookie" -H "Origin: $base" \
 --data-urlencode "csrf=$csrf" --data-urlencode 'title=Agent CLI fixture' --data-urlencode 'body=Owner initial' \
 --data-urlencode 'status=inbox' --data-urlencode 'tags=project:agent-cli-smoke' "$base/cards"
card=$(sed -n 's|^[Ll]ocation: /cards/\([a-f0-9]*\).*|\1|p' "$scratch/card-headers" |tr -d '\r'|head -1)
[ "${#card}" = 32 ]
curl -fsS -b "$cookie" -H "Origin: $base" --data-urlencode "csrf=$csrf" --data-urlencode 'name=CLI writer' \
 --data-urlencode 'tags=project:agent-cli-smoke' --data-urlencode 'permission=write' "$base/agents" >"$scratch/agent.html"
direct=$(grep -Eo 'wall_[0-9a-f]{64}' "$scratch/agent.html"|head -1)
[ "${#direct}" = 69 ]
printf 'Authorization: Bearer %s\n' "$direct" >"$scratch/auth-header"
unset direct
mcp() { curl -fsS -H @"$scratch/auth-header" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -H 'MCP-Protocol-Version: 2025-06-18' --data-binary "@$1" "$base/mcp"; }
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"native-cli-smoke","version":"1"}}}' >"$scratch/init.json"
mcp "$scratch/init.json" >"$scratch/init-result.json"
jq -e '.result.protocolVersion' "$scratch/init-result.json" >/dev/null
jq -n --arg card "$card" '{jsonrpc:"2.0",id:2,method:"tools/call",params:{name:"wall_issue_agent_cli_token",arguments:{card_id:$card,lifetime_minutes:5}}}' >"$scratch/mint.json"
mcp "$scratch/mint.json" >"$scratch/grant.json"
jq -e --arg card "$card" '.result.structuredContent | .card_id==$card and .scope=="post:append" and (.expires_ms-.issued_ms)==300000' "$scratch/grant.json" >/dev/null
export XDG_CONFIG_HOME="$scratch/config"
jq -er '.result.structuredContent.token' "$scratch/grant.json" | "$bin" agent auth login --hostname "$base" --with-token >"$scratch/id.json"
agent=$(jq -er '.agent_id' "$scratch/id.json")
jq -e --arg agent "$agent" --arg card "$card" '.agent_id==$agent and .credential.sub==$agent and .credential.card_id==$card and .credential.scope=="post:append"' "$scratch/id.json" >/dev/null
! grep -Fq 'wall_agent_cli_' "$scratch/id.json"
# Owner CLI cannot select the agent profile.
if "$bin" auth status --hostname "$base" >"$scratch/bad" 2>&1; then echo "Agent profile accepted as owner" >&2;exit 1; fi
"$bin" agent auth status --hostname "$base" --agent-id "$agent" --card "$card" >"$scratch/status.json"
printf 'Agent CLI proof' >"$scratch/body"
printf 'native agent attachment' >"$scratch/proof.log"
"$bin" agent post add --body-file "$scratch/body" --attach "$scratch/proof.log" --event-id agent-smoke-1 "$base/cards/$card" >"$scratch/post.json"
jq -e '.id>0 and (.attachments|length)==1 and .replayed==false' "$scratch/post.json" >/dev/null
"$bin" agent post add --hostname "$base" --body-file "$scratch/body" --attach "$scratch/proof.log" --event-id agent-smoke-1 "$card" >"$scratch/replay.json"
jq -e --argjson id "$(jq -r .id "$scratch/post.json")" '.id==$id and .replayed==true' "$scratch/replay.json" >/dev/null
[ "$(curl -fsS -b "$cookie" "$(jq -r '.attachments[0].url' "$scratch/post.json")")" = 'native agent attachment' ]
curl -fsS -b "$cookie" "$base/cards/$card" >"$scratch/card.html"
grep -Fq 'via signed agent CLI' "$scratch/card.html"
# Owner status remained unchanged and agent identity is independently visible via MCP.
jq -n --arg card "$card" '{jsonrpc:"2.0",id:3,method:"tools/call",params:{name:"wall_get_card",arguments:{id:$card}}}' >"$scratch/get.json"
mcp "$scratch/get.json" >"$scratch/get-result.json"
jq -e --arg agent "$agent" --argjson post "$(jq -r .id "$scratch/post.json")" '.result.structuredContent | .card.status=="inbox" and ([.posts[]|select(.id==$post and .actor==$agent and .agent_cli_grant_id!=null)]|length)==1' "$scratch/get-result.json" >/dev/null
# Keep valid owner and agent profiles registered while running a one-job grant.
sleep 1.1
curl -fsS -b "$cookie" -H "Origin: $base" --data-urlencode "csrf=$csrf" \
 --data-urlencode 'name=Job isolation owner smoke' --data-urlencode 'scope=card' \
 --data-urlencode "card_id=$card" --data-urlencode 'days=30' \
 --data-urlencode 'current=synthetic-cli-password-123' "$base/account/cli-tokens" >"$scratch/owner-issued.html"
grep -Eo 'wall_cli_[0-9a-f]{64}' "$scratch/owner-issued.html"|head -1 | "$bin" auth login --hostname "$base" --with-token >"$scratch/owner-id.json"
find "$XDG_CONFIG_HOME/wall" -type f -exec sha256sum {} + | sort >"$scratch/profiles-before"
# Create an agent-owned card explicitly awaiting owner work, then issue the
# optional exact-revision return grant via the real MCP endpoint.
jq -n '{jsonrpc:"2.0",id:4,method:"tools/call",params:{name:"wall_upsert_card",arguments:{title:"Job result fixture",namespace:"project:agent-cli-smoke",external_id:"job-result-fixture",tags:["project:agent-cli-smoke"],initial_post:"Run the fixture",initial_kind:"action",next_actor:"owner"}}}' >"$scratch/job-card-request.json"
mcp "$scratch/job-card-request.json" >"$scratch/job-card-result.json"
jobcard=$(jq -er '.result.structuredContent.id' "$scratch/job-card-result.json")
revision=$(jq -er '.result.structuredContent.revision' "$scratch/job-card-result.json")
jq -n --arg card "$jobcard" --argjson revision "$revision" '{jsonrpc:"2.0",id:5,method:"tools/call",params:{name:"wall_issue_job_upload",arguments:{card_id:$card,job_id:"compiled-test",return_revision:$revision}}}' >"$scratch/job-mint.json"
mcp "$scratch/job-mint.json" | jq -e '.result.structuredContent' >"$scratch/job-grant.json"
jq -e --arg card "$jobcard" --argjson revision "$revision" '.card_id==$card and .return_revision==$revision' "$scratch/job-grant.json" >/dev/null
job_submit() { "$bin" job submit --hostname "$base" --grant-file "$scratch/job-grant.json" --body-file "$scratch/body" --attach "$scratch/proof.log" "$jobcard"; }
# A tampered copy with the same actual token must not alter the configured route.
jq '.return_revision=0' "$scratch/job-grant.json" >"$scratch/job-tampered.json"
if "$bin" job submit --hostname "$base" --grant-file "$scratch/job-tampered.json" --body-file "$scratch/body" "$jobcard" >"$scratch/tampered-result" 2>&1; then echo 'job allowed modified metadata' >&2;exit 1;fi
grep -Fq 'wrong_job_grant' "$scratch/tampered-result"
job_submit >"$scratch/job-receipt.json"
jq -e --arg agent "$agent" '.disposition=="returned" and .issuer_id==$agent and .replayed==false and (.attachments|length)==1' "$scratch/job-receipt.json" >/dev/null
"$bin" job submit --hostname "$base" --grant-file - --body-file "$scratch/body" --attach "$scratch/proof.log" "$jobcard" <"$scratch/job-grant.json" >"$scratch/job-replay.json"
jq -e --argjson post "$(jq -r .id "$scratch/job-receipt.json")" '.id==$post and .disposition=="returned" and .replayed==true' "$scratch/job-replay.json" >/dev/null
# Only the binary and private one-job grant are necessary, even with no
# configuration directory at all; verify there is no implicit profile setup.
XDG_CONFIG_HOME="$scratch/no-login" "$bin" job submit --hostname "$base" --grant-file "$scratch/job-grant.json" --body-file "$scratch/body" --attach "$scratch/proof.log" "$jobcard" >"$scratch/job-no-login.json"
jq -e --argjson post "$(jq -r .id "$scratch/job-receipt.json")" '.id==$post and .replayed==true' "$scratch/job-no-login.json" >/dev/null
[ ! -e "$scratch/no-login" ]
if "$bin" job submit --hostname "$base" --grant-file "$scratch/job-grant.json" --body-file "$scratch/body" "$card" >"$scratch/job-wrong-card" 2>&1; then echo 'job allowed wrong card' >&2;exit 1;fi
if "$bin" job submit --hostname "$base" --grant-file "$scratch/job-grant.json" --attach "$scratch/job-grant.json" "$jobcard" >"$scratch/job-secret-file" 2>&1; then echo 'job allowed raw grant as attachment' >&2;exit 1;fi
if "$bin" job submit --hostname "$base" --grant-file "$scratch/job-grant.json" --body-file "$scratch/body" "$jobcard" >"$scratch/job-changed" 2>&1; then echo 'job allowed different replay' >&2;exit 1;fi
chmod 644 "$scratch/job-grant.json"
if job_submit >"$scratch/job-permissions" 2>&1; then echo 'job read insecure grant file' >&2;exit 1;fi
chmod 600 "$scratch/job-grant.json"
find "$XDG_CONFIG_HOME/wall" -type f -exec sha256sum {} + | sort >"$scratch/profiles-after"
cmp "$scratch/profiles-before" "$scratch/profiles-after"
"$bin" auth status --hostname "$base" >"$scratch/owner-after.json"
"$bin" agent auth status --hostname "$base" --card "$card" >"$scratch/agent-after.json"
! grep -Eq 'wall_job_[a-f0-9]{64}' "$scratch/job-receipt.json" "$scratch/job-replay.json" "$scratch/job-wrong-card" "$scratch/job-secret-file" "$scratch/job-changed" "$scratch/job-permissions" "$scratch/server.log"
[ "$(curl -fsS -b "$cookie" "$(jq -r '.attachments[0].url' "$scratch/job-receipt.json")")" = 'native agent attachment' ]
"$bin" auth logout --hostname "$base"
echo 'PASS: native ephemeral job grant, protected file/stdin, exact replay, guarded return, no saved profile changes, no credential leakage'
# Local expiry blocks before sending; then restore exact record for a confirmed revoke.
profile=$(find "$XDG_CONFIG_HOME/wall" -name 'agent-credential-*.json' -type f)
test -n "$profile"; cp "$profile" "$scratch/original-profile"
jq '.expires_ms=1' "$profile" >"$scratch/expired"
cat "$scratch/expired" >"$profile"
if "$bin" agent auth status --hostname "$base" >"$scratch/expired-result" 2>&1; then echo 'expired profile accepted' >&2; exit 1; fi
grep -Fq 'expired' "$scratch/expired-result"
cat "$scratch/original-profile" >"$profile"
"$bin" agent auth logout --hostname "$base" --agent-id "$agent" --card "$card"
if "$bin" agent auth status --hostname "$base" >/dev/null 2>&1; then echo 'agent still logged in' >&2;exit 1;fi
echo 'PASS: native signed agent CLI real MCP mint, exact scoped profile and append, attachment bytes, replay, attribution, local expiry and revoke'
