# Owner command-line access

The owner CLI credential is separate from the owner's browser session and
from agent MCP authorization. Choose append-only (the default), attachment-read-only, or both. Each operation is restricted to a selected card, or to all owned cards only when that wider scope is deliberately chosen. Existing credentials remain append-only; issue a new credential to permit attachment downloads. It
cannot close, route, schedule, edit or delete cards, change read state, manage
agents, or call MCP.

In **Settings → Account → Command line access**, choose a device name, card
scope, permissions and expiry. Confirm with your current password and authenticator or
recovery code if configured. Copy the token from the one-time display into the hidden CLI sign-in prompt. Never pass it on a command line,
in a URL, or in an agent prompt. Use the revoke button if a token is no longer
needed. Revocation is immediate, retains the existing post provenance, and
does not affect browser sessions or agent grants.

## HTTPS client protocol

These endpoints use a distinct `Authorization: Bearer` credential and
return JSON (except the binary download). Browser cookies, agent tokens and foreign browser Origin
headers are not accepted. The token selects its own installation tenant; it
cannot authenticate a different tenant or the regular MCP endpoint. No
token or password is accepted in a query parameter. The only HTTP exception
should be an isolated loopback development installation.

- `GET /api/v1/cli/identity`: verified account, installation origin, tenant,
  current credential's card scope, expiry and supported operations. Never
  returns the secret.
- `POST /api/v1/cli/revoke`: revoke the currently presented credential.
- `POST /api/v1/cli/cards/{id}/posts`: multipart/form-data with one
  `event_id` (required, stable on retry, max 160 characters), optional
  `body` Markdown, and repeatable `files` parts. At least a nonempty body
  or a file is required. Only these fields are accepted. The normal post
  limits and direct attachment quota apply, including the 512 MiB
  aggregate direct cap. The response includes the post ID, canonical card
  and post URLs, attachment metadata and replay flag.

- `GET /api/v1/cli/cards/{id}/attachments`: paginated attachment metadata,
  `search`, `limit` and `offset` optional. Requires `attachment:read`.
- `GET /api/v1/cli/cards/{id}/attachments/{attachment}`: full inert binary
  attachment, exact content length and `X-Wall-Content-SHA256`. No redirects
  or partial downloads. Both card and attachment are checked in the same
  authorized snapshot, including existing legacy images.

New append returns 201; an exact event retry on the same card returns 200,
even when the credential was renewed. Changed input with the same event ID
returns 409 and does not append another comment. Invalid or revoked token
returns 401, out-of-scope card 403, unavailable card 404, malformed requests
400 (or 413 if too large). The comment is attributed to the real owner, not
an agent. A separate database receipt records immutable CLI origin and the
credential ID used at creation; the browser displays "via CLI". A repeat
does not change that provenance. Attachments and receipts commit with the
comment. No reply can automatically close or reroute the card.

Browser-mediated sign-in uses a one-time ten-minute device challenge. Interactive CLI login asks for the card, capability and lifetime; scripts can specify these with flags. The CLI prints a short verification code and opens the Wall origin. Step 1 in the browser looks up that code in your authenticated session. Step 2 shows the terminal's requested grant and lets you edit the device name or narrow the card, capability and lifetime before approval. Wider access requires a new terminal request. Older clients that send no request details must explicitly choose every field in Step 2. The browser never receives the private CLI verifier or bearer token.

- **Short:** 15 minutes, 1, 4 or 12 hours. A single-card grant requires a valid signed-in session, without repeating the password.
- **Mid:** 24 hours, 7 or 30 days. Fresh password and configured MFA/recovery factor required.
- **Long:** 90 or 365 days. Same fresh confirmation; no permanent credentials are issued by this flow.
- All-card access always requires fresh confirmation, even for a short lifetime. It means only the selected existing capabilities across owned cards, not full user access. Attachment read is not general card reading; append does not authorize editing, deleting, routing or writing other card fields. Agent access is a separate principal and cannot be issued through this owner flow.

The credential is issued only on the first successful exchange with the private CLI verifier. Ctrl-C cancels a pending challenge. If a network failure occurs after approval and the terminal cannot confirm receipt, check Account → Command line access and revoke unwanted tokens before retrying.

## Commands

The downloaded archive executable is `wall`. The Gentoo package installs the
same binary as `wall-cli`, avoiding the unrelated util-linux `wall` broadcast
command. The examples below use the installed package name; substitute
`./wall` if running the extracted archive directly. Sign in
once per origin/account; each file is stored atomically in a mode-0700
`$XDG_CONFIG_HOME/wall` directory (default `~/.config/wall`) with mode 0600.
No token belongs in command arguments. An explicit `--with-token` accepts
protected stdin for scripted login. If multiple accounts are signed in at
one origin, use `--account`.

```sh
wall-cli auth login --hostname https://wall.example.com
wall-cli auth login --hostname https://wall.example.com --web --no-browser \
  --card 0123456789abcdef0123456789abcdef --permission append_read --duration 4h
# --tenant <tenant-id> selects a non-default account for web login
wall-cli auth status --hostname https://wall.example.com
wall-cli post add --body-file summary.md --attach result.log --event-id check-example-001 \
  https://wall.example.com/cards/0123456789abcdef0123456789abcdef
wall-cli auth logout --hostname https://wall.example.com
```

`post add` accepts `--body-file -` to read Markdown from stdin and multiple
`--attach` flags. Use the same event ID and identical body/files for a
retry. The command prints the JSON receipt containing the card/post URL,
not a raw token. It never follows redirects with a credential. Logout
revokes the server token before removing its local file; `--local-only`
can remove an already-revoked or expired local copy, but does not revoke
a server credential. Avoid putting live credentials, keys or private data
in a log supplied as a file.

### Retrieve attachments

Select attachment-read-only or append-and-read when authorizing a device. A
previous append-only token does not gain this permission on upgrade. Use
`auth status` to verify `attachment:read`; reauthorize with explicit
permission if necessary.

```sh
card=https://wall.example.com/cards/0123456789abcdef0123456789abcdef
wall-cli attachment list "$card" --limit 50
# Select the exact ID from the returned evidence list; next_offset is pagination.
wall-cli attachment download "$card" <attachment-id> --output ./result.log
# If an independent expected SHA-256 is known, also pass --sha256 <hex-digest>.
```

Download always requires an explicit local file path. It never uses the remote
filename as a local path, never overwrites an existing file (including a
symlink), and refuses a symlink-parent destination. It writes a private
temporary file, verifies the full length and server SHA-256, optionally
compares an independent expected digest, then atomically creates the named
destination. A failed transfer leaves no destination and can be safely retried;
an existing output is never silently replaced. Success prints a JSON receipt
with card ID, attachment ID, output path, size and verified SHA-256.
No attachment is executed or interpreted. General card-body read/search and
resumable large uploads remain separate capabilities.

## Bundled agent skill

Discover, export or install the canonical [Wall skill](https://github.com/arran4/wall/blob/main/skills/wall/SKILL.md) offline without credentials or a running server:

```sh
wall-cli skill
wall-cli skill export
wall-cli skill export --output ./exported-skills
wall-cli skill install --scope project --agent common
wall-cli skill install --scope user --agent codex
```

Supported scopes are `project` (default) and `user`. Agent targets are `common` (default), `gemini`, `antigravity`, `codex` and `claude`. The default creates `.agents/skills/wall/SKILL.md` in the current project. Export with `--output` creates `<output>/wall/SKILL.md`. Install/export directory commands are create-only and refuse existing destinations or symlink parents; they never overwrite custom instructions. Without `--output` the export prints the exact embedded Markdown to stdout; help and default export never modify files. Release archives ship `skills/wall/SKILL.md`, and Gentoo also installs a copy at `/usr/share/wall/skills/wall/SKILL.md`. The skill covers authentication boundaries, the current scoped owner CLI, scoped agent MCP, receipt/idempotency checks and safe job reruns. It is not itself a grant or credential.

### Signed agent profiles

Agents can mint a signed credential through their authorized MCP connection
and the `wall_issue_agent_cli_token` tool. Select the exact card and shortest
suitable lifetime (default one hour, max 24 hours). Import the privately
returned token through protected stdin or a hidden terminal prompt:

```sh
wall-cli agent auth login --hostname https://wall.example.com --with-token
wall-cli agent auth status --hostname https://wall.example.com --card CARD_ID
wall-cli agent post add --body-file report.md --attach result.log --event-id task-123-report https://wall.example.com/cards/CARD_ID
wall-cli agent auth logout --hostname https://wall.example.com --card CARD_ID
```

Agent files are distinct from owner files, private (0600), and keyed by
origin, tenant, stable agent ID and exact card. Choose unambiguously with
`--tenant-id`, `--agent-id`, and `--card` when needed; a card URL supplies its
origin. The local expiry is checked before requests, and the signed server
grant, current card/write access, identity and expiry are rechecked. Posts
remain attributed to the agent and cannot alter status, routing or read state.
The owner and agent credential types are not interchangeable.

Use `--replace` with a newly issued credential for the same profile; it does
not revoke the previous token. Exact event IDs/bytes replay the original
receipt even after renewal. A failed or expired upload leaves local files
unchanged. Logout confirms server revocation before deleting the profile;
`--local-only` explicitly removes an expired/revoked local profile.

### Optional agent activity confirmation

When minting an append-only agent CLI credential through MCP, an agent that currently owns an active Working lease can supply its exact `activity_generation`. A newly committed agent informational append renews only that generation while it is active and still eligible. The normal JSON receipt reports `activity_renewed` if the original append renewed it. An expired or invalidated generation does not prevent the authorized append, and an identical retry never renews activity again. The CLI cannot accept work or create, end, replace, or revive leases.

## Executable application scenarios and demos

Use a release archive's `wall` (or Gentoo `wall-cli`) to inspect reproducible
synthetic application states. Scenarios are useful to humans, CI, and agents
for demonstrations, development, bug reproduction, and screenshots, not just
visual testing. They use normal application operations and migrated SQLite,
not SQL fixture rows or copied production data.

```sh
wall-cli scenario list
wall-cli scenario show demonstration
wall-cli scenario validate demonstration
wall-cli scenario serve --listen localhost:8081 demonstration
```

Open the printed local URL. The process prints a path to private
`scenario-result.json`, which contains generated **synthetic** owner login,
scoped demo agent credentials, and named card IDs. Each card is at
`/cards/<id>`. This file is mode 0600. Never share it or use its credentials on
another server. `demonstration` shows mixed queue states, scoped agents, a
blocked dependency, an upcoming timer, a Long Card Description and textual evidence;
`minimal` creates one user and one card. `serve` ignores normal Wall data,
base URL, secret and bootstrap environment settings, binds only loopback,
and removes its temporary SQLite and manifest on normal shutdown. No
production database or external services are needed. Port `0` selects a
free loopback port.

For persistent **new** demo state, explicitly name a non-existing directory:

```sh
wall-cli scenario apply --data-dir ./demo-state demonstration
wall-cli serve --data-dir ./demo-state --listen localhost:8081 --base-url http://localhost:8081
```

`validate` performs a complete replay in a temporary migrated store without
opening the configured application database. `apply` validates first and
refuses any existing target, including an empty directory; it is not an
idempotent update to a live database. A failed apply removes only its newly
created target. To reproduce the data again, use a separate new directory.

### Authoring a scenario

Pass the embedded name, the path to an external `.txtar` file, or a directory
containing `scenario.txtar`. The TXTAR comment is the who/what/why description
shown by `scenario show`. `scenario.meta` contains `Format: wall-scenario/v1`
and `Name: <symbol>`. The ordered `events/*.event` files carry `Op`, `At` and
operation-specific headers, optionally followed by a blank line and Markdown
body. References identify prior semantic operations, never database IDs.
`At` accepts RFC3339 or a signed duration relative to invocation, such as
`-24h` (or `0s`). All events are applied in filename order and must have
non-decreasing times. Pass `--anchor 2026-12-01T09:00:00Z` to validate, apply or serve to reproduce exact relative timestamps (a past anchor may make schedules immediately due in a running demo). For a schedule, `Due` uses the same syntax and must be
after its event's `At`. Textual assets live under `attachments/`; an
explicit `Encoding: base64` evidence operation can refer to encoded binary
bytes inside the archive. The archive is bounded to 8 MiB and 200 events;
unknown fields, duplicate refs, unsupported operations and unsafe paths fail
preflight. No external asset fetches or scripts are executed.

```text
A sample launch checklist.

-- scenario.meta --
Format: wall-scenario/v1
Name: launch
-- events/010-owner.event --
Op: owner.bootstrap
Ref: sam
Username: sam
At: -1h
-- events/020-card.event --
Op: card.create
Ref: checklist
Title: Review launch checklist
Labels: project:launch
At: -30m

Check the launch notes.
```

The built-in [demonstration scenario](https://github.com/arran4/wall/blob/main/internal/wallscenario/scenarios/demonstration.txtar) is the current complete example of the operation vocabulary. This initial catalogue supports one primary owner, scoped agents, cards, comments, notes, evidence, assignments, routing, statuses, reads, schedules,
linked actions and positive/negative visibility checks. It deliberately does
not bypass authentication or simulate cross-tenant sharing. Extend the
scenario registry alongside the domain operations, and execute every built-in
in CI so it continues to create meaningful current application state.

## Single-job result submission without logging in

Use `wall job submit` (packaged as `wall-cli job submit` on Gentoo) for a
specific task's result. It uses the existing agent-issued 48-hour job grant,
not the owner's or agent's stored credentials. The operator needs only the installed CLI and the privately supplied job grant, no prior account login or CLI setup. Do not run auth login/logout
around it. The full private JSON returned by `wall_issue_job_upload` must be
delivered through a separately authorised protected handoff to the operator
(a mode 0600 regular file or protected redirected stdin). Never paste the grant
or secret in a card comment, shared script, URL, shell argument, or log.

For example, a script's non-secret portion can contain:

```sh
wall-cli job submit --hostname https://wall.example \
  --grant-file "$HOME/tmp/private-job-grant.json" \
  --body-file "$HOME/tmp/result.md" \
  --attach "$HOME/tmp/result.log" EXACT_CARD_ID
```

Use `--grant-file -` and redirect the private grant into stdin instead of
reading the file by name. The result body can independently use stdin if the
grant is a file. The server and client check expiry and exact endpoint/card;
the server also rechecks issuer write/card scope, revocation and quotas.
No login profiles are loaded, created, replaced, or revoked. The first
successful submission appends one unverified informational job result as the
issuing agent, not as the owner. The verified JSON receipt includes the
grant/job, exact post and attachments, expiry, replay indication and optional
routing disposition. Retain the same result files and grant for an unchanged
retry after a lost response. Remove the private grant yourself when no longer
needed. This command does not read, acknowledge, resolve or close cards.

At issuance, an agent can optionally pass `return_revision` equal to the
current revision of an inbox card awaiting its owner and currently assigned to
that agent. This binds a narrowly authorised return to that agent, not a
user-selectable destination. The receipt is `returned` if the exact guard
still applies, or `guard_rejected` if it no longer applies (the evidence
still committed; review the card before routing it). Omitting
`return_revision` creates an append-only grant, as before. Legacy grants
remain append-only. A lost response replays the original disposition without
rerouting the card.
