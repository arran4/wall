# Owner command-line access

The owner CLI credential is separate from the owner's browser session and
from agent MCP authorization. It is initially append-only: it can post an
informational comment and attach files to an explicitly selected card, or to
all owned cards only when that wider permission is deliberately chosen. It
cannot close, route, schedule, edit or delete cards, change read state, manage
agents, or call MCP.

In **Settings → Account → Command line access**, choose a device name, card
scope and expiry. Confirm with your current password and authenticator or
recovery code if configured. Copy the token from the one-time display into the hidden CLI sign-in prompt. Never pass it on a command line,
in a URL, or in an agent prompt. Use the revoke button if a token is no longer
needed. Revocation is immediate, retains the existing post provenance, and
does not affect browser sessions or agent grants.

## HTTPS client protocol

These endpoints use a distinct `Authorization: Bearer` credential and
return JSON. Browser cookies, agent tokens and foreign browser Origin
headers are not accepted. The token selects its own installation tenant; it
cannot authenticate a different tenant or the regular MCP endpoint. No
token or password is accepted in a query parameter. The only HTTP exception
should be an isolated loopback development installation.

- `GET /api/v1/cli/identity`: verified account, installation origin, tenant,
  current credential's card scope, expiry and supported operation. Never
  returns the secret.
- `POST /api/v1/cli/revoke`: revoke the currently presented credential.
- `POST /api/v1/cli/cards/{id}/posts`: multipart/form-data with one
  `event_id` (required, stable on retry, max 160 characters), optional
  `body` Markdown, and repeatable `files` parts. At least a nonempty body
  or a file is required. Only these fields are accepted. The normal post
  limits and direct attachment quota apply, including the 512 MiB
  aggregate direct cap. The response includes the post ID, canonical card
  and post URLs, attachment metadata and replay flag.

New append returns 201; an exact event retry on the same card returns 200,
even when the credential was renewed. Changed input with the same event ID
returns 409 and does not append another comment. Invalid or revoked token
returns 401, out-of-scope card 403, unavailable card 404, malformed requests
400 (or 413 if too large). The comment is attributed to the real owner, not
an agent. A separate database receipt records immutable CLI origin and the
credential ID used at creation; the browser displays "via CLI". A repeat
does not change that provenance. Attachments and receipts commit with the
comment. No reply can automatically close or reroute the card.

Browser-mediated sign-in uses a one-time ten-minute device challenge. The CLI prints a short verification code and opens the Wall origin; no bearer token is passed through the browser URL or copied manually. Sign in through the normal browser login, enter the code you see in your own terminal, explicitly select card scope and expiry, and confirm your password and MFA when configured. The credential is issued only on the first successful exchange with the private CLI verifier. Ctrl-C cancels a pending challenge. If a network failure occurs after approval and the terminal cannot confirm receipt, check Account → Command line access and revoke any unwanted token before retrying.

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
wall-cli auth login --hostname https://wall.example.com --web --no-browser # headless browser URL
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

This first client intentionally supports only owner append and credential
management. General card read/search and resumable large uploads can be
delivered separately with explicit operation scopes.
