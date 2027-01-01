# Linked card rules

A rule connects two Wall cards. When the **source** newly meets its conditions, Wall checks the **target** and applies the requested action if its guard also matches. Use rules for a real dependency, not simply to link related information.

## Getting started

1. Open the card's **Rules** tab (linked card actions).
2. Choose whether the other card is the prerequisite or the dependent. Select the other card by its Wall ID or URL, or use the search picker if available.
3. Write or edit a rule. Templates populate the same rule text as the editor; they do not create a separate kind of action. A new template starts with an explicit one-application expiry. You can choose a different lifetime, including Repeats. Editing an existing rule or switching templates preserves its chosen expiry.
4. Check the direction, source condition, target guard and destination before saving. A newly saved rule does not run on historical events.
5. Inspect the rule's current conditions and last outcome. Disable or replace it if the dependency changes.

For example, if a prerequisite succeeds, return a dependent that is *still blocked* to the owner's inbox. Use this only if the owner actually has the next action.

```wall-rule
if
 - Source: Status(done)
 - Target: Status(blocked)
then
 - Target.SetStatus(inbox)
 - Target.SetNextActor(owner)
```

The source must change from not matching to matching. If it was already Done when the rule was saved, the rule is not replayed. If the target was manually moved out of Blocked, the target guard prevents the action from undoing that change. A target change by itself does not trigger or retry the rule.

## Condition reference

The `if` section requires at least one `- Source: ...` line. Add zero or more `- Target: ...` lines to protect the dependent. All lines for a given endpoint are combined with AND; each line may contain a Boolean expression.

| Expression | Meaning |
| --- | --- |
| `Status(blocked)` | The card's current workflow status is Blocked |
| `Label(review:required)` | The card has this exact workflow label |
| `review:required` | The same exact label test |
| `Status(blocked) OR Status(scheduled)` | Either status matches |
| `checks:passed AND NOT outcome:failed` | Both conditions must hold |
| `(ready OR verified) AND NOT archived` | Group alternatives before applying exclusion |
| `Label("AND")` | Match a literal label named AND, not an operator |

Use infix operators: NOT binds most tightly, then AND, then OR. Parentheses override that order. Include an explicit AND between adjacent terms on one line. Do not use the queue's leading `=` or functional forms such as `OR(Status(blocked) Status(scheduled))` in a rule.
The keywords `if`, `then`, `Source`, `Target`, function names and Boolean operators are case-insensitive. Status values are lowercase and labels are exact, case-sensitive strings. A label may contain letters, digits and `_.:/@+-` (1–96 characters, starting with a letter or digit). Double quotes allow literal names that collide with keywords.

The recognized statuses are:

| Value | Meaning |
| --- | --- |
| `inbox` | Ready for the next actor |
| `blocked` | Waiting for an unresolved prerequisite |
| `scheduled` | Waiting for a fixed timed action |
| `hold` | Owner-directed indefinite parking |
| `planned`, `backlog` | Future work, not current action |
| `done` | Verified successful outcome |
| `abandoned`, `failed`, `skipped` | Distinct owner-directed terminal outcomes |

The older `deferred` value means `hold`, not a fixed scheduled date. Skipped is a whole-discussion waiver, not success. An individually skipped comment is separate from card status.

Conditions are intentionally limited to status and workflow labels. Access tags, text and whole-word search predicates, links (including `Link.Host`), read state, assignments and other search-only fields cannot be evaluated in a rule. Workflow labels do not grant access; matching or changing them cannot expose cards.

## Action reference

After `then`, enter at least one typed target action:

| Action | Effect |
| --- | --- |
| `Target.SetStatus(inbox)` | Set the target's workflow status |
| `Target.SetNextActor(owner)` | Route the target to its owner's work queue when Inbox |
| `Target.SetNextActor(assigned_agent)` | Route the target to its existing eligible assigned agent when Inbox |
| `Target.SetNextActor(none)` | Record no actionable destination |
| `Target.StatusReason("Waiting for approval")` | Supply a reason with a status action |
| `Target.AddLabel(ready)` | Add an exact workflow label |
| `Target.RemoveLabel(waiting)` | Remove an exact workflow label |

Use status and next actor together whenever the desired destination is important. Inbox alone is a lifecycle state, not a choice of person. Omitting the next actor ordinarily preserves its current routing. Assigned-agent routing requires a real eligible assignment, never an access tag. An agent may explicitly route only its own eligible assigned work.

Set each status, next actor and reason at most once. A reason requires a status action and must be quoted; a reason is mandatory when setting an owner-authorized abandoned, failed or skipped status. Do not both add and remove the same label. Normal workflow guards still apply: Hold or terminal cards require appropriate explicit reopening, and Done must not bypass unresolved actions or skipped-step safeguards. A status action cannot create a timer: use scheduling to set a fixed date and return action. Rules do not execute commands, modify access grants, or call external services.

## Examples

### Release a dependent for agent evaluation

Use this when an assigned agent will independently check the prerequisite, rather than opening an owner action immediately.

```wall-rule
if
 - Source: Status(done) AND Label(checks:passed)
 - Target: Status(blocked) AND NOT Label(manual:hold)
then
 - Target.SetStatus(inbox)
 - Target.SetNextActor(assigned_agent)
 - Target.AddLabel(ready)
 - Target.RemoveLabel(waiting)
```

### Record a waiver for review without claiming success

```wall-rule
if
 - Source: Status(skipped)
 - Target: Status(blocked) OR Status(scheduled)
then
 - Target.AddLabel(review:required)
```

Here the alternative guard matches either Blocked or Scheduled. The label-only action leaves status, next actor and any current timer unchanged. If you set a scheduled target's status to Inbox instead, that is an explicit workflow change which cancels its pending timer; do so only when the prerequisite really justifies it.

### Real blocker with a reason

```wall-rule
if
 - Source: Status(failed)
 - Target: Status(inbox) AND NOT Label(manual:hold)
then
 - Target.SetStatus(blocked)
 - Target.StatusReason("Prerequisite failed; review alternatives")
 - Target.AddLabel(review:required)
```

A failed, skipped, abandoned or reopened source is not successful completion. Do not reopen a source just to fire a rule. If it was already complete, verify evidence independently and explicitly update the dependent where appropriate.

## Validation and troubleshooting

- A line-numbered invalid-query error usually means a missing operator, bad parentheses, unsupported field, invalid status value or keyword used as an unquoted label. The editor accepts one endpoint per condition bullet.
- If adding a rule loses its save confirmation, keep the editor open and retry the unchanged submission. Wall returns the original committed rule rather than creating another. If you changed the submission after a possible commit, review the current rules before starting a fresh one.
- Invalid or conflicting actions are rejected before saving. Rule source and target must differ, and cycles are not permitted. Editing atomically disables the old rule and creates a replacement; prior history remains visible.
- If the conditions are already met at creation, nothing happens. If the source later newly matches but the target guard is false, no action runs; changing the target later does not replay the earlier event.
- A current write grant must cover both endpoints for agent-authored rules and initiating agent changes. Grants are checked again while running; a revoked/downgraded grant may yield a scope-denied outcome. The owner may configure rules across their own cards.
- A single-source rule is not an all-prerequisite barrier. Use a declarative prerequisite group when the dependent needs several cards to complete. Do not mark the dependent Done merely because its prerequisites succeeded.
- External URLs are references, not verified triggers. Use [external resource actions](resources.md) for provider evidence instead. They have a different event gate but the same typed target action grammar.

Rules and actions are bounded: rule text at most 24,000 UTF-8 bytes, at most 256 lines; each condition expression at most 8,192 bytes and 256 tokens, with bounded nesting. Use a short readable rule rather than a long expression that obscures intent.

## Agent-authored rules

An agent with a current write grant covering both cards may register a rule via MCP, including expected revisions of both endpoints and a stable creation event ID. The owner can see the creator and disable the rule at any time. The agent may disable its own rule while its write grant still covers both cards. An owner explicitly replacing an agent rule creates a new owner-authored rule and retains the disabled original audit history.

Rules only mutate workflow status, next actor and labels, never access tags or external resources. The initiating agent, the creator of a rule and all agents earlier in a cascade must retain write grants covering both endpoints at each transition. Revocation, a downgrade to read-only or changed access tags can cause a rule to record a scope-denied outcome. Restoring a grant does not replay a previous transition; only a later false-to-true change is eligible. Identical creation retries return the existing rule (even if disabled), and a different payload with the same event ID conflicts. This keeps a durable rule from becoming a permanent delegated credential.

## Declarative prerequisite groups

Use the existing card create/update or batch operation with a typed `prerequisites` field when a discussion genuinely depends on multiple steps. For example, on an existing target:

```json
{"id":"TARGET","expected_revision":12,"event_id":"dependencies:target:v1","prerequisites":{"operation":"create","all":[{"id":"SOURCE1","expected_revision":8},{"id":"SOURCE2","expected_revision":3,"accept_skipped":true}],"on_success":{"status":"inbox","next_actor":"assigned_agent"}}}
```

The compiler stores ordinary linked edges with a shared group identity and action. It checks every endpoint's grant/revision and graph cycle before committing. All members must satisfy their current conditions. A skipped card is not successful completion unless the declaration explicitly permits that waiver for that member. Already-satisfied prerequisites do not introduce a spurious blocked interval. The target is released to the declared actor, never marked done by the group.

The discussion readback contains group ID, member rule IDs, canonical URLs, current status, matched conditions and release/override history indicators. Member rules in the granular view are the same edges. An owner may customize a member's condition in the rule editor; shared action changes require a group replacement. Use `operation:"replace"` with `group_id`, complete membership and current revisions, or `operation:"clear"` to remove that group only. Clearing leaves the current workflow status alone; choose a route explicitly. Omission preserves rules. For creation, use the stable external identity and event ID (batch uses its item receipt). Manual state/assignment changes invalidate pending release, and source reopening after release shows review evidence without undoing the dependent's independent work. A standard reference URL is not a dependency.

## Rule lifetime and expiry

The trigger and conditions decide whether an action is eligible; the lifetime decides whether the rule is still enabled. A temporarily false condition does not disable a rule. A later matching source transition may fire an enabled rule. An expired rule never automatically reactivates. Disabled is a separate, manual state.

New dependency templates explicitly include `AppliedCount() >= 1` (Once). Choose Repeats for a deliberately recurring rule; a manually authored rule without an expiry clause remains recurring. Existing saved rules keep their original behavior, and editing conditions or a template does not silently change its lifetime. There is no migration for the applied count: it comes from the existing committed run history for the current rule ID. Replacing a rule creates a new generation with its own count; earlier history remains accessible.

### Optional automatic invalidation

To permanently retire a rule, add an optional expiry (`invalidate`) section after `then`:

```wall-rule
if
 - Source: Status(done)
 - Target: Status(blocked)
then
 - Target.SetStatus(inbox)
invalidate
 - Target.NoLongerMatches()
```

The rule's own successful change from blocked to Inbox applies the action and then expires the rule in the same transaction. Guard loss is a true-to-false transition, not simply a test that the target is currently false. For example, a target initially not matching can later become eligible; it is not expired just because the initial guard is false.

Other expiry clauses:

| Clause | Meaning |
| --- | --- |
| `AppliedCount() >= 1` | Once: expire after the first committed successful changed action |
| `AppliedCount() >= 3` | Expire after three such applications |
| `AfterApplied()` | Compatible spelling of once; old rules are unchanged |
| `Source.NoLongerMatches()` | Source guard transitions from true to false |
| `Target.NoLongerMatches()` | Target guard transitions from true to false |
| `Source: Status(failed)` | Additional source predicate newly matches |
| `Target: Label(cancelled)` | Additional target predicate newly matches |

Only a positive integer threshold with `>=` is supported. No-op/unchanged, guard denial, scope denial, rejected action, rolled-back transactions and event replays do not consume applications. Count one committed changed action, even if the action changes several labels/fields. The count is evaluated after recording the successful action, before cascading; both the run and expiry commit atomically. Owner and authorized creator see the count and last outcome; counts are not shared with other agents. No separate scheduler, arbitrary time condition, or automatic rearm is implied.

Multiple expiry clauses are alternatives (OR), and within an endpoint query use the existing Boolean operators. For a two-use dependency which also expires when a cancellation label newly appears:

```wall-rule
if
 - Source: Status(done)
 - Target: Status(blocked)
then
 - Target.SetStatus(inbox)
 - Target.SetNextActor(assigned_agent)
invalidate
 - AppliedCount() >= 2
 - Target: Label(cancelled)
```

An already-false guard or already-true alternate query at creation is not an event. A target guard changing without a source event does not retroactively fire the action. Guard-loss clauses require a nonempty corresponding guard. Revoked or out-of-scope rules cannot mutate or expire via an unauthorized event. Prerequisite group members cannot expire independently because this would compromise all-required prerequisites; the group itself has a shared one-time release barrier. External resource state actions retain their own documented verified-state trigger. The original rule and run history remain, with expiry time, reason and triggering revision; later conditions never re-enable it.

## Incoming signed action webhooks

An action callback is a target-only rule triggered by a signed HTTP delivery, not an external resource observation. It uses the same checked status, next-actor and workflow-label actions. Register one from the card's Rules tab or `wall_create_action_webhook` after reviewing `wall_validate_action_webhook`. Example:

```wall-webhook-rule
when
 - Webhook()
if
 - Target: Status(blocked)
then
 - Target.SetStatus(inbox)
 - Target.SetNextActor(assigned_agent)
invalidate
 - AppliedCount() >= 1
```

`Webhook()` is unbound only at creation. Wall atomically allocates a rule ID and opaque hook ID, stores the guard and action and issues the callback URL and a 32-byte hex signing key. The canonical stored DSL names the bound hook. Validation allocates nothing. Agents must have the current write grant and assignment required by the action. Owner authorization does not bypass ordinary workflow guards. The secret is shown once (save it to the external sender's protected credential store). Retrying the creation with its stable event ID returns the same URL, not its key. If the secret was lost, revoke the callback and create a new one. Do not post keys or signing headers in comments or logs. The database and its backups contain secret verification material and must remain private.

A webhook has an explicit finite expiry (up to 365 days). The rule definition is immutable after issue; revoke and recreate to change the action or scope. The callback display label and active expiry can be edited from Rules or `wall_update_action_webhook` using its current metadata revision. Expired, invalidated and revoked credentials cannot be revived. MCP creation optionally accepts an existing `rule_id` belonging to that same creator, exact card and identical immutable definition to issue another independent hook. The hooks share the rule lifetime and applied count, but each has its own key, URL, expiry, revocation and delivery-ID namespace. The Rules tab and `wall_list_action_webhooks` show IDs, definitions, expiry, applied count and recent authenticated receipts. Registration begins as not observed and changes to authenticated delivery observed only when a valid delivery is recorded; Wall does not pretend to verify the external system’s registration. Revocation retains history. Target-only invalidation clauses are supported, including `Target.NoLongerMatches()` and `AppliedCount() >= N`. Invalidated rules cannot apply again; identical, freshly signed delivery retries can recover their receipt until the credential expires or is revoked. Applied count counts only successful changed mutations, not repeated, rejected or no-op events. Existing source rules have the explicit database default `source_becomes_matching`; advance textual clients may use `when` followed by `- Source.BecomesMatching()`. Ordinary linked-card editing continues to accept implicit syntax. Group members still observe both matching and losing transitions to recalculate their barrier, not independent release actions.

### Wire contract (generic action only)

Send `POST` to the issued URL, using headers `X-Wall-Timestamp` (canonical Unix seconds), `X-Wall-Delivery` (stable identifier, 1–160 printable ASCII letters, digits, `.`, `_`, `:`, `-`), `X-Wall-Signature` (lowercase hexadecimal HMAC-SHA256). The five-minute freshness window allows clock skew. Canonical signature input is UTF-8, with newline separators and no trailing newline:

```text
wall-action-v1
POST
<exact URL path, including /t/tenant if issued>
<timestamp header>
<delivery header>
<lowercase SHA256 hex of exact raw body bytes>
```

Use the decoded 32-byte key, not the literal hexadecimal text, as the HMAC key. No query string is accepted. Body is a JSON object at most 4096 bytes: `{}` or optional `expected_revision` (current Wall card revision) and `evidence_url` (HTTPS, no query, fragment or user info). The request cannot supply a status, target, route, action or rule. The target's guard and current scoped authority are evaluated inside the same database transaction as action, cascade and receipt. A stale supplied revision or guard mismatch is a recorded outcome, not a deferred action. A new delivery must have a new stable ID; exact retry with the same raw body and fresh signature returns the existing receipt, while reusing an ID for a different body returns 409. Unauthorized, expired or revoked credentials return a generic 401. Authenticated receipts contain delivery ID, outcome, guard result, card revision, card status, applied count and optional evidence. Keep evidence URLs free of credentials or private tokens. A successful HTTP 200 does not imply an action changed the card; inspect `outcome`.

For example, using only a synthetic key with Go's standard HMAC implementation, sign the path and body as shown in the native `TestActionWebhookHTTPAndMCP` fixture. The external sender may be any authorized script capable of this format. GitHub/GitLab-native signed delivery formats and immediate external-resource verification checks are separate integrations, not implicitly supported by this generic callback. No credentials for those providers are required merely to create a Wall generic action webhook.

### Compatibility

The migration adds typed trigger rows for existing linked rules without rebuilding their definitions or replaying events, and retains rule/group IDs, invalidation state, applied-count history, timed actions and resource observations. Action callbacks do not fabricate a source card and do not alter existing schedules or resource verification. Scheduling and provider-specific wake-up triggers can share the typed trigger model in a later migration; do not change their current semantics or retire their physical state until separately verified.
