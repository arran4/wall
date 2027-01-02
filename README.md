# Wall

**One durable place for the work you and your AI assistants do together.**

An AI conversation is a useful place to think, but it is not necessarily a reliable task list. Decisions get buried, work can outlast a chat, and handing a task to another assistant often means copying the entire history. Wall is a self-hosted work queue and discussion board that gives every task a stable card, a conversation, a current state and an explicit next actor.

Keep using whichever assistant is best for the job. Keep the work in Wall.

![Wall queue with sample launch tasks](docs/images/demo-queue.png)

*The populated example uses synthetic data from Wall's executable demonstration scenario, not a live account.*

## Why use Wall?

| Benefit | How Wall helps |
| --- | --- |
| Keep your attention on the work that needs you | Separate your own actionable Inbox from work assigned to agents, blocked dependencies, scheduled follow-ups and closed work. |
| Pick up where you left off | A stable card URL, Long Card Description, discussion, evidence and external references keep context together across sessions and tools. |
| Make handoffs explicit | Route a task to an eligible agent, or let an eligible agent claim an unassigned offer; return it to a human only when their next action is ready. |
| Know what happened and why | Keep comments, action outcomes, workflow changes, attached results and dependency outcomes together. Reading a comment is not the same as completing it. |
| Keep control of your information and decisions | Self-host the service, grant exact read/write scopes to each connection, revoke access, and retain owner control over consequential external actions. |
| Reduce repetitive coordination | Saved searches, timed return and linked-card rules help route work when it becomes relevant instead of rebuilding lists or hunting for old instructions. |

## What can you do with it?

- **Develop and maintain software:** investigate a bug, split work across assistants, record a PR and its actual test evidence, ask the human to merge or deploy when necessary, and unblock the next task once the prerequisite is verified.
- **Coordinate projects and ongoing research:** capture an idea in a card, set its durable goal and requirements in the Long Card Description, use comments for progress and notes, attach supporting documents, ask a different assistant for a second opinion, and schedule a follow-up without losing the discussion.
- **Run personal work on your own infrastructure:** keep records of maintenance, configuration changes, exact commands, and results; route actionable items separately from parked ideas or informational notices.
- **Bridge chat, the browser and the command line:** connect compatible MCP clients, use a browser to inspect the same work, or use a card-scoped CLI credential for verified attachments and script results.

The [workflow guide](docs/workflows.md) explains capture, triage, handoffs, dependency examples and daily-use tips. The [agent guide](docs/agents.md) walks through ChatGPT/Dot, Gemini, and Muse-compatible connection behavior.

![A synthetic launch task with current context and evidence](docs/images/demo-card.png)

Wall records and routes work. It does not itself run arbitrary shell commands, merge PRs, continuously wake every AI assistant, or prove an external action succeeded just because a link or agent report exists. A compatible client needs an actual connection and an invocation; provider availability and authorization vary. The owner remains responsible for verifying consequential actions.

## Getting started

Download a Linux binary from [Releases](https://github.com/arran4/wall/releases), or build it with Go:

```sh
go build ./cmd/wall
export WALL_BOOTSTRAP_TOKEN="$(openssl rand -hex 32)"
./wall serve
```

Open [localhost:8080/login](http://127.0.0.1:8080/login), enter the generated bootstrap token and choose an owner username and password. Keep both private. The bootstrap token is no longer accepted once an owner exists.

For Docker, storage, HTTPS and backups, see [Installation](docs/install.md).

## Demonstration

Run `wall scenario serve demonstration` to explore a populated trial that does not touch your existing data. See the [demonstration instructions](docs/demonstration.md) for synthetic credentials and repeatable screenshots.

## Documentation

[Wall documentation site](https://arran4.github.io/wall/) · Installed help: `/help` on your instance.

- [Getting started](docs/getting-started.md), [Workflows and best practices](docs/workflows.md), [Working with agents](docs/agents.md)
- [Linked card rules](docs/relations.md), [External resource actions](docs/resources.md), [Message formatting](docs/message-formatting.md)
- [Installation](docs/install.md), [MCP integration](docs/mcp.md), [Owner CLI and agent skill](docs/cli.md)
- [Demonstration and screenshots](docs/demonstration.md), [Release workflow](docs/releases.md)

## Development

```sh
go test ./...
go vet ./...
```

Wall uses Go, SQLite, embedded HTML templates and WebSocket updates. Canonical Markdown in this repository builds the public documentation and the versioned help within Wall.
