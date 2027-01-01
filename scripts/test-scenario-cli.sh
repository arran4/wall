#!/bin/sh
# Real archive/CLI demo path; synthetic credentials are never printed or passed in argv.
set -eu
set +x
umask 077
bin=$(realpath "${1:?Wall binary required}")
scratch=$(mktemp -d)
pid=
trap 'if [ -n "$pid" ]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi; rm -rf -- "$scratch"' EXIT
"$bin" scenario list > "$scratch/list"
grep -qx demonstration "$scratch/list"
grep -qx minimal "$scratch/list"
while IFS= read -r name; do "$bin" scenario validate "$name"; done < "$scratch/list"
"$bin" scenario show demonstration | grep -q 'A product launch work queue.'
"$bin" scenario apply --data-dir "$scratch/applied" minimal >"$scratch/apply.log"
[ "$(stat -c '%a' "$scratch/applied/scenario-result.json")" = 600 ]
if "$bin" scenario apply --data-dir "$scratch/applied" minimal >/dev/null 2>&1; then echo 'unexpected existing-target apply'; exit 1; fi
if "$bin" scenario serve --listen 0.0.0.0:0 minimal >/dev/null 2>&1; then echo 'unexpected public listener'; exit 1; fi
WALL_DATA_DIR="$scratch/production-must-not-open" WALL_BASE_URL=https://example.test WALL_BOOTSTRAP_TOKEN=ignored-demo-fixture \
 "$bin" scenario serve --listen localhost:0 demonstration >"$scratch/server.log" 2>&1 &
pid=$!
for _ in $(seq 1 80); do
 kill -0 "$pid" || { cat "$scratch/server.log" >&2; exit 1; }
 grep -q '^Synthetic login and named card routes:' "$scratch/server.log" && break
 sleep .1
done
base=$(sed -n 's/^Wall scenario demonstration: //p' "$scratch/server.log")
manifest=$(sed -n 's/^Synthetic login and named card routes: //p' "$scratch/server.log")
[ -n "$base" ] && [ -f "$manifest" ] && [ "$(stat -c '%a' "$manifest")" = 600 ]
[ ! -e "$scratch/production-must-not-open" ]
curl -fsS --max-time 5 "$base/healthz" | grep -qx ok
jq -j .password "$manifest" > "$scratch/password"
username=$(jq -r .username "$manifest")
curl -fsS -o /dev/null -c "$scratch/cookies" -H "Origin: $base" --data-urlencode "username=$username" --data-urlencode "password@$scratch/password" "$base/login"
card=$(jq -r .cards.acceptance "$manifest")
curl -fsS -b "$scratch/cookies" "$base/cards/$card" > "$scratch/card.html"
grep -Fq 'Verify launch candidate on staging' "$scratch/card.html"
grep -Fq 'Staging smoke passed; awaiting final owner acceptance.' "$scratch/card.html"
! grep -Eq 'wall_[a-f0-9]{64}' "$scratch/server.log"
kill "$pid"; wait "$pid"; pid=
[ ! -e "$(dirname "$manifest")" ]
echo 'PASS: native scenario list/show/validate/apply/serve, real signed-in card and cleanup'
