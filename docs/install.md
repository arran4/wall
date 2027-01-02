# Installing Wall

## Local installation

Download a Linux binary from [Releases](https://github.com/arran4/wall/releases), or build with Go:

```sh
go build ./cmd/wall
export WALL_BOOTSTRAP_TOKEN="$(openssl rand -hex 32)"
./wall serve
```

Open http://127.0.0.1:8080/login, enter the token from your local environment and choose an owner username and password (at least 12 characters). Do not share the token or password. Once the owner exists the bootstrap token is no longer accepted. Restart with the same data directory; no bootstrap token is needed after enrollment.

For existing password-only installations, open **Account** from the menu after signing in. Enter your current password, choose a username and a different password, and repeat the new password. Save the new credentials in your password manager first. Saving replaces the password-only sign-in, signs out other browser sessions, and leaves existing agent grants intact. Subsequent sign-in requires both username and password; a retained bootstrap token cannot reset the account. There is no online recovery bypass. Keep a verified private database backup before upgrading or changing credentials; restoring an older backup may discard later changes and should be performed offline with the service stopped. Named independent accounts and additional authentication factors are described below.

## Using Wall

See [Getting started with Wall](getting-started.md) for the first task workflow, and [Linked card rules](relations.md) for dependencies and rule syntax.

- **Inbox** contains cards awaiting your action, while other queue filters expose work assigned to agents or in other lifecycle states. **Deferred** shows future-deferred cards; **Unread** highlights replies not yet marked read.
- Choose **Menu → Queue** to return from any signed-in page. **Settings → Queue filter buttons** opens a separate editor to rename, reorder, add or remove quick-fill buttons; every button fills the same visible search with its saved formula. Legacy bookmarked queue views are translated into their equivalent formulas. Restore the defaults at any time.
- Use one Search box for text, URLs, or typed expressions, for example `=AND(Tag(project:example) NOT(Label(archived)))`. **Add +** inserts an include or exclude condition for a tag, label, state, link or text. Existing bookmarks with separate tag and label filters are translated into the same query. Read/unread, status and deferral are derived state, not independent stored labels.
- **Tags & labels** lists access tags, including registered agent tags not yet used by a card, separately from workflow labels. Choose a name to search cards with that exact tag or label across queue states.
- Open a discussion to see its chronological posts, reply with text or images and resolve individual comments. Linked discussions, rules and external resources have their own compact tabs; the Actions menu opens the fork dialog. Opening a visible discussion marks its existing replies read; newer replies stay unread. Use the state pills to move between queue views or mark unread. Card Actions has Edit, assignment and next-action controls, and the exact-time schedule editor. Send to agent queue uses the existing eligible assigned writer, not a new assignment; blocked or terminal cards are not silently reopened. The header shows the actual assignee, next route and pending wake time. Workflow labels organise work; access permissions are a separate group. Queue label menus include or exclude exact labels or access tags in your current search.
- Fork a discussion or specific comment into an independent inbox card, with backlinks to its original discussion. Normal forks inherit tags; owner forks of private notes start untagged. No original posts or attachments are copied.
- For a hosted OAuth MCP client, enter the MCP URL and follow the owner consent screen; review the recommended exact access tag or choose other tags and optional writes under Advanced options. Direct bearer clients can create an agent from **Agents** and privately copy its token once. Revocation stops access immediately. See [MCP integration](mcp.md).
- Quick capture accepts an initial post with an optional title (the first line is used if omitted). Choose an agent and one of its existing exact access tags to assign triage without invoking an external service. The Triage queue shows pending assignments; shared tags still allow all agents granted them to read the card.
- Each card has its own stable URL under `/cards/{id}`. Linking a public external issue/repository is optional; the Wall discussion itself requires authentication.

## Docker

Use the matching release image. Keep the data directory and bootstrap secret private. Example:

```yaml
services:
  wall:
    image: ghcr.io/arran4/wall:v0.0.1
    environment:
      WALL_DATA_DIR: /data
      WALL_LISTEN: ":8080"
      WALL_BASE_URL: "http://127.0.0.1:8080"
      WALL_COOKIE_SECURE: "false"
    ports:
      - "127.0.0.1:8080:8080"
    volumes:
      - wall_data:/data
    secrets:
      - wall_bootstrap
    restart: unless-stopped
volumes:
  wall_data:
secrets:
  wall_bootstrap:
    file: ./secrets/bootstrap-token
```

Generate the secret locally with `openssl rand -hex 32`, store it in the named file, and make it readable to container UID 10001 only as appropriate for your Compose secret implementation. The container runs as 10001:10001, stores its SQLite database at `/data/wall.sqlite` (including attachment and image bytes), and reads `/run/secrets/wall_bootstrap` or the non-logged `WALL_BOOTSTRAP_TOKEN` environment variable. Keep this file out of Git.

For remote use behind an HTTPS reverse proxy, set `WALL_BASE_URL=https://wall.example.com` and `WALL_COOKIE_SECURE=true`; expose port 8080 only to the proxy, forward WebSocket Upgrade and Authorization unmodified, and use the same origin throughout. Do not strip paths. The health endpoint is `/healthz`. Wall does not trust forwarded headers to establish its public origin.

Back up the SQLite data using a SQLite-consistent online backup or stop the service and copy its data directory. Keep an independent protected backup. Database schema version is checked at startup. Schema v15 normalizes primary external URLs into the reference table in one transaction, checking the copied values before removing the redundant legacy column. It preserves card identifiers and URLs. A version-14-or-earlier executable cannot open a v15 database. Keep a verified pre-upgrade backup, and restore it offline if a binary downgrade is necessary; do not merely lower the SQLite schema version.

### Browser attachments

The web capture and reply forms accept files including logs, documents, archives and images. It defaults to 256 MiB per file and a five-minute transfer deadline. Per-comment file count and total byte quotas are optional and disabled by default. General MCP attachments share these quotas. Independent transport safeguards cap a single multipart browser transfer at 768 MiB of file bytes and a direct MCP transfer at 512 MiB; larger browser batches and MCP uploads can use resumable staging:

| Environment | CLI option | Default |
| --- | --- | --- |
| `WALL_MAX_POST_BYTES` | `-max-post-bytes` | 98304 (24000–262144 UTF-8 bytes per comment) |
| `WALL_ATTACHMENT_MAX_FILE_BYTES` | `-attachment-max-file-bytes` | 268435456 |
| `WALL_ATTACHMENT_MAX_TOTAL_BYTES` | `-attachment-max-total-bytes` | 0 (disabled) |
| `WALL_ATTACHMENT_MAX_FILES` | `-attachment-max-files` | 0 (disabled) |
| `WALL_ATTACHMENT_MAX_STAGED_BYTES` | `-attachment-max-staged-bytes` | 4294967296 (4 GiB per tenant store) |
| `WALL_ATTACHMENT_MAX_STAGED_UPLOADS` | `-attachment-max-staged-uploads` | 64 active reservations per tenant store |
| `WALL_ATTACHMENT_BROWSER_TRANSFER_BYTES` | `-attachment-browser-transfer-bytes` | 805306368 (768 MiB direct multipart transport) |
| `WALL_ATTACHMENT_TIMEOUT` | `-attachment-timeout` | 5m |

Use bytes for size limits; a positive aggregate quota must be at least the per-file ceiling, each file is capped at 512 MiB, and transfer timeout at one hour. Browser and MCP resumable uploads share a configurable reservation budget and active reservation capacity per tenant store. These protect temporary storage, not per-comment quotas. Browsers use resumable 1 MiB checksummed chunks for larger batches, with progress, in-page retry and cancellation before final publication. Capture, reply and evidence finalize atomically. Reservations expire after 24 hours; a closed page cannot restore local File objects, and another session cannot resume them. Linux/macOS admission checks measure actual database and temporary volume free space, sharing active request estimates across tenant stores, and leave a 64 MiB safety floor. These are conservative checks, not guaranteed future capacity; external writes can still consume space. Allow capacity for temporary multipart staging and downloads (in the process's `TMPDIR`, typically `/tmp`) as well as persistent SQLite storage and backup growth. Configure any reverse-proxy request-body and timeout limits for this route to permit the desired size and multipart headers; Wall reserves up to 1 MiB for form overhead. Wall stores attachment contents in bounded chunks in the existing SQLite database, atomically with the initial post or reply. Only recognized PNG/JPEG/GIF images display inline; all other formats download as attachments. The same card and private-post access rules apply to each retrieval.



Queue filter buttons show `(new/unread)` for the complete matching queue, not
just the current page. New cards are unread cards with no read or triage record
and no comment authored by the viewer. A later reply to a card already seen
is unread but not new. Choose agent offers that agent's actionable Inbox,
pending triage, all assigned work, or an assignment filter added to the current
query. These use the stable assignee identity, not an access tag. The Wall and
Queue links return to the originating filter in this tab; an explicit direct
queue URL still opens the requested view. Card URLs contain only the stable card path and explicit view or paging parameters. Queue origin is a validated read-only hint in this tab’s browser history and same-origin request metadata, not part of a copied link or an access grant. A direct link in another tab opens the normal queue context; reload recovery is best-effort. A scheduled card shows the stored
wake time in your timezone and return destination; blocked cards show recorded
reasons and visible unresolved prerequisites, where available.

The discussion footer separates **With reply**, queue destination, **Snooze**, guarded **Close card**, and **Then** navigation. Queue choices are remembered locally for the current search session; the next card may be unable to use a saved recipient, in which case the effective action keeps the current queue and explains why without erasing the saved preference. Use **This time only** to override a remembered choice. Snooze is always per-card. Selecting a recipient and Snooze together previews an exact wake time and recipient and stores that wake action atomically; the recipient does not receive active work until the wake succeeds. When the named recipient is no longer eligible, the timer requires owner review rather than silently choosing somebody else. Uncheck With reply for direct navigation, explicit notice acknowledgment or completing an individually selected owner action without creating a comment. Closing the whole card still requires verified completion of its actionable comments.

When the owner is signed in, Wall subscribes to the current queue, discussion or guidance view over WebSocket. The server sends rendered HTML directly for live updates. Within an open discussion, new posts are inserted into the existing thread and only changed frames are refreshed, so existing fold, wrap, focus and copy feedback survive. Unsent reply text, labels and choices are kept for this card in this authenticated tab’s session storage; navigating to another card or applying an update retains the draft. An unconfirmed submission retains its original receipt event and revision for a deliberate exact retry, not an automatic replay. Local files are retained in the tab’s memory, not session storage, and must be reselected after a full reload. Explicit discard, successful verified send and sign-out clear the saved draft; other unsaved form edits still require review before discard. Search text can be retained separately from the committed queue filter, but is never executed automatically. Normal navigation remains HTTP. Account and OAuth consent pages do not subscribe.

### Sign-in duration

Normal sign-in continues to expire after 12 hours. Select **Keep me signed in on this device** for an opt-in persistent session (30 days by default). Configure the lifetime with `WALL_REMEMBER_DURATION` or `-remember-duration` using a Go duration such as `720h` (12 hours through 90 days). Both browser cookie and server-side session expire; sign out on shared devices. Password or username changes revoke existing sessions. Session tokens remain opaque random values stored only as hashes in SQLite, not credentials or JWTs. HTTPS deployments require secure, HttpOnly cookies. SameSite=Lax allows a valid session to accompany a top-level link from another site; all browser writes, including marking a card read, remain POST operations requiring exact Origin and CSRF validation. Login attempts are already rate-limited globally to one per second; this is not a distributed rate limiter.

A signed-out visitor opening an authenticated card URL returns to that card after successful sign-in. Only known local UI routes and their recognized query parameters are retained. OAuth consent continues on its own verified authorization path.

### Independent user accounts

The original `wall.sqlite` remains the installation owner's database. Once that owner has chosen a named account, Account → Invitations creates an expiring one-use link to copy privately. Redemption creates a new, separate account with its own cards, agents, settings, guidance, resources, relations, posts and files. No shared groups or automatic access to another user's data are provided. The installation owner can revoke pending invitations but cannot read another user's records through the application.

Each new user has a server-generated, private `tenant-<id>/wall.sqlite` database and a dedicated MCP endpoint shown on their Agents page. OAuth discovery, authorizations, consent, grants and tokens are scoped to that endpoint's issuer. The existing owner's original endpoint remains unchanged. Ordinary browser routes continue to use the authenticated session; URLs and tags do not grant access. Configure the reverse proxy to preserve the full path, including `/t/` and `/.well-known/` routes. Manual invitation links keep the one-use token in the URL fragment rather than a server-visible query parameter.

Back up the **whole data directory**, including `tenant-catalog.sqlite` and every committed tenant directory, while stopped (or using a verified consistent backup across all files). Copying just the original `wall.sqlite` will omit invited accounts and their data. Preserve permissions. Do not downgrade an installation containing invited accounts to a version without tenant routing; restore a consistent pre-upgrade backup or use a compatible version. An interrupted enrollment can leave a private directory absent from the catalog; do not treat an unlisted directory as an authorized account.

### Account authentication factors

After choosing a named account, open Account to enable an authenticator or register a passkey. Authenticator setup requires the current password, then a valid six-digit time-based code before it is activated. Save the ten recovery codes shown immediately after activation; each is usable once instead of the authenticator code. They are not displayed again. Activation, removal and credential changes revoke other browser sessions. An authenticator code already accepted in its time window cannot be reused.

Register passkeys from a signed-in account by re-entering the current password and, if configured, an unused authenticator or recovery code. Your browser must support WebAuthn and user verification. Use the configured HTTPS public hostname (localhost is suitable for development). Register more than one device if useful; label and revoke them from Account. A passkey can sign in without typing the password, but an enabled authenticator still requires a fresh authenticator code or unused recovery code. This also applies when signing in during OAuth consent. Account recovery and credential removal require proof of the existing credentials; there is no master-password bypass.

The private SQLite account databases include authenticator seeds, hashed recovery codes and passkey public credential records. Protect backups alongside production data. A downgrade to a version that does not enforce these factors can bypass their requirements; use a compatible build or restore an appropriate pre-enrollment backup rather than simply ignoring new credential tables.

### Groups and their quick filters

The Groups menu includes saved-query groups and every exact workflow label. The existing project-label and collection URLs still work. Saved-query memberships may include union/intersection children; group pages show cards directly and apply every additional query, shortcut and count only inside the current membership. Group settings are independent of global Queue settings: use Settings → Group filter buttons to configure a shared compact set for all group views. A blank group query shows all group members. A group's saved order is inherited unless an additional query explicitly selects another order. Cards may belong to several groups; opening, copying or navigating a card does not alter membership, notes or access grants.

Save or remove each filter separately; edits to other rows stay as drafts. Expand the formula builder to compose predicates or sort order and preview an unsaved search without marking cards read. For group previews, select a group first. Load Default or Minimal preset packs with an explicit replace or append operation; inspect the complete result before confirming.

CSV export and import use the header `name,position,query` with one-based consecutive positions. In exported text fields, a leading apostrophe protects spreadsheet formula-looking text; backslashes and carriage returns are escaped as `\\` and `\r` respectively. Import reverses this encoding for apostrophe-prefixed fields and treats unprefixed manually authored fields literally. A literal initial apostrophe is doubled. Wall validates formulas using its query language, never spreadsheet evaluation. Imports are limited to 24 buttons and 256 KiB, reject duplicate names, and leave settings unchanged if invalid.


On Queue and Group pages, Add + builds conditions in the editable search without navigating. Choose Include or Exclude, then Find (or Enter) when the query is ready. Label and tag suggestions come from the applicable tenant/group; agent names select their stable IDs. The same contextual controls appear in filter settings. Dates before/after use strict comparisons: a date alone represents midnight in your account time zone, while a time can be supplied for a more precise boundary. The helper inserts an absolute UTC RFC3339 value; saved filters keep the same meaning if your time zone changes. Without JavaScript, Include/Exclude submits a normal search and accepts an explicit timestamp or local date/time in the value field.

Use Select in a queue of cards (including Completed unread) to reveal checkboxes. Shift-click spans a range; Select current page selects only the cards actually displayed (up to 50). Mark read acknowledges the visible comment boundary captured at selection, even if activity arrives or live updates change the row afterwards. Newer posts remain unread, and directed notices remain until explicitly acknowledged. Mark unread explicitly changes only your own read state. Escape or Cancel selection hides the checks; selection never changes card lifecycle, comments or access.

For small comment metadata changes, use the anchored role or label pills beside the author. Local menus keep the surrounding card visible; larger editors use dialogs. Comment roles, descriptive labels, access grants, and action completion remain separate. A metadata edit does not discard or silently rebase an unsent reply.

### Web sessions when upgrading

A published runtime version change signs out all existing browser sessions, including remembered devices. Same-version restarts preserve sessions. Sign in again using your password or passkey and, if enabled, your authenticator or recovery code. Existing MCP agent grants and refresh tokens are unaffected. Browser login never offers an authenticator field until the first factor is verified; passkey login still requires an enrolled authenticator when enabled.

### Gentoo CLI package

Once an indexed release's receiver update has merged into the Gentoo overlay,
install `app-misc/wall-cli-bin` using your usual Portage workflow. It provides
`/usr/bin/wall-cli` rather than replacing the util-linux `wall` utility.
Use `wall-cli auth login`, `wall-cli auth status`, and `wall-cli post add`
as described in [owner CLI](cli.md). The upstream release archives and
container still use the executable name `wall`.

For agent-prepared commands that need to return local output without storing an owner CLI token, see [one-job result upload capabilities](mcp.md#user-run-job-result-upload). The 48-hour upload grant is not a general login. The caller retains original result files and can retry the upload independently of rerunning the job.
