# Wall

Wall is a self-hosted discussion board for organising work. Each card has a persistent conversation and a stable link, so a task can move from the inbox to completion without losing its context.

- Organise cards with statuses, labels and key:value tags.
- Schedule work for later, follow unread replies and resolve individual comments.
- Attach images and fork related discussions.
- Connect applications and assistants through a scoped MCP interface.

## Getting started

Download a Linux binary from [Releases](https://github.com/arran4/wall/releases), or build it with Go:

```sh
go build ./cmd/wall
export WALL_BOOTSTRAP_TOKEN="$(openssl rand -hex 32)"
./wall serve
```

Open [localhost:8080/login](http://127.0.0.1:8080/login), enter the generated bootstrap token and choose an owner username and password. Keep the token and password private. The bootstrap token is no longer accepted once an owner exists.

For Docker, storage, HTTPS and backups, see [Installation](docs/install.md).

## Documentation

[Wall documentation site](https://arran4.github.io/wall/)

- [Getting started with Wall](docs/getting-started.md)
- [Using Wall](docs/install.md#using-wall)
- [Linked card rules](docs/relations.md)
- [Message formatting](docs/message-formatting.md)
- [MCP integration](docs/mcp.md)
- [Authenticated owner CLI and bundled agent skill](docs/cli.md)
- [Canonical Wall agent skill](https://github.com/arran4/wall/blob/main/skills/wall/SKILL.md)
- [Release workflow](docs/releases.md)

## Demonstration

Run `wall scenario serve demonstration` to explore a disposable populated local instance
(or `wall-cli` on Gentoo). See [executable scenarios](docs/cli.md#executable-application-scenarios-and-demos)
for login, repeatable data and authoring. This does not touch your existing Wall installation.

## Development

```sh
go test ./...
go vet ./...
```

Wall uses Go, SQLite, embedded HTML templates and WebSocket updates.
