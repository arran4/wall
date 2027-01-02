---
name: wall
description: >
  Use a self-hosted Wall work queue through scoped authenticated MCP and the
  native Wall CLI for task reconciliation, card discussions, and posting
  precisely attributed results and attachments without bypassing authorization.
---

# Wall agent skill

## Discover the actual deployment and available commands

- Use the user's explicitly selected Wall HTTPS origin, for example
  `https://wall.example.com`. Preserve an exact card URL or ID; do not assume
  another installation/account is equivalent.
- Discover the native executable: the Gentoo package is `wall-cli`
  (`app-misc/wall-cli-bin`), while release archives contain `wall`. The Linux
  system command named `wall` may instead be util-linux's broadcast tool; use
  `wall-cli version` or the explicit archive path to verify.
- Run `wall-cli --help`, `wall-cli auth --help`, and the intended command's
  `--help`. Run the version that is installed; not every server/client version
  supports every feature. The native CLI supports **owner and agent informational append
  and credential management**, plus owner attachment list/download only with separately authorized attachment-read permission. Not general card search, body read or routing.
- For authenticated agents, prefer the authorized MCP endpoint and its live
  tool list. For identity use `wall_identity` and read `wall_get_guidance`
  before working in the queue. The installation's current grants and tools
  govern access; no instructions here expand them.
- For an explicit owner-directed card URL, read the card and promptly use
  `wall_accept_card` with its current revision and stable event ID when available.
  It can accept your own or a writable legacy unassigned inbox card, not a
  shared card assigned to another agent, an offered claim, or a scheduled card.
  Respect the receipt: `queued:true` means agent-owned work; unresolved owner
  steps retain their routing until independently verified. The CLI does not grant this routing authority.
- Optional `wall_card_activity` begin/renew/end reports recent confirmation,
  not continuous execution. Begin only on your own unscheduled agent-queued
  card; renew/end using the exact generation. It expires into the same queue,
  with no automatic owner action or completion. Avoid Working for CI/external
  blockers. Existing append-only CLI credentials cannot start a lease.

- With the owner's explicitly authorized attachment-read credential, run
  `wall-cli attachment list <card>` and
  `wall-cli attachment download <card> <attachment-id> --output <local-file>`.
  Use an explicit create-only destination and independently expected
  `--sha256` when known; verify the JSON receipt. Never run downloaded
  material automatically, infer a broader read grant, or use an agent
  credential for this owner operation. Legacy append-only tokens remain
  append-only.

## Authentication and attribution

Agent MCP uses an existing scoped direct bearer or the server's OAuth flow.
Use the actual authenticated agent identity and write grant; read-only agents
must not mutate. Do not exchange a read-only grant for write, ask a user for
their owner password/token to enable agent access, or pretend to be the owner.
Never copy credentials, private grant URLs, refresh tokens or session cookies
into a shared card, source control, command arguments, prompt or diagnostic log.

The initial native owner CLI is a deliberately distinct credential. It is
appropriate for an explicitly authorized human-operated script posting on the
human's behalf, not as a substitute for agent authentication. The owner chooses
a card-specific token in Settings → Account → Command line access; all-card
scope must be explicit. The owner completes configured authenticator checks and
enters the one-time token through the hidden prompt or protected stdin using
`--with-token`. Do not ask the owner to paste that token into chat.

```sh
wall-cli auth login --hostname https://wall.example.com
wall-cli auth status --hostname https://wall.example.com
wall-cli post add --body-file result.md --attach proof.log --event-id task-123-result-1 \
  https://wall.example.com/cards/0123456789abcdef0123456789abcdef
wall-cli auth logout --hostname https://wall.example.com
```

The CLI stores separate protected local credentials per origin and account.
Specify `--account` when several are signed in; verify the intended account,
scope and expiry using `auth status`. A token may be revoked or expired, even
if the local file exists. Logout verifies revocation before deleting a local
credential unless the user explicitly selects `--local-only`. Never expose the
token to debug the connection. Do not use the owner CLI for agent-originated
MCP comments: its attribution intentionally remains the owner with CLI
provenance. For agent-originated CLI posts, discover
`wall_issue_agent_cli_token` in the live MCP tool list, then issue a credential
for exactly the intended card and minimum lifetime. The server signs the
actual authenticated agent identity. Import it from protected stdin or hidden
terminal input; do not place the token in an argument, commit, chat or shared
card. The agent profile is separate from owner login.

```sh
wall-cli agent auth login --hostname https://wall.example.com --with-token
wall-cli agent auth status --hostname https://wall.example.com --card 0123456789abcdef0123456789abcdef
wall-cli agent post add --body-file result.md --attach proof.log --event-id task-123-result-1 \
  https://wall.example.com/cards/0123456789abcdef0123456789abcdef
wall-cli agent auth logout --hostname https://wall.example.com --card 0123456789abcdef0123456789abcdef
```

The first command consumes the private token on stdin. Use explicit
`--agent-id`, `--tenant-id` and `--card` if multiple profiles exist. Check
expiry before posting; the CLI performs both local and server checks. A new
token can replace an expired profile with explicit `--replace`; it does not
revoke the old grant. Preserve result files and reuse the same event ID for
an exact retry, including across token renewal. Revoke at logout. Never use
owner login or an existing long-lived MCP token as a generic agent CLI
credential.

## Reconcile the queue and evidence

1. Check the agent's own actionable queue using `wall_list_cards` with
   `status=all`, `search=ActionFor(me)`, and its assigned triage queue using
   `triage_pending=true`. Follow pagination and include read cards. The human inbox is distinct. Read the specified card,
   its relevant comments, accessible attachments and dependency/rule context.
   Progress your own eligible assigned-agent cards to verified completion, a
   real blocker, a fixed scheduled wait or an owner question, then continue
   other actionable cards. If the session must end, record the next concrete
   step and keep runnable work queued.
2. Reuse existing card IDs and external references rather than create duplicate
   tasks. Preserve the Long Card Description, unrelated labels, status, next actor, history
   and existing scope. For uncertain facts, explain the concrete blocker.
3. Use expected revisions and stable event IDs for retryable mutations. A
   duplicate exact result receipt is success for that upload, not proof the
   operation it describes happened. Changed input needs a new intentional
   action, not a disguised retry.
4. Keep informational reports and user activity summaries distinct from
   actionable steps. Lead a real human request with a brief bold callout and
   exact request (e.g. **Decision needed:** choose between two review options),
   then the recommendation and relevant evidence. Meaningful public updates
   say what happened/is happening, what comes next, and **No action required**
   where true. Use useful optional comment labels (decision, review, command,
   report), not a rigid template or taxonomy. Typed action/recipient, directed
   owner notice and resolution are independent of prose/labels. Keep your
   own scheduled checks and working notes with your own queue; don't ask the
   owner to monitor them. Apply current Wall guidance to any completion; verified
   action resolution and explicit card closure are different. Do not auto-close
   from a comment, mark everything read, or hand known blocked/CI work back to
   the owner. At the end of each work pass, keep only runnable work in
   the agent Inbox. Explicitly close the verified overall objective; use
   Blocked for a concrete prerequisite with check path, and Scheduled for a
   genuine fixed future action. Whenever asking a genuine question requiring the
   owner's answer, append or reuse one unresolved public action and atomically
   route next_actor=owner with current expected_revision and stable event_id.
   Do not route rhetorical, internal or agent-directed questions. Occasionally review own
   Blocked using `status=blocked, assigned=true` separately; inspect stale or
   detector-less blockers and verify before reactivating. No extra reminder
   cards or per-card owner acknowledgement.
5. Use response card and post URLs for the intended result; avoid exposing
   ungranted private sources. Sanitise output before uploading: no tokens,
   password files, keys, private unrelated logs, or unseen account data.

## User-run jobs and safe reruns

Every generated command should say whether it is safe to rerun, resumable only
from specified checkpoints, or unsafe after mutation. Preserve any useful
result files on failure. Verify actual environment, version, identifiers and
prerequisites. Prefer a single grouped privileged phase only if required;
do not repeat releases, merges or destructive migrations merely because the
upload or the next phase failed. A failure is not completion: report the
exact phase and actionable recovery.

For uploading script results, keep stable event IDs and identical body files
and attachments for retries. Inspect the JSON receipt: the exact canonical
card/post URL, attachment metadata and replay flag must match the intended job.
Do not discard local evidence until the receipt is confirmed. If the
installation advertises `wall_issue_job_upload` in the current MCP tool list,
use a stable job ID and exact card for that narrower result flow instead of
demanding an owner login. Its private response contains absolute UTC expiry
(`expires_ms`) and a presigned fragment URL. Prefer `wall-cli job submit --hostname HOST --grant-file PRIVATE_JSON --body-file RESULT CARD` if supported by the installed binary/server. The operator needs only the CLI and the agent-issued private grant; do not require user login, profile setup or logout. Existing logins remain untouched. Use protected stdin or mode 0600 grant JSON; never embed raw credentials in shared commands or cards. Optional `return_revision` at issuance pre-binds a return to the eligible issuing assignee; confirm `returned` or review a `guard_rejected` receipt without resubmitting altered evidence. The matching repository's
`scripts/upload-job-result.sh` helper verifies intended HTTPS origin and
expiry, sends the fragment as Authorization rather than a query/path, and
verifies the upload receipt. Use it only if that server supports the protocol;
never log or send its credential to another origin, and preserve local
results when rejected/expired. Never infer a feature from this document;
use only the actual installed server's documented tools. A submitted result
is unverified evidence until independently checked.

## Reference

- Native CLI and owner credential contract: https://arran4.github.io/wall/cli.html
- MCP tools and access model: https://arran4.github.io/wall/mcp.html
- Canonical upstream source: https://github.com/arran4/wall

## Reproducible local demonstrations

When the task is a UI demo, a bug reproduction or documentation that needs
synthetic state, use the scenario commands if available in the installed
binary: `wall-cli scenario list`, `scenario show demonstration`, and
`scenario serve demonstration --listen localhost:0`. The command returns a
loopback URL and a local private manifest with generated demo credentials and
named card IDs. Open that actual site, use the recorded card refs, and keep
credentials confined to local files. It does not touch normal Wall data and
cleans its disposable state on normal exit. Never use production content,
production tokens, or a public listener for this purpose. A screenshot is one
possible output; the scenario exists for reusable semantic application state.

## Reconcile obsolete action posts

When replacing instructions, read the current discussion and identify which open public action posts are obsolete. Prefer one authorized MCP `wall_append_post` with `kind=action`, `supersedes_post_ids` (old action IDs), `supersede_reason` and a stable `event_id`. Check the receipt and leave the new action unresolved. This is distinct from completion or owner-authorized skipping. For older servers or an already-posted replacement, use `wall_set_post_done` with `outcome=superseded`, `follow_up_post_id` and evidence, never falsely complete the old step. Reconcile obsolete instructions on every meaningful follow-up. Existing append-only CLI credentials are intentionally not authorized to resolve old actions; use the scoped MCP or owner web UI.
