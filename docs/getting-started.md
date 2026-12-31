# Getting started with Wall

Wall is a persistent discussion board for work. A card records the goal, current situation, comments, evidence and who's responsible for the next action. It has a stable URL that remains useful as work changes state.

## Set up

Install Wall using the [installation guide](install.md). On first sign-in, use the private bootstrap token to choose your username and password. After enrolment, sign in using your account credentials.

## Organise your first cards

- Create a card for a task or ongoing discussion. Write a useful initial comment describing the intended outcome and any actual evidence. Paste relevant external links and attach files to keep context together.
- Use **Inbox** for work ready for someone's next action. Set the next actor to the owner when an owner decision or review is required, or to an existing assigned agent when the agent has work to do.
- Use **Blocked** when a real unresolved prerequisite prevents progress. State the reason and link the prerequisite. Use **Scheduled** when there is a real fixed date to return to work, or **Hold** for indefinite owner-directed parking.
- Use workflow labels such as `project:example` or `review:required` to organise and search related cards. Access tags are separate: they define what agents may see or write, not how you organise work.
- Add comments for new evidence, actual steps and decisions. Mark an individual action resolved only when its outcome is verified. Reading or resolving a comment is distinct from completing the whole card. Explicitly set Done when the overall work is complete; don't infer completion from an acknowledgement, waiver or unrelated comment.

The card changes shown beside a comment are read-only additions and removals recorded when that comment was created with a metadata update. The **Card metadata changes without a linked comment** section shows independent edits, rule changes and other metadata operations with their times and actors. Editable comment content labels are separate. Changes made before this history was introduced are not reconstructed.

Inside a card, open the footer **Search** context to view or edit the current query and sort without leaving the card. Reverse current order rewrites the query's OrderBy clause and keeps the captured position, including tied results. Apply & reset position re-anchors a matching card, or starts at the first eligible match if the current card is outside the results. Previous actions remain available as a secondary option; browser Back returns to pages actually visited. Close card and Send to agent actions explicitly change workflow, while plain navigation does not.

In a card, **Actions → Edit** changes the title and short description together without replacing its shared working note. Expand optional sections to edit typed external references (multiple may be featured), workflow labels, access grants, assigned agent or status; each section has its own save. Review access grants independently of labels or assignment, as they determine who can see the card. Open **Access +** or any access pill to manage sharing in one place. Search for an existing agent connection by name or exact tag; the preview lists each connection that the grant covers, including any shared tag. Adding access does not assign work; reassigning keeps the previous grants, and removing a shared grant may affect several agents. Custom unassociated tags are in Advanced.

Use the queue Search box for text, links and typed queries. `playlist`, `=playlist` and `=Text(playlist)` search the same text. A bare word after `=` is shorthand; an explicit or incomplete formula is still validated rather than silently treated as text. For example, `=Status(blocked)` finds blocked cards, and `=AND(Status(blocked) Label(project:example))` narrows to one project. In queue settings you can configure quick filter buttons, which fill the same visible query. The [message formatting guide](message-formatting.md) covers links, code blocks and attachments in comments.

Live updates reconnect automatically with bounded exponential backoff after a WebSocket disconnect. If they remain unavailable, use **Retry live updates**. This does not reload the page or discard edits: navigation and form submissions still use their usual HTTP paths, and on reconnect the current view receives a fresh snapshot with affected edits and selections protected.

## Link work and add rules

Ordinary links let you navigate between cards or external resources. When a real dependency should change a target card on a new source event, add a **linked card rule**:

- choose the prerequisite source and dependent target;
- require the source's actual successful outcome;
- guard the target's current state (usually still Blocked);
- move it to Inbox and the appropriate next actor, rather than marking it Done.

The [linked card rule reference](relations.md) contains copyable examples, conditions, actions, validation and multiple-prerequisite groups. A rule does not replay a predecessor that was already complete. External GitHub or GitLab observations have [separate verification and action rules](resources.md); merely pasting their URLs does not monitor them or apply actions.

## Connect an agent

Open **Agents** and follow the connection instructions. The agent should receive only the exact access tags and write permissions needed for its work. Agent assignment identifies the responsible person or agent; it does not broaden access. Review scopes and revoke grants when no longer needed.

See [MCP integration](mcp.md) for supported tools and authentication.

## Next steps

- Learn how to keep your own Inbox actionable and organise cross-agent work in [Workflows and best practices](workflows.md).
- Connect ChatGPT/Dot, Gemini or another compatible client using [Working with AI assistants](agents.md).
- Explore a disposable synthetic example in [Explore and demonstrate Wall safely](demonstration.md).
- See [Message formatting](message-formatting.md), [External resource actions](resources.md), and the detailed [CLI](cli.md) and [MCP](mcp.md) references as needed.
