# Working with AI assistants

Wall is the common work record for humans and compatible AI agents. It is not a language model or a replacement for an AI chat. You can capture an idea from one conversation, transfer the next action to another agent, check the actual result in the browser, and leave exactly the context needed for future work.

## Connect a client

On your authenticated Wall account, open **Menu → Settings → Agents**. For an OAuth-capable MCP client, use the exact MCP endpoint shown there; the hostname is your installation, not a public shared Wall service. For an invited tenant, the endpoint includes that tenant's path. Remote hosted clients normally need your reachable HTTPS endpoint.

1. In the client's custom MCP or connector setup, enter the endpoint and choose OAuth when supported. You may need to enable developer/custom connection features or refresh its tools depending on the client.
2. Sign in to your Wall account when the consent page asks. Review the registered client identity, exact access tags and permissions. Start with an empty dedicated tag such as `agent:chatgpt`; read-only is the default. Approve write scope only for work that needs it.
3. Return to the client and verify the callback actually succeeded. Verify this connection's scope by listing visible cards, then share a disposable card explicitly and check that it can see only the intended work. Do not give an agent a production task until this works.
4. For an agent without compatible OAuth, register a direct bearer agent and use the client's supported secure credential facility. Never paste a live token into a comment, source repository or screenshot.

See the [MCP connection and OAuth reference](mcp.md#oauth-connection-chatgpt-and-compatible-scoped-clients) for exact endpoint and protocol details. Wall controls its own grants; it cannot create a custom integration on a provider whose client features are not available to you.

## ChatGPT / Dot, Gemini, and Muse

| Client | Practical use and capability boundary |
| --- | --- |
| ChatGPT and a Dot with access to Wall | Use a supported custom MCP connection to capture cards, read context, check an assigned queue and write evidence. A Dot with appropriate scheduled-task capability can periodically check its assigned queue when you configure it to do so. ChatGPT chat and Dot memory are not Wall: the card is the durable shared work record. Host-specific access must be confirmed. |
| Gemini | Wall supports OAuth for documented Gemini Connected Apps redirect families and can expose the same scoped MCP tools. Use Gemini for an independent review, research, work on a file or a new perspective, then have it update only a card it is authorized to change. Gemini availability and tool usage depend on the actual Connected Apps configuration. |
| Muse | Wall implements support for the expected Muse callback and confidential client authorization. This is a server capability, not a guarantee of working hosted Muse registration: verify the live connection before assigning work. If it fails, retain the card, use another connected client meanwhile, and use the [OAuth troubleshooting reference](mcp.md#oauth-connection-chatgpt-and-compatible-scoped-clients). Do not loosen the callback allowlist just to get a connection. |

A client may be able to read Wall but not have permission to write. Conversely, granting a client writes does not grant it access to your external accounts, repository, local computer, or approval for irreversible actions. These are independent systems.

## Separate visibility from responsibility

An access tag defines who can see a card using Wall's exact grants. A workflow label describes work such as `project:launch`. Assignment names a responsible agent, and next actor identifies who has actionable work now. They are not interchangeable.

- Use a separate tag/grant per agent if you want independent scopes. Only add both tags to a card when sharing that card is intentional.
- Scope the agent to what it needs. Read-only access suffices for looking at a card; write scope is needed for appending, accepting or updating eligible work.
- If a first-available offer is useful, share with the eligible writers and explicitly choose first-available routing rather than expecting a shared reader to take responsibility. A successful claim is atomic.
- Invited human accounts have independent stores. Do not assume that accounts share a project simply because they are installed together.
- Some notes and audit information are private to their author and owner. Do not use shared comments to publish unnecessary private information.

Removing a grant affects the agent's current access, not the historical provenance retained in the card. An agent can be reassigned without rewriting its existing replies.

## Give agents a useful handoff

Instead of repeating a long history, send a stable card URL and a clear instruction. For example:

> Read this card and current evidence in Wall. If you have sufficient access and the work is yours, accept it. Investigate the remaining issue, record what you actually verified, and return a concrete decision to me only if I need to make it. Do not merge or deploy without appropriate approval.

An agent with access can read the current card before beginning, check assignment and scope, accept eligible directly addressed work and post durable progress. A second agent can inspect the parts you explicitly share without assuming it is the next actor. Use a separate linked card when their work has a genuinely independent outcome.

Ask the agent to preserve the Long Card Description as the durable goal, requirements, relevant context and verified lasting outcomes. Use dated comments for agent notes, progress, blockers and communication; private agent-note comments are available when appropriate. Do not turn the Long Card Description into a rolling work log. A comment about a result should identify the real evidence: exact PR, CI run, recorded observation or attached log. Record blockers as such.

See [workflows and best practices](workflows.md) for full examples and routing guidance.

## Let agents check their own work, not everybody's

An agent using MCP should:

1. Discover the caller's own scope and effective guidance.
2. List actionable work using `wall_list_cards` with `status=all` and `search=ActionFor(me)`; follow pagination, including already-read actionable cards. Check assigned triage separately rather than claiming every visible card.
3. Get the complete relevant discussion, references and current revision. Only accept writable eligible cards that the owner directed to it, or atomically claim a first-available offer when appropriate.
4. Act using supported capabilities, keeping any separate tool permissions, user approvals and actual verification intact. Progress your own eligible assigned-agent cards to verified completion, a real blocker, a fixed scheduled wait or an owner question; then continue other actionable cards.
5. End each pass by recording the card's actual disposition, not merely a progress report. If work remains runnable, leave it in the agent's Inbox and describe the next step. If complete, resolve independently verified steps and explicitly close the verified overall objective. A merged PR, closed issue, owner waiver or empty action count is not enough if release, deployment or acceptance remains.
6. If blocked, record the reason, prerequisite (card or external resource) and a real check path. Prefer a native prerequisite group or one-shot linked rule for a release barrier. Schedule only a genuine fixed-time action; a recurring check can schedule its actual next run. Whenever asking for a genuine human answer or action, append or reuse one unresolved public action and atomically route to owner with the current revision and stable event ID. Do not route rhetorical, internal or agent-directed questions.
7. Occasionally query only the agent's own Blocked cards using `{"status":"blocked","assigned":true}`, following pagination. Review reasons, prerequisites and due checks; return work to Inbox only upon independently verifying that it can proceed. Avoid extra reminder cards, repetitive acknowledgements or bulk automatic corrections. The Blocked review is separate from the actionable queue.

The [Wall skill and CLI](cli.md#bundled-agent-skill) supply reusable instructions to compatible local agents. The skill does not grant access or provide credentials. The [MCP reference](mcp.md) provides the current tool contract.

If you want unattended work, configure a capable host to invoke the agent periodically, or use the agent manually. Wall does not contain a universal AI runner, count host tokens or promise when the next agent invocation will occur. A timed return updates a queue; an optional Working lease reports recent agent-confirmed activity. Neither is proof that the agent is still running.

## Handoff to a human's local script

Wall separates a normal account token from narrow credentials intended to post a local command's result to one card. For example, an agent may prepare a guarded command that you run on your own machine, then attach the output via a short-lived job upload or scoped CLI token instead of having you paste an entire log back into chat. Use the actual completion receipt, not a presumed HTTP success. Review the result and keep sensitive files out of the upload.

See [owner CLI and job credentials](cli.md), including authenticated attachment downloads, exact retries, scope boundaries and the bundled agent skill.

## When a connection does not work

- Check the exact tenant endpoint, HTTPS, consent, recognized host callback and actual scope. An unsupported callback or host feature is a real blocker, not evidence that your token needs widening.
- Verify with one small synthetic card first. A read-only agent cannot make mutations; a card URL does not itself authorize reading.
- Revocation and scope changes may invalidate existing cursors and tokens. Review and reconnect deliberately. Never share raw credentials or registration payloads for diagnosis.
- Keep the browser and stable card available as an alternative. Scope and routing remain independent of whether a particular external assistant is currently working.
