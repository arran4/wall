#!/bin/sh
# Deterministic shell transport tests; no network, real jq and script entrypoint.
# The Go tests separately exercise the actual MCP/HTTP/multipart server.
set -eu
umask 077
root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
mkdir "$tmp/bin"
export JOB_TEST_MARKER="$tmp/curl-called"
export JOB_TEST_TOKEN="wall_job_$(printf '%064d' 0)"
export JOB_TEST_ID="$(printf '%032d' 1)"
export JOB_TEST_CARD="$(printf '%032d' 2)"
export JOB_TEST_ORIGIN=https://wall.example.test
export JOB_TEST_NOW=2000000000
export JOB_TEST_CASE=success
cat > "$tmp/bin/date" <<'EOF'
#!/bin/sh
[ "$*" = '-u +%s' ] || exit 90
printf '%s\n' "$JOB_TEST_NOW"
EOF
cat > "$tmp/bin/curl" <<'EOF'
#!/bin/sh
set -eu
[ "$1" = -q ]
: > "$JOB_TEST_MARKER"
IFS= read -r header
[ "$header" = "Authorization: Bearer $JOB_TEST_TOKEN" ]
count=0
seen_url=false
seen_body=false
while [ "$#" -gt 0 ]; do
	case "$1" in
		*"$JOB_TEST_TOKEN"*|--location|-L|--location-trusted) exit 91;;
		--url) shift; [ "$1" = "$JOB_TEST_ORIGIN/api/v1/job-results/$JOB_TEST_ID" ]; seen_url=true;;
		--form) shift; case "$1" in body=\<*) seen_body=true;; files=@*) count=$((count+1));; *) exit 92;; esac;;
	esac
	shift
done
[ "$seen_url" = true ] && [ "$seen_body" = true ] && [ "$count" -eq 1 ]
case "$JOB_TEST_CASE" in
	failure) exit 22;;
	redirect) status=302;;
	replay) status=200;;
	*) status=201;;
esac
job=test-job
[ "$JOB_TEST_CASE" != wrong ] || job=wrong
replayed=false
[ "$JOB_TEST_CASE" != replay ] || replayed=true
printf '{"id":9,"grant_id":"%s","job_id":"%s","card_url":"%s/cards/%s","post_url":"%s/cards/%s?after=8#post-9","attachments":[{"id":"fixture"}],"replayed":%s}\n%s' "$JOB_TEST_ID" "$job" "$JOB_TEST_ORIGIN" "$JOB_TEST_CARD" "$JOB_TEST_ORIGIN" "$JOB_TEST_CARD" "$replayed" "$status"
EOF
chmod +x "$tmp/bin/date" "$tmp/bin/curl"
export PATH="$tmp/bin:$PATH"
printf 'body\n' > "$tmp/result.txt"
printf 'proof bytes\n' > "$tmp/proof log.txt"
grant() {
	jq -n --arg id "$JOB_TEST_ID" --arg card "$JOB_TEST_CARD" --arg endpoint "$1/api/v1/job-results/$JOB_TEST_ID#$JOB_TEST_TOKEN" --argjson expiry "$2" '{id:$id,card_id:$card,job_id:"test-job",created_ms:($expiry-172800000),expires_ms:$expiry,upload_url:$endpoint}' > "$tmp/grant.json"
}
run() { "$root/scripts/upload-job-result.sh" "$JOB_TEST_ORIGIN" "$tmp/grant.json" "$tmp/result.txt" "$tmp/proof log.txt"; }
assert_rejected() {
	if run > "$tmp/out" 2> "$tmp/error"; then printf 'unexpected success\n' >&2; exit 1; fi
	[ "$(cat "$tmp/result.txt")" = body ] && [ "$(cat "$tmp/proof log.txt")" = 'proof bytes' ]
	! grep -Fq "$JOB_TEST_TOKEN" "$tmp/out" "$tmp/error"
}
grant "$JOB_TEST_ORIGIN" 2000000100000
run | jq -e '.id==9 and .replayed==false' >/dev/null
[ -f "$JOB_TEST_MARKER" ]
JOB_TEST_CASE=replay; export JOB_TEST_CASE
run | jq -e '.id==9 and .replayed==true' >/dev/null
for JOB_TEST_CASE in failure wrong redirect; do
	export JOB_TEST_CASE
	assert_rejected
done
JOB_TEST_CASE=success; export JOB_TEST_CASE
rm -f "$JOB_TEST_MARKER"
grant "$JOB_TEST_ORIGIN" 2000000000000
assert_rejected
[ ! -e "$JOB_TEST_MARKER" ]
grant https://different.example 2000000100000
assert_rejected
[ ! -e "$JOB_TEST_MARKER" ]
printf 'Job upload shell fixture passed.\n'
