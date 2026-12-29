# Linked card actions

On a Wall card, open **Linked card actions** to create a directional relation to another Wall card. A relation says *when this source card newly meets these conditions, and the target currently meets its conditions, apply these actions*. Paste the other card's ID or Wall URL; direction can be incoming or outgoing.

The rule is a small text document. For example, this waits for a successful prerequisite before putting a still-blocked dependent into the inbox:

```
if
 - Source: Status(done) AND checks:passed AND NOT outcome:failed
 - Target: Status(blocked) AND NOT hold
then
 - Target.SetStatus(inbox)
 - Target.AddLabel(ready)
```

Each bullet in the `if` section belongs to either the source or target and combines with other bullets using AND. Individual queries use exact workflow labels, `Label(name)`, `Status(done)`, AND, OR, NOT and parentheses, just as queue filters use Boolean expressions. Source and target conditions are deliberately separate: only a source transition triggers the rule. Search-only fields such as Link.Host are rejected; these conditions describe the in-transaction card state.

`Status(skipped)` means a whole-discussion waiver authorized by the owner. It does not match `Status(done)`. Use an explicit `Source: Status(skipped)` condition only for an alternative route that may proceed without the waived work. A skipped individual comment is not a whole-card status change; the discussion remains unresolved until its distinct overall outcome is independently verified and the owner confirms completion with a reason.


The `then` section supports `Target.SetStatus(status)`, `Target.SetNextActor(owner|assigned_agent|none)`, `Target.StatusReason("reason")`, `Target.AddLabel(name)` and `Target.RemoveLabel(name)`. A scoped agent can route only its own eligible assignment. To unblock an agent evaluation rather than the owner, set the dependent blocked, use the example above and add `- Target.SetNextActor(assigned_agent)` to the then section. Only after independently evaluating the result should the agent route a genuine owner action. Creating a rule does not replay an already satisfied source. Each rule has one source; a single-source rule is not an all-prerequisite barrier. Use ordinary labels and collections for broad grouping. These actions are explicit and typed; commands, access grants and external writes are not actions. A line-numbered error identifies invalid rules. Existing structured rules retain their semantics and are displayed in the equivalent text format.

- Workflow labels are **not access tags**. They are ordinary exact card metadata, including strings such as `outcome:failed`. Creating, removing, or matching such a label does not change visibility. Access tags remain separate even if their strings coincide.
- An agent-triggered action can run only if both cards remain in that agent's current exact scope. The owner can configure and run cross-scope relations. Agents with current write grants covering both endpoints can create scoped rules and disable their own rules; read-only grants cannot mutate rules.
- Adding a rule does not replay old events or automatically change an already eligible card. A later false-to-true condition transition is required. The target condition is checked at that time; a skipped action does not automatically retry merely because the target later changes.
- Relations may form acyclic chains. For several prerequisites on separate cards, configure each completion to add a distinct label to a checklist card and each reopening to remove it. Then configure the checklist's all-label condition to unblock the dependent card. A separate failed label can be excluded with the none condition. Cycles are rejected.
- Disable a rule to prevent future runs; its last outcome remains visible to the owner. Edit a rule to atomically disable the old version and create a replacement, keeping its history. Rule outcomes and resulting card metadata changes are committed together with the initiating update; conditional/update-event replay does not repeat a committed action.

A failed, skipped, not-planned or reopened predecessor is not successful completion. Use a separate rule for the desired fallback, such as adding `review:required` while preserving the blocked state. Do not override a deliberate owner move.

Use [external resource actions](resources.md) for provider checks. URLs alone are references; scoped agent reports do not trigger mappings until independently confirmed by the owner. External rules are not ordinary linked-card rules. The application does not run external writes or infer that every closure is successful.


### Agent-authored rules

An agent with a current write grant covering both cards may register a rule via MCP, including expected revisions of both endpoints and a stable creation event ID. The owner can see the creator and disable the rule at any time. The agent may disable its own rule while its write grant still covers both cards. An owner explicitly replacing an agent rule creates a new owner-authored rule and retains the disabled original audit history.

Rules only mutate workflow status and labels, never access tags or external resources. The initiating agent, the creator of a rule and all agents earlier in a cascade must retain write grants covering both endpoints at each transition. Revocation, a downgrade to read-only or changed access tags can cause a rule to record a scope-denied outcome. Restoring a grant does not replay a previous transition; only a later false-to-true change is eligible. Identical creation retries return the existing rule (even if disabled), and a different payload with the same event ID conflicts. This keeps a durable rule from becoming a permanent delegated credential.

### Declarative prerequisite groups

Use the existing card create/update or batch operation with a typed `prerequisites` field when a discussion genuinely depends on multiple steps. For example, on an existing target:

```json
{"id":"TARGET","expected_revision":12,"event_id":"dependencies:target:v1","prerequisites":{"operation":"create","all":[{"id":"SOURCE1","expected_revision":8},{"id":"SOURCE2","expected_revision":3,"accept_skipped":true}],"on_success":{"status":"inbox","next_actor":"assigned_agent"}}}
```

The compiler stores ordinary linked edges with a shared group identity and action. It checks every endpoint's grant/revision and graph cycle before committing. All members must satisfy their current conditions. A skipped card is not successful completion unless the declaration explicitly permits that waiver for that member. Already-satisfied prerequisites do not introduce a spurious blocked interval. The target is released to the declared actor, never marked done by the group.

The discussion readback contains group ID, member rule IDs, canonical URLs, current status, matched conditions and release/override history indicators. Member rules in the granular view are the same edges. An owner may customize a member's condition in the rule editor; shared action changes require a group replacement. Use `operation:"replace"` with `group_id`, complete membership and current revisions, or `operation:"clear"` to remove that group only. Clearing leaves the current workflow status alone; choose a route explicitly. Omission preserves rules. For creation, use the stable external identity and event ID (batch uses its item receipt). Manual state/assignment changes invalidate pending release, and source reopening after release shows review evidence without undoing the dependent's independent work. A standard reference URL is not a dependency.
