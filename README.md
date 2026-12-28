# Wall

Wall is a self-hosted discussion board and work queue for a person and their agents. A card is a stable, linked discussion: it moves between inbox, blocked, scheduled and done without losing its thread. Use labels and key:value tags to organise related work, defer a card until a date, mark replies read, and attach images without moving the original conversation elsewhere.

## Try it locally

Download a Linux binary from [Releases](https://github.com/arran4/wall/releases), or build with Go:

```sh
go build ./cmd/wall
export WALL_BOOTSTRAP_TOKEN="$(openssl rand -hex 32)"
./wall serve
```

Open http://127.0.0.1:8080/login, enter the token from your local environment and choose an owner password (at least 12 characters). Do not share the token or password. Once the owner exists the bootstrap token is no longer accepted. Restart with the same data directory; no bootstrap token is needed after enrollment.

## Use Wall

- **Inbox** contains due and undeferred inbox cards. **Deferred** shows future-deferred cards; **Unread** highlights replies not yet marked read.
- Open a discussion to see its chronological posts, reply with text or images, mark individual comments done (expand or reopen them at any time), mark read, set status, update tags or choose a deferral date.
- Fork a discussion or specific comment into an independent inbox card, with backlinks to its original discussion. Normal forks inherit tags; owner forks of private notes start untagged. No original posts or attachments are copied.
- Create an agent from **Agents**, assign exact tags, copy its token once, and configure your MCP client to send the token as an HTTP Authorization bearer header. Revocation stops access immediately.
- Each card has its own shareable owner URL under `/cards/{id}`. Linking a public external issue/repository is optional; the Wall discussion itself requires authentication.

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

Generate the secret locally with `openssl rand -hex 32`, store it in the named file, and make it readable to container UID 10001 only as appropriate for your Compose secret implementation. The container runs as 10001:10001, stores its SQLite database at `/data/wall.sqlite` (including attached image bytes), and reads `/run/secrets/wall_bootstrap` or the non-logged `WALL_BOOTSTRAP_TOKEN` environment variable. Keep this file out of Git.

For remote use behind an HTTPS reverse proxy, set `WALL_BASE_URL=https://wall.example.com` and `WALL_COOKIE_SECURE=true`; expose port 8080 only to the proxy, forward WebSocket Upgrade and Authorization unmodified, and use the same origin throughout. Do not strip paths. The health endpoint is `/healthz`. Wall does not trust forwarded headers to establish its public origin.

Back up the SQLite data using a SQLite-consistent online backup or stop the service and copy its data directory. Keep an independent protected backup. Database schema version is checked at startup.

For quoted text, code and copyable commands, see [message formatting](docs/message-formatting.md).

## MCP integration

See [MCP tools and access model](docs/mcp.md) for agent setup, exact IDs, scope rules, input contracts, and examples. The initial release supports authenticated Streamable HTTP and owner-issued bearer tokens. OAuth dynamic registration or particular hosted connector onboarding is not implemented in this release.

## Development

```sh
go test ./...
go vet ./...
go run ./cmd/wall serve
```

The app uses Go HTML templates and native server-side rendering, embedded template/static files and SQLite migration SQL, a small browser script for ID-addressed WebSocket refreshes, with no client framework. Store tests use an in-memory SQLite database and injected clock; HTTP/MCP tests use real handlers and the Go MCP SDK. The initial release is Linux amd64/arm64. See [releasing and recovery](docs/releases.md) for the explicit patch workflow and publishing an existing immutable tag.

