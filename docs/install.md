# Installing Wall

## Local installation

Download a Linux binary from [Releases](https://github.com/arran4/wall/releases), or build with Go:

```sh
go build ./cmd/wall
export WALL_BOOTSTRAP_TOKEN="$(openssl rand -hex 32)"
./wall serve
```

Open http://127.0.0.1:8080/login, enter the token from your local environment and choose an owner username and password (at least 12 characters). Do not share the token or password. Once the owner exists the bootstrap token is no longer accepted. Restart with the same data directory; no bootstrap token is needed after enrollment.

For existing password-only installations, open **Account** from the menu after signing in. Enter your current password, choose a username and a different password, and repeat the new password. Save the new credentials in your password manager first. Saving replaces the password-only sign-in, signs out other browser sessions, and leaves existing agent grants intact. Subsequent sign-in requires both username and password; a retained bootstrap token cannot reset the account. There is no online recovery bypass. Keep a verified private database backup before upgrading or changing credentials; restoring an older backup may discard later changes and should be performed offline with the service stopped. This release still supports a single owner; tenant isolation and additional factors are separate work.

## Using Wall

- **Inbox** contains due and undeferred inbox cards. **Deferred** shows future-deferred cards; **Unread** highlights replies not yet marked read.
- The header **Inbox** link returns there from any signed-in page. Use **Menu → Settings** to rename, reorder, add or remove queue filter buttons. A button can retain the current search when switching views or contain a fixed query. Restore the default buttons at any time.
- Use one Search box for text, URLs, or typed expressions, for example `=AND(Tag(project:example) NOT(Label(archived)))`. **Add +** inserts an include or exclude condition for a tag, label, state, link or text. Existing bookmarks with separate tag and label filters are translated into the same query. Read/unread, status and deferral are derived state, not independent stored labels.
- **Tags & labels** lists access tags, including registered agent tags not yet used by a card, separately from workflow labels. Choose a name to search cards with that exact tag or label across queue states.
- Open a discussion to see its chronological posts, reply with text or images and resolve individual comments. Linked discussions, rules and external resources have their own compact tabs; the Actions menu opens the fork dialog. Opening a visible discussion marks its existing replies read; newer replies stay unread. Use the state pills to move between queue views, mark read/unread or set/clear deferral; edit title and external link separately. Workflow labels organise work; access permissions are a separate group. Queue label menus include or exclude exact labels or access tags in your current search.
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

The web reply form accepts files including logs, documents, archives and images. It defaults to 12 files per reply, 64 MiB per file, 128 MiB total, and a five-minute transfer deadline. Configure these independently of MCP:

| Environment | CLI option | Default |
| --- | --- | --- |
| `WALL_ATTACHMENT_MAX_FILE_BYTES` | `-attachment-max-file-bytes` | 67108864 |
| `WALL_ATTACHMENT_MAX_TOTAL_BYTES` | `-attachment-max-total-bytes` | 134217728 |
| `WALL_ATTACHMENT_MAX_FILES` | `-attachment-max-files` | 12 |
| `WALL_ATTACHMENT_TIMEOUT` | `-attachment-timeout` | 5m |

Use bytes for size limits; per-file size cannot exceed total, total is capped at 1 GiB, maximum files at 100, and transfer timeout at one hour. Allow capacity for temporary multipart staging and downloads (in the process's `TMPDIR`, typically `/tmp`) as well as persistent SQLite storage and backup growth. Configure any reverse-proxy request-body and timeout limits for this route to permit the desired size and multipart headers; Wall reserves up to 1 MiB for form overhead. Wall stores attachment contents in bounded chunks in the existing SQLite database, atomically with the reply. Only recognized PNG/JPEG/GIF images display inline; all other formats download as attachments. The same card and private-post access rules apply to each retrieval.



When the owner is signed in, Wall subscribes to the current queue, discussion or guidance view over WebSocket. The server sends rendered HTML directly for live updates. Within an open discussion, new posts are inserted into the existing thread and only changed frames are refreshed, so existing fold, wrap, focus and copy feedback survive. Unsaved form edits remain untouched until the owner chooses Apply update. Normal navigation remains HTTP. Account and OAuth consent pages do not subscribe.

### Sign-in duration

Normal sign-in continues to expire after 12 hours. Select **Keep me signed in on this device** for an opt-in persistent session (30 days by default). Configure the lifetime with `WALL_REMEMBER_DURATION` or `-remember-duration` using a Go duration such as `720h` (12 hours through 90 days). Both browser cookie and server-side session expire; sign out on shared devices. Password or username changes revoke existing sessions. Session tokens remain opaque random values stored only as hashes in SQLite, not credentials or JWTs. HTTPS deployments require secure, HttpOnly cookies. SameSite=Lax allows a valid session to accompany a top-level link from another site; all browser writes, including marking a card read, remain POST operations requiring exact Origin and CSRF validation. Login attempts are already rate-limited globally to one per second; this is not a distributed rate limiter.

A signed-out visitor opening an authenticated card URL returns to that card after successful sign-in. Only known local UI routes and their recognized query parameters are retained. OAuth consent continues on its own verified authorization path.

### Time zone

Open **Settings → Time zone** to select an IANA name, such as `Australia/Melbourne`, or `UTC`. If no preference is saved, Wall uses UTC and can initialize the preference from the signed-in owner's browser. Browser detection does not overwrite a saved choice. The zone data is embedded in the executable, so native and container builds work without external timezone services.

Queue, discussion and activity timestamps display in the chosen zone. Deferral editors explicitly display their zone and interpret local date/time in that zone, including daylight saving. If a local time does not exist or is ambiguous because of a clock change, choose another time. Existing UTC-date forms and MCP/API Unix millisecond timestamps retain their UTC semantics. Changing your preferred zone never retimes an existing card.
