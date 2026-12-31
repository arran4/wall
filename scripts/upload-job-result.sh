#!/bin/sh
# Usage: upload-job-result.sh https://wall.example private-grant.json body.txt [attachment ...]
# Prints a verified JSON receipt on success. Does not modify/delete results.
# The input JSON is the private response to wall_issue_job_upload.
set +x
set -eu
umask 077
fail() { printf '%s\n' "$*" >&2; exit 1; }
[ "$#" -ge 3 ] || fail 'Usage: upload-job-result.sh https://wall.example private-grant.json body.txt [attachment ...]'
expected_origin=$1; grant=$2; body=$3; shift 3
[ -r "$grant" ] && [ -f "$body" ] && [ -r "$body" ] || fail 'Missing readable grant or result; result retained.'
url=$(jq -er '.upload_url | strings' "$grant") || fail 'Invalid grant URL.'
id=$(jq -er '.id | strings' "$grant") || fail 'Invalid grant ID.'
job=$(jq -er '.job_id | strings' "$grant") || fail 'Invalid job ID.'
card=$(jq -er '.card_id | strings' "$grant") || fail 'Invalid card ID.'
created=$(jq -er '.created_ms | numbers | select(.>0 and floor==.)' "$grant") || fail 'Invalid creation date.'
expires=$(jq -er '.expires_ms | numbers | select(.>0 and floor==.)' "$grant") || fail 'Invalid expiry.'
# A credential copied from a grant may have been revoked or expired server-side.
# Reject local expiry conservatively at whole-second precision; server rechecks.
case "$created" in *[!0-9]*|'') fail 'Invalid creation date.';; esac
case "$expires" in *[!0-9]*|'') fail 'Invalid expiry.';; esac
[ "${#expires}" -le 13 ] && [ "${#created}" -le 13 ] && [ "$((expires-created))" -eq 172800000 ] || fail 'Invalid 48-hour expiry.'
now=$(date -u +%s) || fail 'UTC clock unavailable.'
[ "$now" -lt "$((expires / 1000))" ] || fail 'Job upload grant expired; results retained. Request a replacement if unsubmitted.'
endpoint=${url%%#*}; token=${url#*#}
case "$token" in wall_job_*) secret=${token#wall_job_};; *) fail 'Invalid job credential.';; esac
case "$secret" in *[!0-9a-f]*|'') fail 'Invalid job credential.';; esac
[ "${#secret}" -eq 64 ] || fail 'Invalid job credential.'
case "$id:$card" in *[!0-9a-f:]*|'') fail 'Invalid job/card ID.';; esac
[ "${#id}" -eq 32 ] && [ "${#card}" -eq 32 ] || fail 'Invalid job/card ID.'
origin=${endpoint%/api/v1/job-results/"$id"}
[ "$origin" = "$expected_origin" ] && [ "$endpoint" = "$origin/api/v1/job-results/$id" ] || fail 'Wrong result endpoint.'
case "$origin" in https://*) host=${origin#https://};; *) fail 'Result upload requires HTTPS.';; esac
case "$host" in ''|*[!a-zA-Z0-9.:-]*) fail 'Invalid result origin.';; esac
# Use curl multipart's quoted filename syntax. Reject special quote/control
# characters instead of passing an ambiguous form expression to curl.
form_path() {
	case "$1" in
		*'"'*|*\\*|*'
'*) fail 'Unsupported result filename; results retained.';;
	esac
	[ -f "$1" ] && [ -r "$1" ] || fail 'Missing readable result file; results retained.'
}
form_path "$body"
n=$#
# In POSIX sh the positional list can safely be rebuilt without eval.
set -- "$@" --form "body=<\"$body\""
i=0
while [ "$i" -lt "$n" ]; do
	file=$1; shift
	form_path "$file"
	set -- "$@" --form "files=@\"$file\""
	i=$((i+1))
done
# Feed the header on stdin so it is never in curl's argument list.
# Do not follow redirects; a mismatched endpoint must not receive secrets.
response=$(printf 'Authorization: Bearer %s\n' "$token" |
	curl -q --silent --show-error --fail --globoff --proto '=https' --max-time 300 --header @- --write-out '\n%{http_code}' "$@" --url "$endpoint") ||
	fail 'Upload rejected or interrupted; all result files retained. Retry while the same grant is valid.'
status=$(printf '%s\n' "$response" | tail -n 1)
case "$status" in 200|201) ;; *) fail 'Unexpected upload HTTP status; results retained.';; esac
receipt=$(printf '%s\n' "$response" | sed '$d')
# Verify identity, canonical origin, exact post and attachment count.
printf '%s' "$receipt" | jq -e --arg id "$id" --arg job "$job" --arg card "$origin/cards/$card" --argjson n "$n" '
	.id > 0 and (.id|floor)==.id and .grant_id==$id and .job_id==$job and .card_url==$card and
	.post_url==($card+"?after="+((.id-1)|tostring)+"#post-"+(.id|tostring)) and
	((.attachments//[])|length)==$n and (.replayed|type)=="boolean"
' >/dev/null || fail 'Missing matching Wall receipt; result files retained.'
printf '%s\n' "$receipt"
