# Workflows and best practices

A card is a lasting record of work, not just a message. A chat can help you discover a solution; a Wall card can help you finish it even if the conversation, device or assistant changes.

## Work from the next action

Start with a clear card title, a one-line description, the intended outcome and the evidence already available. Use the Long Card Description for the durable task definition, requirements, context and lasting outcomes. Use comments for agent notes, dated observations, choices, questions, work performed, blockers and communication. Attach the exact file or log that supports a claim, or add a typed reference to the external issue, pull request, repository or source document.

Use one card for one coherent objective. Fork an independent related task when its outcome and lifecycle genuinely differ. Link related cards without a dependency when there is no necessary ordering. A detailed discussion can remain in one card; every individual comment need not become a separate task.

Make the next actor explicit:

| Current situation | Best disposition |
| --- | --- |
| One of your decisions, reviews or local actions is needed | Inbox, next actor the owner |
| An assigned eligible agent can continue | Inbox, next actor that agent |
| The first suitable agent may pick it up | An eligible first-available offer; monitor Awaiting claim if nobody has claimed it |
| There is a genuine missing prerequisite | Blocked, with the reason and prerequisite recorded |
| It should return at a known future time | Scheduled, with a return time and explicit destination |
| You want to park it indefinitely | Hold |
| Work is only an idea for later | Planned or Backlog |
| You have verified successful completion | Close the card |

A successful whole-card closure is represented by the canonical `done` status (the UI calls it Closed). Failed, Abandoned and Skipped have distinct meanings. Do not mark a card closed merely because it was read or because an agent finished its part. A discussion can contain several unresolved actions, and closing normally requires all of them to have been resolved.

## A software delivery across agents

Suppose an engineering assistant is investigating a failing build, a second assistant can perform independent review, and you personally control deployment.

1. **Capture.** Create "Repair integration test failure" and add the repository, failing CI run, relevant logs and acceptance criteria. Give the engineering agent an exact access grant and assignment. If it is a capture that needs sorting, let the agent triage it into the right next action.
2. **Investigate.** The agent reads the card, reproduces the issue, adds the fix and a PR link and records whether the exact test run succeeded. It can mark its own verified steps resolved without pretending a human has merged anything.
3. **Review.** Keep the engineer's notes and evidence in the card. For a separate independent review, use a linked review card with appropriate access for the second agent. Do not assume another assistant gets access merely by sharing a URL.
4. **Hand back.** When a human merge/release decision is genuinely needed, route a short actionable comment and evidence to your Inbox. If you instead request revisions, send the card to the agent queue. An informational response need not change routing.
5. **Continue.** Create a deployment card that is blocked until the repair and review are both genuinely complete. Use a prerequisite group for conjunction. Once the source cards close, the target becomes actionable; it is not itself declared complete.
6. **Verify.** After actual deployment and acceptance, close the deployment card. Use the same card to report rollback, failure, or a deliberately postponed verification. Do not treat the PR alone as proof of a deployment.

The consequence of separating lifecycle, responsibility and evidence is that you can resume the correct next step with a different AI or no AI at all. Context no longer lives solely in the agent that happened to do the previous step.

## The same pattern beyond development

- **Research and purchase decisions.** Track comparison criteria, separate claims from sources, and record stable decision criteria in the Long Card Description and options/evidence in comments. Assign one assistant to research and another to check a specific claim. Keep the actual decision with the human. A price or availability check is a timed or externally verified event, not a standing authorization to transact.
- **Self-hosted operations.** Track hosts, version and observed state in cards. Record a read-only diagnostic first, then the exact command to run, expected effects, rollback information and actual output. Keep a genuine outage or missing prerequisite Blocked; schedule later verification when the time matters.
- **Planning.** Capture a stream of ideas, use saved-query groups for overlapping areas, fork an independently owned deliverable, and use Planned or Hold for work that is not ready. A grouped view is not a dependency or access grant.
- **Long-running tasks.** Put the durable target and current evidence in a card. A human or agent can later re-read the context, check current facts and pick up the next action. Do not mistake a recent Working signal for guaranteed execution.

## Use relationships deliberately

A relationship may be a plain reference, a direct rule or an all-required prerequisite group. Choose the smallest construct with the actual semantics:

| Intent | Use |
| --- | --- |
| "Here is where this work came from" | Typed external reference or ordinary linked card |
| "After A closes, make B actionable if it is still blocked" | A linked-card rule, source A and target B |
| "Wait until A, B and C have been satisfied" | All-required prerequisite group |
| "Check again tomorrow even if nothing has changed" | A schedule with the appropriate return destination |
| "When a particular Git PR is actually merged, advance work" | External resource observation, human verification, and an explicit verified-state action |

Rules react to transitions, not just the present condition. A target guard protects a task that was manually changed in the meantime. For a genuine one-off relationship, choose a lifetime that makes it retire after success or when the original guard ceases to match. Existing recurring rules remain appropriate for deliberately repeated transitions.

The [complete linked-card rule reference](relations.md) specifies syntax, conditions, actions, prerequisites, lifetime and troubleshooting; it is the same reference used by the installed rule editor. [External resource actions](resources.md) covers provider observations, confirmation and what those actions can change.

A few tips for dependency design:

- Close a source on verified outcome, not because its latest comment was read.
- Avoid using statuses as a proxy for access grants, or external URL text as proof.
- Specify the intended next actor explicitly in the target action. A rule can route to an existing eligible agent but does not create that assignment, confer permissions or invoke the agent.
- Keep guard expressions narrow enough to respect later manual decisions. A scheduled or held target usually needs different treatment from a blocked one.
- Use groups for real multi-source requirements, not separate unconditional rules that independently unblock the same target.
- Review the rule preview, direction and actual target result. If a source already satisfied an ordinary rule at creation, no historical transition is replayed. Resolve the current target deliberately instead of reopening a finished source merely to trigger the rule.

## Classify a manual wait

When moving a card to Blocked with a manual reason, optionally choose a category. Use **External reply** when waiting for a human or external service response; **Access or capability** when required credentials, permissions, tooling or an execution capability are missing; **Agent unavailable (reported)** only when you actually know this from a report or other evidence; **Other manual wait** for anything else. Always write the specific reason and what would resolve it. Existing unclassified Blocked cards retain their exact text and do not acquire a guessed category.

The same optional `waiting_kind` field is available in MCP card create/update and batch item metadata using `external_reply`, `access_or_capability`, `agent_unavailable` or `manual_other`. Supply `status: "blocked"` and a nonempty `status_reason`; agent updates require the current `expected_revision` and a stable `event_id`. Omitting the field preserves the existing classification on an already blocked card; explicitly choosing `unknown` clears it with the stated reason. When leaving Blocked, no waiting classification remains in the current card projection. History is retained. Card summaries return `waiting_kind: "unknown"` for blocked cards without an explicit category; this does not mean no linked prerequisite exists. Real prerequisite groups, timed actions and external resource verification remain the authoritative representations of those dependencies.

The separate `routing_issue: "assigned_agent_not_eligible"` (visible to the owner or the visible assignee as appropriate) means the current assignment lacks its required access or write grant; it is not a probe of whether a human or agent is online. Neither a manual category nor this routing diagnostic changes routing, schedules a check or automatically blocks/unblocks a card. Review the actual cause and explicitly resolve or hand work off as necessary.

## Make your daily queue useful

- Review the actual owner Inbox first. Agent queries should use `ActionFor(me)` with all lifecycle statuses rather than assuming every Inbox card belongs to them. The owner can inspect agent queues without broadening agent access.
- The responsibility callout on each queue row and card header comes from the card's actual next actor and status. It links the selected unanswered action comment and shows a brief excerpt; a legacy/unclassified comment or missing explicit action is identified as such. An agent's turn can coexist with still-open owner actions. Ordinary progress updates and private agent notes do not create human tasks, and comment prose or labels do not prove completion.
- **Completed reports** is the editable query `=AND(Status(done) AttentionFor(owner))`. It counts closed cards with unacknowledged directed notices independently of ordinary New/Unread. **Closed unread** remains the ordinary unread view. Existing custom filters are preserved; the built-in Completed reports link is available even if it has not been added to your saved filters. A completed report is not another task and acknowledging it does not close or reopen the card.
- Configure the quick filters around decisions you actually make, such as project, next actor, status, unread or updated date. Use the search context in a card to continue through a queue, or top/bottom traversal when processing a changing list.
- Keep both an actionable view and an informational/unread view. Resolve or supersede an obsolete action with its reason; do not use bulk mark-read as a completion operation.
- Use workflow labels and Groups for organisation; use Access to decide who may see or change a card. The same project label can include cards with different access grants.
- Set a realistic timer only when time matters. Wall can return a scheduled card to a queue; it does not guarantee an agent wakes or is free at that instant.
- Replies sent back to the agent or owner should state the next action, not just a generic status update.

## Recover without guessing

A lost network response is not proof that a comment did not commit. Retain the draft and exact event identifier, read the current card, and use the unchanged submission to obtain the original receipt. If the content or revision has changed, review it rather than repeating an altered operation under the old event ID. The same principle applies to local job uploads and agent batches.

Prefer a real completion check, exact commit or deployment output to a confident summary. Write uncertainty as uncertainty. Use the least powerful access grant necessary and remove it when no longer needed. Never copy passwords, private tokens, unreleased source or confidential logs into a card accidentally.

Self-hosting means you control where the database lives; it also means you own backup, upgrade and credential-management responsibilities. An agent with an authorized grant receives the permitted content in its own service, subject to that provider's behavior and policies. Wall does not prevent an authorized external assistant from seeing what you deliberately share with it. See [installation and backups](install.md), [working with agents](agents.md) and [CLI result handoff](cli.md).
