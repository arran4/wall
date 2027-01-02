# MCP tools and access model

Register an agent using the owner's Agents page. Give it the minimum exact tags that it needs, e.g. `project:example`. Store the displayed token privately. Send every request to `https://wall.example.com/mcp` with `Authorization: Bearer <agent-token>` using an MCP Streamable HTTP client. This is stateless JSON response transport; clients should disable standalone SSE if they require that connection. The endpoint validates the bearer token for every request and rejects foreign browser origins. OAuth clients may instead use the authorization flow below.

On **Agents**, choose existing access tags or create new exact tags; workflow labels never grant access. Direct bearer agents may be read-only or read/write. Editing a registered agent changes its display name, exact tags and permissions without changing its ID or rewriting historical attribution. Comments and the Agents page use the current descriptive name (for example, Gemini without an OAuth prefix); expand Agent ID to copy the stable identifier. Names and access tags do not identify or authorize a principal; use the stored ID to distinguish duplicate names. Tag or permission changes invalidate that agent's activity cursor. OAuth grants can be narrowed immediately; reconnect through the authorization flow to obtain additional OAuth permissions. Choose a primary access tag independently from the display name. It must be among the current exact grants, does not change access or assignments, and is cleared if its grant is removed; an account-wide tag rename updates the preference. A sole grant is inferred automatically; multiple grants without a preference have no primary. Revoked agents with retained history cannot be removed. An unused, revoked agent can be removed explicitly after the server rechecks its references.

## Compact work-session bootstrap

Start an agent session with `wall_get_guidance {"format":"compact"}` and poll `wall_get_work_queue {}`. This replaces three separate queue calls with one bounded read-only response: your actionable Inbox, active assigned capture/triage and eligible first-available offers. The same card may appear in actionable and capture; complete triage first, and never work on it twice. The result contains IDs, canonical URLs, current revisions, status, next actor, updated time, waiting reason, explicit waiting_kind (unknown for unclassified Blocked), due time and scoped routing_issue where present, but not discussion contents. Read the complete scoped card before acting, and claim offers with current revision and stable event ID; listing never claims or acknowledges any card.

Default limit is 20 cards **per view**, maximum 50. Each view with further results has its own `next_offset`; supply the corresponding `actionable_offset`, `capture_offset`, `claimable_offset`, `blocked_offset` or `scheduled_offset`. Offset pages are current live sorted results, not a frozen snapshot. Occasional separate review may use `{"include_waiting":true}` for your own assigned Blocked and Scheduled cards, not an actionable queue. Read-only agents have `write_available:false` and no claimable offers; an ineligible own assignment diagnostic is separate from its recorded waiting condition and never reveals another agent’s eligibility. The existing advanced list queries remain available, including capture outside the active Inbox.

Compact guidance returns versioned basic workflow, exact shared owner additions, current allowed tags, canonical effective revision and discoverable topic IDs. Retrieve one topic with `wall_get_guidance {"format":"topic","topic":"waiting"}`; it returns the matching verbatim sections from full guidance, not a separate copy. Full guidance and no-argument `wall_get_guidance {}` retain their previous response. All operations and authorization checks remain available; there is no new permission.

## Triage assignments

An owner can capture a new card and assign it to a registered agent. The owner chooses an exact tag that the assignee is already authorized to access. Other agents granted the same tag can see the card, but assignment identity is separate and is visible only to the owner and assignee. Assigning never creates credentials or invokes an external AI service.

At each work session or poll, agents should check both `wall_list_cards` with `{"status":"all","search":"ActionFor(me)"}` and `{"status":"all","triage_pending":true}`, then pick up eligible work without waiting for an owner prompt. `{"status":"all","assigned":true}` lists all assignments to themselves. Read the current card, previous comments and accessible source evidence. If a genuine owner decision or specific missing fact remains, append one unresolved actionable question using `kind=action`, `next_actor=owner`, current `expected_revision` and stable `event_id` atomically; never infer completion, repeat a pending question, or send known CI/dependency/waiting work back to the owner. Review the full post and guidance, reconcile the task, then use the current revision with `wall_complete_triage` once triage is complete. This does not mark the card done. Read-only agents can see the assignment but need an authorized write-capable connection or owner action to complete triage. The owner can reassign or clear an assignment, without silently removing existing access tags.

When the owner directly sends a card URL with a request or update, read the card and call `wall_accept_card` with the current revision and a stable event ID before starting. It can accept a writable unassigned inbox card or your own existing eligible assignment. It never adds access tags, steals an assignment, claims a first-available offer, or bypasses a schedule. A `queued:true` receipt confirms the next actor is now you. If unresolved owner/legacy steps remain, assignment is recorded but routing is preserved, with `owner_actions_pending` in the receipt. Verify any actual owner response before resolving such steps and routing the remaining work. A stale receipt cannot restore prior ownership. Do not use this operation to sweep shared cards. CLI append and job-result grants cannot accept cards.

### Optional recent agent activity

`wall_card_activity` begins, renews or ends an optional Working signal without changing status or assignment. Begin: `{"id":"<card>","operation":"begin","expected_revision":42,"event_id":"begin-work"}`. Default 20 minutes; set `minutes` between 1 and 30. Renew or end with the returned `generation` and a fresh stable `event_id`, omitting `expected_revision`. Renew cannot revive expired/replaced/invalidated generations. Only the current eligible assigned agent can begin or renew while its card is in its unscheduled agent inbox. Handoff, terminal/blocking status, assignment or scope revocation invalidate a lease; expiry leaves routing untouched. Exact retries do not reacquire activity. Use `Working()` in card search for current leases; owner sees active leases, agents see only their own. The browser displays last confirmed activity in the account timezone. No mandatory heartbeat. This is recent activity, not proof of continuous execution. You may bind an existing active generation when issuing an append-only agent CLI credential (`activity_generation`). A newly committed informational CLI append can renew only that exact generation; an expired or invalidated lease does not block posting, and replay never renews twice. The receipt records `activity_renewed` if the original append renewed the lease. The CLI cannot begin, end or claim work.

## Tools

| Tool | Purpose |
| --- | --- |
| wall_identity | Current identity, allowed exact tags, optional primary_tag, base URL |
| wall_get_work_queue | One bounded read-only agent work queue with independent paging and optional assigned waiting views |
| wall_list_cards | Scoped list/search/filter by status, access tag, workflow label, external namespace/ID, unread, deferred, updated_since_ms; limit/offset pagination |
| wall_get_guidance | Read versioned built-in basics and owner-approved shared additions, with current exact access tags and optional primary_tag |
| wall_propose_guidance | Suggest installation-wide additions or amendments for owner approval (write scope) |
| wall_card_activity | Optional finite Working lease for your own eligible agent-queued card |
| wall_accept_card | Accept direct owner-directed work on a scoped unassigned or already-owned card without suppressing unresolved owner actions |
| wall_complete_triage | Mark your own assigned card as triaged, with the current card revision; does not complete or unassign the card |
| wall_get_card | Read one card, short and Long Card Descriptions (`reference`), chronological posts and image references; after_post/limit pagination |
| wall_add_card_evidence | Upload files directly to a card (without a comment) |
| wall_list_card_evidence | List visible direct and comment attachments with source provenance |
| wall_update_card_reference | Revision-checked edit of the short index description and/or Long Card Description |
| wall_list_card_reference_revisions | Newest-first short and Long Card Description revision history; before_revision/limit pagination |
| wall_apply_card_batch | Atomically apply each of up to 20 typed scoped card mutations; ordered partial outcomes and stable receipts |
| wall_upsert_card | Atomically create with a nonblank initial_post by (namespace, external ID), or return unchanged existing match |
| wall_list_timed_actions | List current and historical timer outcomes |
| wall_schedule_card | Schedule a fixed UTC instant and typed return action |
| wall_cancel_schedule | Cancel or return now using the persisted typed action |
| wall_update_card | Update title/link/status/access tags/workflow labels/deferral; omitted values remain unchanged |
| wall_list_resources | List external resource references and evidence for scoped cards |
| wall_list_due_resource_checks | List scoped references due for independent provider checks |
| wall_observe_resource | Record a revisioned agent observation or blocker; never applies a card action |
| wall_list_relations | Read active directional rules when both endpoint cards are visible; inspect canonical rule text and current condition chips |
| wall_validate_relation_rule | Validate and format if/then rule text without changing any card |
| wall_create_relation_rule | Create a scoped rule with both endpoint revisions and stable event ID (write grant required) |
| wall_disable_own_relation | Disable an agent-authored rule in current write scope |
| wall_issue_job_upload | Issue a single-job capability for one scoped card, expiring in 48 hours |
| wall_list_job_uploads | Read own grant metadata and submitted result post IDs, no token |
| wall_revoke_job_upload | Revoke own result upload grant by ID and card |
| wall_append_post | Append post (normal reply or agent-only note), optional initial done state, up to three validated base64 images |
| wall_mark_read | Advance this agent's read cursor through a post ID or latest visible post |
| wall_set_post_done | Set a visible comment's shared done state by card ID and post ID, or reopen |
| wall_fork_card | Create a separate discussion from a visible card or public comment with a stable idempotency key |
| wall_get_image | Return one visible raster image as base64 |
| wall_begin_attachment | Reserve a resumable, scoped attachment upload with expected byte count and SHA256 |
| wall_upload_attachment_chunk | Append an exact-offset bounded chunk or replay identical chunk |
| wall_attachment_upload_status | Check current progress for a staged upload |
| wall_abort_attachment | Discard your scoped unfinished upload |
| wall_get_attachment | Return a visible general attachment in bounded base64 byte ranges |

Use `wall_identity` and then `wall_list_cards` to see assigned work. Use `status:"all"` when reconciling existing external IDs (the default list is the active inbox). Indefinite Hold (legacy alias Deferred) is separate from Scheduled. Scheduled cards are excluded from actionable inbox views. Timestamps are UTC Unix milliseconds. For example:

```json
{
  "title": "Review example issue",
  "namespace": "project:example",
  "external_id": "example/repository#42",
  "tags": ["project:example"],
  "status": "inbox",
  "link": "https://example.com/issues/42"
}
```

A retry returns the same card ID; it does not replace the thread or reset status. Append a public reply with `wall_append_post` using the card ID and body; set `agent_note:true` for an owner-and-author-only note. Use `kind:action` for an actionable comment and leave it unresolved until verified completion; `kind:information` for status/progress, and `kind:summary` for a user activity summary with source_refs and a stable event ID. Information and summaries are never done. Mark an actionable step done only with evidence of the actual completed outcome. An owner can reopen a resolved comment, and a repeated event ID cannot undo their decision. Update via `wall_update_card`, not recreating the card.

To fold a completed comment, call `wall_set_post_done` with `{"id":"card-id","post_id":42,"done":true,"evidence":"Verified the requested outcome"}`. Set `done:false` to reopen it. The shared flag is separate from the immutable comment; agents may change it only for comments they can read. Completing comments, even the last action, never closes the card or changes its next actor. Explicitly close or route the card separately; read cursors remain independent.

To split work, call `wall_fork_card` with `{"id":"card-id","post_id":42,"title":"Follow-up task","request_id":"issue-42-follow-up","initial_post":"Investigate the follow-up action.","next_actor":"assigned_agent"}`. Omit `post_id` to fork the whole discussion. Use the same request ID for retries; the same actor/source/comment/request returns the existing child without resetting it. The authenticated creating agent becomes responsible, without changing access grants. The new card is an independent inbox card with exactly the source's current non-deferral tags. Posts, attachments, external links, and external IDs are not copied. The agent cannot fork private notes; the owner can create an initially untagged private-note fork through the web UI. `wall_get_card` exposes `parent` and `children` backlinks only when both endpoint cards and the source post are visible to that principal. Source URLs include the relevant comment anchor.

## Scope and security

Access is granted by **at least one exact matching tag**, not prefix matching. For an agent-created card, the external namespace must be one of its granted tags and present on the card. With wall_upsert_card, omitting namespace while providing external_id uses the current primary_tag if one exists. Omitted tags default to that one grant; an explicit tag list must include the selected tag. With multiple grants and no primary, specify namespace explicitly. For repeatable upserts pin the returned namespace (including its immutable alias after a rename) and external_id; a changed primary applies only to newly chosen defaults. Batch selectors always specify the namespace explicitly. Agent changes may not introduce ungranted access tags or remove other agents' access tags, and must preserve at least one granted tag. The owner can assign matching tags to share a card; a card with no such tag is inaccessible. Namespace is immutable. Workflow labels are ordinary card metadata, separate from access tags; matching a grant name as a label never grants visibility. Agents may update workflow labels on visible cards. Agent-only posts are visible to the author and owner only; search, read state and image access follow the same filter. No agent may administer other agents, view sessions or credentials, or alter/discard historical posts. Revocation immediately rejects the token.

MCP image inputs remain limited to PNG, JPEG and GIF, 4 MiB each, up to three per post; image dimensions are validated and images are served with a fixed raster MIME type. General attachment limits are configurable (see [installation](install.md)). `wall_get_card` returns visible browser `attachments` metadata including size, MIME and authenticated URLs. The existing `wall_get_image` tool can return a verified browser raster attachment up to 4 MiB by ID; general attachments are available through `wall_get_attachment` in byte ranges. SVG/HTML and other non-raster files are always inert downloads, never rendered inline; Wall does not fetch remote images.

To attach a PDF, log or other file to a comment through MCP, send `files: [{"name":"proof.pdf","base64":"..."}]` with `wall_append_post`, a stable `event_id` and optional comment text. General files use the configured browser attachment limits (default 256 MiB per file, no count or aggregate quota unless configured); direct MCP uploads are capped at 512 MiB combined decoded bytes, including optional image bytes. Configure the per-file ceiling up to 512 MiB; optional positive per-comment quotas remain enforced independently of the direct transfer cap. Larger aggregate uploads use the resumable protocol. The request body guard allows base64 expansion and metadata. Decoded files are privately spooled to temporary disk and hashed, rather than re-encoding complete file contents for receipts. Existing image input behavior is unchanged. The same attachment tables and private-note scope are used for browser and MCP. Retry with the same event ID and exact contents; a changed request conflicts rather than duplicating files.

Use `wall_get_attachment` with its attachment ID, optional `offset_bytes` (default 0) and `limit_bytes` (default 3 MiB; explicitly request larger ranges up to the configured direct file cap). Decode the returned base64 bytes, then repeat at `next_offset_bytes` until `eof` is true. The response includes total `size_bytes` and filename; check the full decoded size and expected checksum. Scope is rechecked for every range. For transport limits or uploads larger than the direct MCP cap, use resumable MCP uploads or the authenticated browser path; large downloads can use MCP ranges or the authenticated HTTP URL with a bearer header, never a token in the URL.

### User-run job result upload

An agent that needs a user's local job result can issue a narrow, 48-hour presigned capability without borrowing the owner's authenticated CLI credentials. Call `wall_issue_job_upload` with `{"card_id":"<exact card ID>","job_id":"deployment.20261231"}`. Choose a stable job ID of 1–120 ASCII letters, digits, periods, underscores, colons or hyphens (starting with an alphanumeric). Current issuer write and exact card scope are required. The response names the issuer, card and grant, includes issued/expiry milliseconds and absolute UTC expiry, and returns an HTTPS result URL with a **client-only fragment** containing the secret. The secret is returned once and stored as a hash. Deliver it privately to the intended script runner, not in shared posts, logs or shell arguments. Prefer the native `wall-cli job submit` command with protected grant JSON and exact hostname/card; it leaves all saved CLI login profiles untouched. See [CLI documentation](cli.md#single-job-result-submission-without-logging-in).

A supplied helper, `scripts/upload-job-result.sh`, requires POSIX sh, curl and jq. Save the private grant response JSON in a file with mode 600; put sanitized output in a local body file and optional attachments. Run:

```sh
./scripts/upload-job-result.sh https://wall.example.com "$HOME/tmp/private-grant.json" "$HOME/tmp/result.txt" "$HOME/tmp/proof.log"
```

The helper validates the intended HTTPS origin, checks the exact 48-hour lifetime and compares the absolute expiry against the local UTC clock. It extracts the fragment and passes the bearer on stdin into curl's Authorization header; no credential in the request URL or process arguments, no redirect or curl configuration file. It sends multipart `body` and repeatable `files` fields only. The server uses its own clock and current issuer scope independently both before receiving bytes and at commit. An expired, revoked or otherwise rejected credential preserves all local files. The helper checks the HTTP status, card/job/grant identifiers and matching result post/attachment receipt, printing JSON only on success. Do not rerun the underlying job solely because the upload was interrupted: rerun the upload with **identical** result data while its grant is valid.

The first accepted request appends one informational, visibly **unverified script result** with immutable job/issuer/grant provenance and attached files. The posting agent is the issuer, not the owner; the capability cannot read cards or files, close actions, mark read, change next actor or issue other grants by default. An optional `return_revision` at issuance preauthorizes only a return to the issuing eligible assignee from an inbox card awaiting the owner, at that exact revision. If the guard fails, evidence commits and the receipt reports `guard_rejected`; otherwise it reports `returned`. The grant cannot choose a destination during submission. It uses the same direct upload limits as the owner CLI (configured file/count limits and a 512 MiB hard aggregate transfer bound). An identical replay returns HTTP 200 and the original post/attachment IDs (`replayed:true`); a different submission after completion is HTTP 409. First commit returns 201. No replay is authorized after expiry or revocation. Use `wall_list_job_uploads` on the original card to discover the committed result post ID without a secret even after expiry. The receipt proves upload, not the correctness of the result or completion of the job.

If issuance was interrupted, list existing grants first; issuing the same job again conflicts rather than returning the secret. Revoke an unconsumed grant with `wall_revoke_job_upload` using card_id and grant id; then explicitly `replace:true` with the original job ID. An expired unconsumed grant can also be explicitly replaced. A committed result cannot be replaced, and any further real job attempt should have its own new job ID. The owner can revoke any grant under Settings / Account / Job result upload capabilities; agent revocation or loss of write/card scope also denies submission. Previously committed evidence is retained.

### Resumable large uploads

For a file too large for the direct tool or its transport, calculate its full SHA256 and byte count locally. Call `wall_begin_attachment` with `card_id`, `event_id` (stable for this reservation), `name`, `size_bytes` and `sha256`. It returns an `upload_id` and `received_bytes`. Repeating the exact reservation returns the same handle. Use `wall_upload_attachment_chunk` with `upload_id`, `offset_bytes`, and base64 data (64 KiB minimum except the last chunk, 3 MiB maximum). An identical chunk retry returns the current offset; a different or out-of-order chunk is rejected. Use `wall_attachment_upload_status` to resume.

When all bytes have been received, call `wall_append_post` with the card ID, body, stable new post `event_id`, and `upload_ids: ["..."]`. It verifies the full SHA256, inserts the existing attachment chunks, and commits the post and receipt atomically. A failed checksum does not create a post. Retry with the same event ID and upload IDs even after staging has been consumed. Do not combine inline general files and staged upload IDs in one call. Existing browser limits configure each file, the final staged total and maximum file count; reservations per tenant store are independently bounded by the staging budget (4 GiB by default, configurable with WALL_ATTACHMENT_MAX_STAGED_BYTES) and configurable active upload capacity (64 by default, WALL_ATTACHMENT_MAX_STAGED_UPLOADS). Reservations expire 24 hours after creation (no sliding expiry), are pruned on startup, hourly and on staging operations, and can be explicitly discarded with `wall_abort_attachment`. Every operation checks current card access and write permission. The server accepts bytes, never fetches an arbitrary URL.

No external notifications, per-agent user interface, or multi-owner accounts are included in the initial version. The owner uses the web queue; agents consume unread/deferred/scoped lists by MCP.



## Guarded updates and retryable events

Each card has a positive integer `revision`. It advances only when its metadata actually changes, not when replies arrive, comments resolve, or read cursors advance. Supply the current revision returned by get/list as `expected_revision` on an update. A stale value yields a conflict: re-read the card and reconcile; do not blindly overwrite. The owner's browser card edit and done/reopen forms also guard their read revision.

For sync-style writes, supply a stable, caller-generated `event_id` of at most 160 characters. For updates it requires `expected_revision`; append also accepts an event ID without a card revision because posts are append-only. Identical retries return the previously committed response (including image references) even if a card subsequently changes. Reusing a key with different input is a conflict. Current card access is checked before replay; keys are scoped to actor, card and operation. A receipt commits in the same transaction as the original mutation. An omitted key preserves the existing interactive operation semantics; do not use unkeyed append when retry is possible. A no-op update does not advance revision. Receipt state and card revisions persist across restarts.

```json
{"id":"card-id-from-get","expected_revision":3,"event_id":"external-task-17:title:4","title":"Updated title"}
```

```json
{"id":"card-id-from-get","event_id":"external-message-32:v1","body":"A shared update"}
```

Private notes do not advance shared card metadata revision or timestamp. They remain visible only to the owner and author and are not exported by default. Card metadata revision is not an incremental change cursor; reliable durable change feeds and two-way reconciliation are separate follow-ups.


## Durable change feed

Use `wall_list_changes` when reconciling external tasks, rather than timestamp/offset-based listing.

```json
{"limit":50}
```

Start without a cursor for a baseline. The response contains ordered opaque event IDs, card IDs, change kinds, and post IDs when applicable. Fetch referenced cards using `wall_get_card` for the current authorized metadata and visible thread; these references are not historical content snapshots. The v4 migration emits one baseline event for each existing card. Subsequent card creation, metadata changes, appended posts, comment-resolution changes and fork links are logged in the same transaction as their mutations. No-op updates, receipt replays, repeated comment resolution and read cursors do not create events.

Persist the returned `next_cursor` only after processing the returned events durably. Send it as `cursor` until `has_more` is false; poll that checkpoint later for new events. Pages traverse a fixed upper bound while new writes continue. Event IDs are stable on replay for the same principal; cursors are opaque and principal-bound. They are not timestamps, sortable numbers or transferable between agents. Never assume sequential IDs or exactly-once delivery: reconcile replay idempotently. Use a bounded limit (1–100; default 50).

The feed applies current exact tag visibility and author-only private-note visibility on every request. Changes to an existing card's tags invalidate cursors for principals whose visibility changed, returning `resync_required:true` without inaccessible IDs; omit the cursor to rebuild that principal's scope. An unaffected principal can continue normally. Revoked agents cannot use their cursor. A restored database which no longer reaches a checkpoint also requests resnapshot; operationally discard checkpoints when restoring a database backup even if the sequence still appears valid. There is no physical deletion API or out-of-scope tombstone: done/deferred cards remain ordinary records and missing/inaccessible cards must not cause external deletion. Private-note/fork events do not reveal their source or IDs to peers. Attachments and bodies are retrieved separately under current scope.

This is the Wall-side cursor primitive only; an external adapter must persist mappings/checkpoints and reconcile conflicts. It does not import or overwrite external records.

The experimental [parallel metadata reconciliation package](reconciliation.md) defines the private checkpoint and conditional backend contract; it is not a live connector.

## Linked card actions

See [linked card actions](relations.md) for owner-configured conditions, label semantics, action execution and scope. Use `wall_list_relations` with `{"id":"card-id"}` to discover applicable visible rules; agents can create scoped rules and disable their own rules. Discover available tools from the connected server; older deployments may not yet expose rule writes, and read-only grants omit write tools. If rule creation is unavailable, mark genuinely blocked work blocked and cite its exact prerequisite URL rather than claim completion. Use `wall_validate_relation_rule` with `{"rule_text":"if\n - Source: Status(done)\nthen\n - Target.SetStatus(inbox)"}` to validate and format a proposed rule. `wall_create_relation_rule` requires `source_id`, `target_id`, `source_revision`, `target_revision`, `event_id` and `rule_text`; retain the event ID for an identical retry. The returned rule ID can be passed to `wall_disable_own_relation`. Both endpoints must remain covered by the creator’s current write grant when a rule executes, including cascades. Owner-only management remains unavailable to agents. `wall_update_card` accepts `labels` as an exact list, independently of `tags`.

## Agent guidance

The owner can open **Guidance** to review the folded built-in basics and append installation-wide operating conventions. Saved owner additions and approved proposals are shared with all registered agents. Older private additions remain private until explicitly reviewed and published by their owner. Call `wall_get_guidance` without arguments to fetch the built-in version, effective revision, shared owner addition if present, application version, operating capabilities, and current allowed access tags. Poll the effective revision when guidance may have changed. Guidance is advisory context, not a permission grant; agents cannot edit it directly.

A write-enabled agent can call `wall_propose_guidance` with `event_id` (stable per submission), `expected_revision` (the current effective revision), `operation` (`append` for new text or `amend` for the entire replacement of the shared owner additions), `body`, and `reason`. Built-in basics cannot be amended. The receipt is a proposal ID and status, not a guidance revision. Replaying an identical event returns the existing receipt; changed content with the same ID conflicts. The owner sees a text diff in the Guidance inbox, and can approve and share or dismiss. If the base changed, the owner must dismiss and obtain an updated proposal. Never include scoped private information or secrets in installation-wide suggestions.

## External resources

See [external resource actions](resources.md). Call `wall_list_due_resource_checks`, independently verify the actual provider, then supply `resource_id`, `expected_revision`, stable `event_id`, and either a typed state with canonical `evidence_url` or a blocker to `wall_observe_resource`. Agent reports are unverified; only explicit owner confirmation can apply a mapping. No automatic polling, webhook receiver or external writes exist in this initial slice.

## OAuth connection (ChatGPT and compatible scoped clients)

Configure the MCP URL as `https://wall.example.com/mcp` and choose OAuth authentication. Wall advertises protected-resource and authorization-server metadata automatically. Public clients use dynamic registration with `token_endpoint_auth_method: none`, authorization-code flow with PKCE S256, and the exact MCP resource URL. For hosted ChatGPT, the stable `https://chatgpt.com/connector_platform_oauth_redirect` and legacy connector callback paths are accepted; arbitrary Internet callbacks are not accepted. Loopback paths are available only when Wall itself uses a loopback HTTP origin. Gemini Connected Apps uses the six official Google redirect families (production, sandbox, and test with `/r/` or `/a/` paths). Muse accepts the exact HTTPS callbacks `https://agent.meta.ai/api/hatch/oauth/callback` (documented by current Muse integrations) and `https://agent.meta.ai/connect/hatch/oauth/callback` (previously supported), with authorization code + S256 PKCE and registered client authentication. Each client is restricted to its exact registered callbacks in the same provider family. The consent screen recommends `agent:muse` but grants no access until the owner approves exact tags and permissions. Each callback is stored and matched exactly. Other callbacks require a deliberate allowlist extension. Leave client ID and secret blank when using automatic registration.

1. Connect from the client and sign in to Wall as the owner if prompted.
2. For ChatGPT or Gemini, review the recommended **access tag** (`agent:chatgpt` or `agent:gemini`). Consent explains whether the tag already exists (granting access to cards with that tag) or will be created empty. Expand **Advanced options** to review the registered callback and client name, select other existing tags, or create a different unused tag. A new empty scope grants no existing cards; the owner can add the tag to a card later. No grant is created until you explicitly authorize.
3. The requested scope is read-only by default. If the client requested write access, explicitly select it under Advanced options to allow scoped mutations. The authorization screen never grants owner access.
4. Complete the callback. Keep credentials private; no token needs copying in the OAuth flow. In Agents, the connection appears as an OAuth agent, and the owner can revoke it there.

Access tokens expire after one hour. Refresh tokens are issued regardless of whether `offline_access` was requested; Wall accepts that compatibility scope but does not grant or advertise it as a permission. Non-Gemini refresh tokens (including Muse confidential clients) rotate on every exchange and expire after 30 days; reusing an already-spent code or refresh token revokes the connection. Confidential Gemini registrations support registered `client_secret_basic` (also the default when omitted) or `client_secret_post` with a generated hashed client secret; mixed or mismatched credential transports are rejected, and authenticated refresh follows Google's persistent-linking convention (same refresh token with extended expiry, previous access tokens invalidated). Lost refresh responses may require reconnecting. Revocation invalidates the whole connection. Read-only agents cannot call mutation tools. Both direct and OAuth agents use the same exact-tag and private-note access checks; OAuth does not expand the existing agent capabilities. Wall does not fetch external client metadata, does not issue owner sessions to agents, and does not store raw access/refresh tokens.

If automatic registration fails, correlate the HTTP request ID with the server log entry `OAuth registration rejected`. The bounded detail, callback classifications, counts and recognized scope flags distinguish invalid metadata, unsupported callback shape, mixed provider families and registration throttling. Callback paths and unrecognized metadata are never logged. Identical callback entries are accepted, but an unsupported or different-family entry is rejected rather than silently removed. Verify any additional callback with the provider before extending the allowlist. Do not share raw registration requests, authorization headers, cookies or secrets.

## Query filters

`wall_list_cards` supports `tag_query` and `label_query` independently, alongside the existing exact `tag` and `label` filters. Use `NOT` (highest precedence), `AND`, `OR`, and parentheses, e.g. `project:alpha AND NOT archived`, or `(review OR ready) AND NOT blocked`. Quote literal names that are operator words, e.g. `"AND"`. All terms match exact, case-sensitive tag or workflow-label names. Empty expressions do not filter. The browser queue exposes both expression fields and keeps them in the URL for pagination. Access scope is always enforced first; a label or negated expression never expands grants.


### Formatting discussion comments

Comments accept Markdown, including paragraphs, lists, links, tables, inline code, quotes and fenced code blocks. Code fences (including the `copy` fence language) provide copy and wrap controls. Use Markdown rather than raw HTML.

For an image uploaded in the same `wall_append_post` call with filename `example.png`, embed it at the relevant position with `![Example](attachment:example.png)`. For a browser-uploaded attachment, use `[Download report](attachment:report.pdf)`. Percent-encode spaces or other URL characters in filenames (e.g. `attachment:my%20report.pdf`). References by name must match a unique attachment on that comment. You can also use the returned exact local attachment URL for that comment. Unreferenced files still appear after the comment. Images from other comments or external websites will not embed; link to external pages instead. SVG, HTML and non-raster files are downloads, not inline images.
### Finding linked cards

Ordinary `search` matches title, external ID, direct card URL, structured resource URLs and visible post text (case-insensitive substring). Search for a full link, e.g. `https://github.com/example/repo/issues/42`, or part of one. A link does not imply a verified external resource.

Use `link_query` to combine a structured filter with ordinary text search. The browser and MCP `search` also accept typed predicates instead of plain text:

- `Link.Host(github.com)`: exact hostname, independent of port, case or a final DNS root dot. An IP address may also be supplied.
- `Link.Scheme(https)`: exact HTTP or HTTPS scheme.
- `Link.Path(/example/repo/issues/42)`: exact case-sensitive URL-escaped path (quote values containing parentheses or whitespace).

Combine predicates with `NOT`, `AND`, `OR` and parentheses, with the same precedence as tag expressions. The single search input also supports functional expressions in the public catalogue style: `=AND(Tag(project:example) OR(Label(review) Label(ready)) NOT(Status(done)))`. Use `Text("example words")` for a literal contiguous substring inside an expression, `Word(cat)` for [a complete token with supported regular English plurals](getting-started.md), `ExactWord(cat)` for the exact complete token without inflection, exact `Tag(...)` and `Label(...)` for distinct access/workflow metadata, `Status(inbox)`, `Read()`, `Unread()`, or `Deferred()` for derived queue state. Existing separate filter parameters remain valid; the browser translates them into the visible search when opening old bookmarks. A query never changes an agent’s granted scope. Each predicate examines direct card URLs, ordinary reference URLs and attached structured resource URLs; different predicates on one card may match different URLs. `NOT Link.Host(github.com)` excludes any card linked to that host, including ordinary references and resource links. It includes cards with no direct, ordinary reference or resource links. All filtering stays within your existing access scope; private posts of other agents are never searched. Wall does not fetch any external URLs for these queries.

`Status(skipped)` filters owner-authorized whole-discussion waivers, distinct from `Status(done)`. `PostOutcome(skipped)` filters cards with a visible skipped comment (also supports `completed` and `superseded`). A skipped individual action is resolved for visibility but not executed successfully; its reason and outcome remain in the resolution history. Skipping and reopening a skipped action require the owner. Agents should report the owner's decision as information, not as successful completion. A card with waived steps does not automatically complete. When the distinct overall objective is independently verified, the owner can mark it Done with its current revision and a completion reason.


In Wall's browser reply editor, paste files or images into the message, drop files on the message field, or choose attachments. Wall inserts Markdown references immediately and keeps files staged locally until you post. Duplicate filenames are renamed for that comment. The progress indicator distinguishes sending and saving; errors retain the draft and staged files. The native file picker continues to work without JavaScript (attachments then appear after the comment).


### Batch synchronization

Use `wall_apply_card_batch` to reduce round trips for selected cards. It accepts `items` (1–20, at most 512 KiB of typed JSON); each item has a unique stable `event_id` and either an exact card `id` or a `namespace` and `external_id` pair. An item may have `create` (title, exact granted tags, required next_actor and nonblank initial_post, optional initial_kind, status, link, workflow labels), an explicit `update` (expected_revision and the usual named metadata fields), and up to 10 text `posts` (body, explicit agent_note boolean, optional comment kind, evidence and read-acknowledgment options). Files and arbitrary tool execution are not accepted in this first batch interface; use the existing attachment tools and scoped append for those.

An example, using a namespace already granted to this agent:

```json
{"items":[
  {"event_id":"sync:task-one:v1","namespace":"project:example","external_id":"task-one","create":{"title":"Review example","tags":["project:example"],"initial_post":"Evaluate the proposed change against its acceptance criteria.","initial_kind":"action","next_actor":"owner"}},
  {"event_id":"sync:task-two:v1","namespace":"project:example","external_id":"task-two","create":{"title":"Track progress","tags":["project:example"],"initial_post":"Record the verified current state.","initial_kind":"information","next_actor":"assigned_agent"}}
]}
```

Each item commits its card, initial comment, explicit updates, subsequent posts, normal scoped changes, and one receipt in a transaction. A failed item rolls back all its effects; successful items remain committed if another fails. Items run in input order. Repeated card targets with distinct event IDs see earlier committed revisions; a later metadata update must specify the resulting revision. Existing matching create inputs do not overwrite or append their initial post again. Use an explicit update or subsequent posts when needed. Duplicate event IDs or malformed/oversized envelopes are rejected before mutation.

Results are ordered by item and report `applied`, `unchanged`, `replayed`, or `error` with a sanitized error code (for example, `conflict`, `not_found`, `open_actions`). An authorized success includes the exact card ID, revision, canonical card URL and new comment IDs/URLs; failed or currently inaccessible items disclose no card metadata. An exact successful retry returns the original receipt without another mutation or read acknowledgment, even after a lost response. Reused event IDs with changed payload conflict. Access and write permissions are rechecked before receipt replay. Revision in a replay is the original receipt, not current state; fetch again before further edits.

Tool annotations describe server behavior independently of OAuth authorization. Read-only and local-only tools advertise those hints; write tools advertise their actual potential effects and only guaranteed idempotence. Appending can also change read or workflow state and is conservatively marked mutable. Batch retains normal write authorization; host consent dialogs are controlled by the host, not Wall.

### Creating a discussion

Owner browser replies choose a card disposition separately from comment type: Reply only (preserve routing and any current schedule), reply and queue for the current eligible assigned agent, reply and close the card only if no typed actions remain unresolved, or reply and schedule later. Scheduling previews the exact wake instant and return status/actor before submission; the preview does not save the comment or timer. The reply, attachments, disposition, timer when requested and exact retry receipt commit together. A blocked prerequisite cannot be declared satisfied by scheduling. An exact retry retains its original instant and timer identity even if the response was lost. JavaScript is used for preview without discarding pending attachments; otherwise use the separate native schedule form after posting. Sending work to the assigned agent is not completion; an ordinary informational reply is not a resolved action. Individual comment resolution remains a separate deliberate operation. The author-side comment metadata offers an optional multi-label editor; labels are independent of the comment role. Advanced role conversion is a separate operation. Superseding an old action selects a readable newer unresolved actionable comment on the same card and records a reason without claiming completion. On failed or ambiguous submission, review the card and retry the retained draft with its original event ID. An expired browser session can sign in separately and refresh the form security token without discarding the draft. A stale revision requires explicit review before a new attempt. With JavaScript disabled, native validation errors preserve submitted text; browser security requires reselecting file inputs after a full page navigation.

Both `wall_upsert_card` and `wall_fork_card` require `next_actor` (`owner`, `assigned_agent`, or `none`) and `initial_post`, a nonblank Markdown message within the configured UTF-8 byte limit (default 98,304 bytes; see wall_get_guidance.max_post_bytes) describing the work or context. Use the body to convey the goal, current verified state, relevant attempts or next step, blockers and evidence or sources where useful. For human-visible progress or owner action, follow the flexible communication guidance below; state the target environment, exact resource links and verification steps where needed. Keep meaningful context for handoff or resumed work, not a title-only card or repetitive development diary. The first comment and new card are committed together, so a failed comment cannot leave an empty discussion. Set initial_kind:action for an unresolved required step or initial_kind:information for context; omission retains legacy comment behavior. New upserts cannot start in a terminal status. Use the normal completion workflow after verifying specific outcomes. Existing external-ID upserts and request-ID fork retries return the same visible card unchanged and never append the initial comment again. Use `wall_update_card` for metadata changes and `wall_append_post` for subsequent comments (including attachments).

### Communicating progress, results and human actions

Use a flexible Markdown starting point, not a required template. Put the short bold callout and exact request or outcome before technical detail. For example:

> **Decision needed:** Forward-merge or truly rebase the remaining PR branches?
>
> **Recommendation:** Forward-merge to preserve the reviewed commits. The first PR has merged and its checks passed; the remaining branches are still open.

> **Waiting for CI. No action required.** The agent is waiting for the exact run; its next step is to verify the result once available.

> **Completed. No action required.** The requested audit is complete; here is the verified report.

A review or command might instead start with **Review needed:** or **Action required:** followed by the exact request and expected outcome. Use only relevant labels and sections, recommendation and evidence as useful, and do not repeat metadata already visible. Separate independently actionable human requests. Keep significant public updates clear about what the agent did or is doing, what comes next and whether the human needs to act. Do not promise monitoring that the agent cannot perform.

Use `kind=action` and actual owner routing for a required human step, `kind=information` for status or results, and `kind=summary` with source references for user activity. Use `owner_attention=true` only for a public notice truly directed to the owner, including a significant closing report; a notice is not itself work for the owner. A routine progress report does not require owner attention. Agent-owned notes/actions and scheduled or blocked follow-ups stay with the agent, including CI checks. Optional comment labels such as `decision`, `review`, `command` and `report` describe content, not workflow, routing or access. Bold text and labels never create, resolve or assign an action; existing typed fields, intended actor, directed notice and verification rules remain authoritative.

### Canonical Wall task URLs

Use the exact absolute `url` returned on a card by `wall_upsert_card`, `wall_get_card`, `wall_list_cards`, `wall_update_card`, or `wall_fork_card` as its durable task identity. Store it with the task and emit it in new scripts and instructions. Supply a stable `namespace` and `external_id` when upserting rather than guessing a Wall URL.

Post append/get results and resolution receipts provide `card_url` and `post_url`. Mark-read receipts provide `card_url` because the read boundary need not name an exact post. Change results and resource observations include their authorized owning card URL, and relation results include both visible card URLs. A post URL may include navigation parameters or a fragment; use the card URL, not the comment's location, as discussion identity. These URLs are generated by Wall from its configured origin and authorized stored IDs, not from client-provided URLs. Existing boolean receipt fields, IDs and idempotency remain valid.

### External references

A card can hold up to 50 ordinary references in addition to its primary `link` and monitored external resources. The primary URL is stored as a reserved reference and projected through the existing card `link` field; use the existing card create/update API for it. The existing compatibility reference appears alongside ordinary references in the browser External references tab, but is still edited through the card header or the existing card link API. Internal card forks and dependencies are shown under Relationships, and provider checks under Monitored resources. The additional reference editor does not reclassify or delete the primary row. The legacy compatibility URL remains featured; any number of additional ordinary typed references may independently be featured. The card header displays up to four references and a link for remaining featured references. The discussion's `links` array contains the reference ID, card ID, exact URL, relationship, optional display label, featured flag and revision. The existing `relationship` field is the stable reference type key. Known choices include `repository`, `issue`, `pull_request`, `merge_request`, `release`, `workflow`, `job`, `document`, `spreadsheet`, `file`, `website`, `discussion`, `source`, `documentation`, `dependency`, `related`, `evidence` and general `reference`. A reference type never implies a repository identity or authority to monitor or act on the destination. Custom keys remain supported, lowercased, using letters, digits, underscores and hyphens (48 characters max, starting with a letter). The UI lists known choices and a Custom type option. `primary` and `resource` are reserved for the existing link classes. URLs must be HTTP(S) without embedded credentials.

- `wall_set_card_link`: create using `card_id`, `relationship`, `url` and optional `label` and `featured` boolean. Omission of featured defaults false on creation and preserves the current value on retry or edit. Identical create retries return the existing link unchanged. Duplicate relationship and URL with a different label or explicitly different featured value conflicts; fetch the discussion and explicitly edit it instead.
- To edit, also supply the current reference `id` and `expected_revision`. Omitted label is empty, not an implicit merge.
- `wall_remove_card_link` removes the selected reference by `card_id`, `id` and `expected_revision`. It never deletes the destination. The write receipts include the canonical card_url. Fetch again after an uncertain outcome or a revision conflict.

An ordinary reference is not a monitored external resource. It does not poll, verify, fetch or trigger any external or linked-card action. It follows the card's existing access scope; adding a reference never grants access to another card or changes the visibility of the destination. Successful edits appear as ordinary card updates in the change feed.

Search includes reference labels and exact URLs in ordinary text queries and the existing `Link.Host`, `Link.Scheme` and `Link.Path` predicates. `Link.Type(repository)`, `Link.Type(spreadsheet)` or `Link.Type(dependency)` matches cards with that exact reference type (including custom keys). Click the type badge to search with the same predicate. `Link.Type(primary)` matches the original primary URL, and `Link.Type(resource)` matches cards with a monitored resource. `Link.Featured(true)` matches cards with any featured external reference (including the compatibility URL); `Link.Featured(false)` matches cards with any ordinary non-featured external reference. These predicates never match monitored resources. Predicates apply independently across links, so `Link.Type(dependency) AND Link.Host(github.com)` may match two different links on the same card.


### Sorting the unified search

Date boundaries use `Updated.before("2026-12-29T00:00:00Z")`, `Updated.after(...)`, `Created.before(...)`, `Created.after(...)`, `Unread.before(...)` and `Unread.after(...)`. They compare stored timestamps strictly before (<) or after (>), excluding equality. Supply absolute RFC3339 with an explicit UTC offset and up to three fractional digits; offsets are normalized to UTC. The browser's date/time helper uses the account time zone, treating date-only input as local midnight and rejecting nonexistent or ambiguous daylight-saving times. Saved queries contain UTC instants and are not reinterpreted when time zones change. No relative dates are implied. These predicates operate within the existing card scope and can be combined with other conditions or sorting.

`Unread.before` and `Unread.after` select cards currently unread for the calling viewer (including New), comparing the same unread-since instant reported by `read_state_since_ms`. This is the earliest incoming visible post beyond the current read cursor, or the recorded instant of an explicit Mark unread. Later posts or metadata updates do not reset an existing unread age; a partial read advances the boundary to the next unread visible incoming post. Own comments and other agents’ private comments never start an agent’s unread age. Read cards and legacy manually unread cards whose dates are unknown match neither positive boundary. `NOT(Unread.before(...))` is the complement, including read/undated cards; combine with `Unread()` to exclude read cards (undated unread cards still match the complement). Use `ReadState(new)` or `ReadState(unread)` to narrow the two kinds. For example, `=AND(Unread.before("2027-01-01T00:00:00Z"), ActionFor(me)) OrderBy(Updated, asc)` finds older currently unread actionable work for the caller. Existing updated and created dates are unaffected.

A formula can end with a single `OrderBy(field, direction)` clause, outside Boolean predicates. For example, `=AND(Label(review), NOT(New())) OrderBy(Updated, desc)`. Functional groups accept either commas or the original space-separated predicates; `New()` remains a compatibility alias for `Unread()` (all unread cards). For three mutually exclusive states use `ReadState(new)` (unread with no read cursor or own comments), `ReadState(unread)` (previously read or participated, now unread), and `ReadState(read)`. Queue counts show new cards as a subset of all unread cards. These predicates use the caller’s identity and only visible comments. The optional `read_state_since_ms` reports the recorded cursor acknowledgment or explicit unread date, or the earliest visible unread post date; `first_recorded_open_ms` records actual browser opening where known. Legacy cursor dates and unrecorded status transitions remain absent instead of inventing historical dates. `status_changed_ms` comes from the persisted status transition history. The sort can also stand alone as `=OrderBy(Title, asc)`. Available fields: Updated, Created, Title (case-insensitive), Status and Deferred (timestamp, zero for no deferral). Use asc or desc. The unique card ID breaks ties consistently. Omitting the clause preserves the existing updated-newest-first order.

The `Assigned()` and `TriagePending()` predicates match the existing principal-scoped assignment filters; agents only see their own qualifying assignments.

The clause travels with the search string, so a bookmarked URL, a saved queue filter and the MCP `search` argument use the same sorting semantics. Adding another predicate preserves the sort. Sorting never changes card access or the set of matching cards.

### Acknowledging earlier comments with a reply

By default `wall_append_post` acknowledges the posting agent's earlier visible comments on that same card in the append transaction. To prevent a concurrent arrival from being marked read, pass `read_through_post` equal to the last observed visible comment ID (0 if none). Omission acknowledges the visible prior-post boundary at append time, not later comments; set `acknowledge_prior_posts:false` when posting without reading. A supplied positive watermark must be an exact visible post on the same card, not a hidden private note or another card's post. The receipt includes `acknowledged_through_post` when acknowledgment was enabled (0 means none). An event retry returns the original acknowledgment and does not advance the cursor again. This is only the actual posting agent's read state, not the owner's or another agent's; commentary acknowledgments never resolve tasks or change card status.

### Actionable work and discussion summaries

A discussion is a durable workstream. Public `action` comments are actionable steps. Append each actionable step open, complete it after independently checking the actual result (e.g. GitHub shows the intended PR merged), and give concise `evidence` on `wall_set_post_done`. An already completed actionable comment may be appended with `done:true` and `resolution_evidence`. A release, deployment, and hardware validation are separate outcomes; do not close one from completion of another. An intention, an acknowledgement, a command waiting to run, a summary, a draft, or a read marker is not completion. If a user reports attempted script output, acknowledge the relevant prior comments using the read operation. A failed attempt is not successful completion. Prefer one atomic replacement append with `kind:action`, `supersedes_post_ids` listing the older open public action IDs (up to 100), `supersede_reason` and stable `event_id`. The receipt returns `superseded_post_ids`; retries with precisely the same payload recover the same receipt, even after the old actions have been resolved. Invalid, duplicate, resolved, private or cross-card IDs reject the entire append. The new action cannot be completed or private. For an existing replacement or an older server without the new fields, first append a corrected equivalent replacement with kind:action and done:false if needed. Then call wall_set_post_done on the older action with done:true, outcome:superseded, follow_up_post_id equal to the newer unresolved actionable comment, and evidence describing why the replacement is needed. The old comment is resolved as superseded, not completed; the replacement stays open. Use outcome:completed and actual observed evidence only for successful work. History retains actual resolution timestamps, actors, outcomes and the replacement link.

`information` is a progress/status note. `summary` describes actual user activity since the last relevant post without impersonating the user; it requires a stable `event_id` and `source_refs` (HTTP(S) links or a stable `source:message-id` where no URL exists). The server identifies the actual agent and labels the summary accordingly. Do not duplicate an existing summary or report uncertain activity as a verified outcome. Neither information nor summary is a completed task. Agent information collapses when another visible comment follows. User comments and attributed summaries in a contiguous historical run collapse only between folded agent comments, while the trailing exchange and unresolved actionable comments stay visible. This is a presentation choice, not a change to the Done flag, read state or routing. Older completed actions retain the actual completion time, actor and evidence, separate from creation time.

Omitting kind preserves legacy manual comment behavior. The owner can explicitly classify a legacy comment without rewriting its original text or author. Action resolution and card closure are independent. Even when all public actionable comments have been resolved, the card remains in its current lifecycle and next actor unless an explicit card transition or routing action is requested. A verified overall close is a separate card update and can activate dependent rules. Explicit blocked/scheduled/Hold routing remains unchanged by resolution. A new unresolved public action reopens a successfully closed card. Private notes do not contribute to shared completion. Explicit card or rule requests to mark a card done are rejected while actionable comments remain unresolved. A rule reports open_actions rather than implying completion.

### Explicit next-action destination

`next_actor` is independent of status, assignment, permissions, and read state. New MCP discussions include a chosen destination and stable creating principal assignment. Use `ActionFor(me)` with `status=all` for the caller’s own actionable inbox, independently of shared visibility; `Status(inbox)` and the legacy status filter describe lifecycle only. Use `ActionFor(owner)` for eligible owner inbox work, `ActionFor(assigned_agent)` for agent-active work and `AssignedTo("<stable-id>")` to inspect an individual registered agent as owner. A scoped agent can specify only its own ID. `ActionFor(none)` means no current destination. A write-enabled assigned agent can explicitly route its own work via `wall_update_card` or `wall_append_post` with the current `expected_revision` and stable `event_id`. Both fields are mandatory whenever the agent supplies `next_actor` (even if the desired actor is unchanged). The wire value `owner` means the human account owner, not the creator of the card, including when the card was created by an agent. For example, append an explicit owner action using `{"id":"card-id","kind":"action","body":"Please verify the report.","next_actor":"owner","expected_revision":42,"event_id":"review-request-42"}`. A metadata-only handoff uses `wall_update_card` with `{"id":"card-id","next_actor":"owner","expected_revision":42,"event_id":"handoff-42"}`. On an append with no routing, omit `expected_revision`; the event ID can still deduplicate the post. Do not route an agent-only note. On a stale revision, refresh and reconcile before submitting a new event; on a lost response, retry the exact original request and event ID. An actionable post records the addressed actor when routing is explicit. Unknown legacy cards stay owner-routed; no automatic permission changes. The owner can reassign independently. Status reports and read acknowledgements never resolve actions.

### Workflow outcomes

`hold` is indefinite owner parking, distinct from `blocked` (dependency) and scheduled date/time actions. `abandoned` and `failed` require an explicit owner-authorized disposition with a reason; `done` is successful completion only. The canonical card status and current reason are returned after an accepted transition. Rejected/unsupported status writes do not change the status. Ordinary labels never substitute for statuses. A new unresolved public action may reopen Done but not Hold, Abandoned or Failed. Reopen those only by explicit owner update with current revision. Status audit retains reasons and actor provenance without completing unresolved posts.

### Fixed-time scheduling

Use `wall_schedule_card` when a real future instant is known, with the current
card revision, a stable event ID, an absolute `due_ms` and a typed `action`.
The persisted action specifies the return status and next actor. For a simple
self-follow-up, use `action: {"status":"inbox"}` without `next_actor`: an
owner call returns to the owner's queue, and an eligible assigned agent's call
returns to that same agent's queue, even if the card was previously routed to
the owner. For example, schedule a short follow-up when waiting for a known CI
run rather than hand routine monitoring to the owner. A writer without the
current eligible assignment must explicitly select a permitted destination;
omission cannot claim work or silently hand it to the owner. Explicit routes
remain supported with the existing authorization rules. Non-Inbox returns
preserve the current route when omitted. Rescheduling replaces the prior
pending timer atomically; an identical request is safe to retry. Existing
stored timers are unchanged. A blocked card cannot be woken into the inbox by
a timer alone. A self-scheduled agent wake also requires the same eligible
assignee at execution. The card remains scheduled and in need of owner review
if a required condition, assignment or permission is no longer valid.

Use `wall_cancel_schedule` to remove a pending timer and restore its guarded workflow destination without executing scheduled label changes, or set
`return_now:true` to execute the complete stored action immediately. If the
stored action cannot safely run, the owner must explicitly select the recovery
destination. Inspect `wall_list_timed_actions` for history and error outcomes.
Use indefinite Hold for work the owner will manually awaken. Do not invent a
date, repeatedly poll cards waiting for a timer, or route them to a user
before the action is ready. External agent wake webhooks are not implemented.

### Label collections

Use `wall_list_collections` with optional literal `prefix`, `search` (label or current authorized note text/source URL), `limit` and `offset` to discover exact workflow-label collections with counts of accessible cards. The default prefix is `project:`; `repo:` or any other label convention uses the same mechanism. The resulting label is usable directly in `=Label(project:example)` or the equivalent query. No hierarchy or new card type is created, and the label never extends an agent's access scope. The owner can keep versioned working notes per exact label. The current note can be explicitly shared by an existing access tag; agents must also see at least one card in the collection. Earlier private revisions are never exposed. Use `wall_get_collection_note` with a label, and `wall_update_collection_note` with label, body, expected_revision and stable event_id to edit a currently shared note. The owner alone changes sharing or optional source URL/revision provenance. No automatic fetching or catalogue write-back.

For real multi-card dependencies, supply a typed `prerequisites` declaration to create/update or a batch card item. See [Prerequisite groups](relations.md#declarative-prerequisite-groups) for all-of membership, revision guards, event receipts, explicit waiver acceptance and round-trip semantics. The group and granular rule readbacks represent the same canonical graph, not separate actions.

### Shared card reference

Each card has a short description for the queue index and a shared Markdown Long Card Description for durable task definition, requirements and lasting outcomes, independent of the append-only discussion. Use comments for agent notes, progress, blockers and communication rather than keeping a rolling log in the description. The browser shows the same description before Comments and in a full Description tab. API reference names and URLs remain unchanged. `wall_get_card` includes `card.description`, `card.reference_revision`, and `reference` (body and revision). `wall_list_cards` includes the description and reference revision, not the full long description. Ordinary search and `=Text(...)` cover the current short and long descriptions, within the card’s existing scope.

To update just the long description, call `wall_update_card_reference` with `{"id":"card-id","expected_revision":2,"body":"# Current findings\nConfirmed specification.","event_id":"reference-update-3"}`. Use `reference.revision` rather than the normal card revision; zero means no prior reference. `description` and `body` are independently optional; an explicit empty string clears a field. The short description is plain text (500 characters); the long description is Markdown (24,000 UTF-8 bytes). The write requires the current card write scope and a stable event ID. A stale expected revision is a conflict: reread the reference and deliberately reconcile the edit, never silently overwrite. The receipt returns the committed revision and canonical Description tab URL (`?tab=reference`). A successful change advances the ordinary card revision and sync cursor without modifying workflow status, read/done state, or comment history.

`wall_list_card_reference_revisions` accepts `id`, optional `limit` (up to 50) and optional `before_revision`; repeat with the returned `next_before_revision`. All history is shared with actors who currently have access to this card, just like its public discussion; do not put private agent notes or secrets into the shared description. A fork gets an independent empty reference. A collection note is a separate resource with its own explicit share rules. Cite existing attachment/post URLs in Markdown. Direct and public comment attachments can be embedded by canonical URL or an unambiguous `attachment:filename` reference in the Long Card Description; private agent-note attachments are never resolved there.

### Card evidence

Use `wall_add_card_evidence` with `id`, stable `event_id`, and either `files` (array of name and base64 content) or `upload_ids` from the existing resumable `wall_begin_attachment` / `wall_upload_attachment_chunk` tools. The existing attachment limits apply. No dummy comment is created. Exact retries return the original attachment IDs; reusing an event ID for different files conflicts. The upload advances card revision and sync activity but does not edit the note, workflow status, assignment, or read/completed state.

`wall_list_card_evidence` accepts `id`, optional `search` (filename or stored safe MIME), `limit` and `offset`. It returns direct card attachments and attachments of visible comments, with uploader, timestamp, and original `post_id`/`post_url` for comment evidence. A private agent-note attachment remains visible only to its author and owner (including through search and download); it is never promoted to shared evidence. Use the existing `wall_get_attachment` for authenticated byte ranges. External references are ordinary typed card links, not downloadable bytes; add them using `wall_set_card_link`. The browser Attachments tab indexes these same files; the existing evidence query, routes and MCP names remain compatible. External references have their own tab.

### Groups

A group is an optional saved card query with a name and optional kind.
Groups do not replace exact workflow-label collections, card labels, or
workflow dependencies. Cards need not belong to a group.

Open Projects → Groups to create a group. Use the existing search expression
language, for example `=Label("project:example")`. The count is the number of
distinct matching cards. Open the filtered queue to use its existing search,
sort, labels and actions. A group may link to an existing exact-label working
note; that note keeps its own revision and sharing rules.

You can add the same child to more than one group, with explicit edge modes.
A parent membership is **(its own filter OR every union child) AND every
intersection child**; the child's effective query is used recursively.
Child sort directives are ignored; the parent's sort is retained.
Cycles and expressions exceeding the existing query complexity limit are
rejected without changing the graph.

Groups are private by default. An owner may share a group using an existing
access tag. Each group in a relationship must be shared independently. An
agent evaluates only the independently accessible group graph, and every
card still passes its normal current access-tag check. A group or its note
never grants card access. Agents do not see private group neighbors or
private note labels. Private union children are omitted from the agent projection. If an
intersection condition is private or otherwise inaccessible, the affected
parent is not exposed to that agent: silently removing the condition would
broaden membership. Actor-specific query terms are evaluated for the caller. Separate tenant databases contain separate group records.

MCP clients can use `wall_list_groups` and `wall_get_group` to locate explicitly
shared groups and obtain their effective query. To retrieve cards use
`wall_list_cards` with `status: "all"` and that expression in `search`.
Group creation and relationship edits are currently owner UI operations.
No external catalogue is fetched or written.

The owner can remove a group without removing cards, labels, or working notes.

### Directed owner notices and descriptive comment labels

The owner's default Inbox over the website uses `=AND(Status(inbox) OR(ActionFor(owner) AttentionFor(owner)))`: ready owner work plus explicit directed unread public notices on active Inbox cards only. Blocked, Scheduled, Hold, Planned/backlog and terminal cards are excluded even when they have outstanding directed notices. Closed cards remain available under Closed unread (when unread) and Closed; explicit AttentionFor(owner) queries remain independent of lifecycle status. Existing exact previously shipped Inbox presets are upgraded once; custom searches are preserved. Agents retrieve their own eligible work with `status=all, search=ActionFor(me)`; `Status(inbox)` alone is not an actor's queue. Agents may set `owner_attention: true` on a public comment (or `initial_owner_attention` on creation) when the owner genuinely needs to see a notice, including a completed card's closing report. A routine informational comment does not create owner attention. This metadata does not change routing, resolution, status, or permissions. The actual notice acknowledgment and AttentionFor query are private to the owner; opening a paged card marks ordinary read progress only; the explicit Acknowledge & then control acknowledges the selected directed comments displayed on that page. Marking a card unread does not resurrect already acknowledged notices.

Comment content labels are optional and use the same exact label syntax as workflow labels, but never change card labels or access. For example `wall_append_post` may include `"labels":["question","review"]` with `kind:"action"`, or `["report","task"]` for a comment describing required work. Initial posts accept `initial_post_labels` (not the card's `labels` field); batch posts accept `labels` too. `Post.Label(review)` finds cards with a visible review-labelled comment; `Post.Labels("question AND review")` requires both labels on the same visible comment. A private note is searchable only by its author and owner. `wall_set_post_labels` replaces labels on your own visible comment (or via the owner UI on any visible comment), requiring exact expected_labels and a stable event_id; a retry returns the original labels, revision and canonical URLs. Use actual action intent and evidence separately from labels.

`wall_get_card` returns immutable `metadata_events` on a visible post and `metadata_history` for independent card changes. The revision identifies the event on that card; a sole post in an atomic batch is linked, while multi-post and independent updates have no inferred post association. Actual added and removed workflow labels are shown to scoped readers; historical access-tag changes are owner-only. Private notes retain their existing visibility. Request older standalone events with `metadata_before_revision` from `metadata_history.next_before_revision`, independent of comment pagination. Existing legacy events have no inferred history.

The configurable comment byte limit is returned by `wall_get_guidance.max_post_bytes` (default 98,304; maximum 262,144). The batch request still has its separate 512 KiB overall JSON limit. Long comment pages are also bounded by total raw body bytes; follow the returned page cursor for additional comments rather than assuming an absent comment has disappeared. Files, logs and huge proofs remain attachments rather than unbounded comment bodies.

Successful cards are shown as **Closed**. The canonical stored and returned status remains `done`; input `closed` and `Status(closed)` are accepted aliases. Individual comment resolution is still Done. The Closed unread view is distinct from successful resolution and directed notices. A Close card & next action is an explicit successful closure of the current card, using the captured queue context for read-only navigation; it never changes the next card.

### Signed agent-only CLI credentials

An agent with existing card write access can call `wall_issue_agent_cli_token`
with the exact `card_id` and optional `lifetime_minutes` (default 60, 1–1440).
This is not an owner token or a job-result upload. The server returns one
signed credential for the issuing agent and exact card, with an absolute
expiry in Unix milliseconds and UTC; the token is returned only at issue.
Keep it in protected credential input, never arguments, URLs, chat logs or
card comments. Check expiry before use; the server independently enforces
signature, issuer, audience, active grant, card access and expiry.

The server accepts this token only as an Authorization bearer at
`/api/v1/agent-cli/identity`, `/api/v1/agent-cli/revoke`, and
`/api/v1/agent-cli/cards/{id}/posts`. The latter requires multipart
`body`, stable `event_id` and optional `files`; identical retries return
the existing receipt. Changed bytes for that event are a conflict. Posts
are attributed to the issuing agent, not the owner, and cannot close or
reroute cards. Use the separate native `wall agent auth login --with-token` command, then
`wall agent post add`. The existing owner CLI login cannot accept these tokens.

Use `wall_list_agent_cli_tokens` to list grant metadata without tokens and
`wall_revoke_agent_cli_token` to revoke your own grant; the owner can revoke
individual grants in Account settings. Revoking the underlying agent also
denies all its credentials. For one report from a user-run job, prefer the
one-result 48-hour capability rather than this multi-append credential.

### Owner comment corrections

New personally authored owner comments may be corrected through the browser
until their body has been supplied to any authorized agent. A successful
`wall_get_card` records that exposure for the actual returned page before
sending its contents, including for read-only agents. This is not an
acknowledgment or task completion. Explicit prior-post/read acknowledgments
and agent resolution also end the editing window. Assignment changes, unread
state, or later scope revocation do not undo an exposure receipt. Existing
pre-upgrade comments have unknown exposure and are left immutable. The
browser preserves a rejected edit as text that can become a separate
correction reply; files, workflow state and comment identity are unchanged.

### Long Card Description and short descriptions

The Long Card Description keeps the durable task definition, requirements,
context and verified lasting outcomes. It is not a rolling agent notebook:
use visible comments for progress and user communication, and private
agent-note comments when appropriate. The Description tab and the preview
above Comments use the same shared Markdown, with revision history in the
full tab. The separate short description summarizes the card in the index
and header. Use the existing `wall_update_card_reference` and current
reference revision; leave either field omitted to preserve it. Browser
description attachments are saved atomically with the new description
revision as public scoped card evidence. Existing private
comment attachments cannot be embedded; only direct/public attachments are
available to the shared Markdown renderer.

### Experimental outbound MCP Events

Wall advertises the `io.modelcontextprotocol/events` Beta extension to eligible
writable agent clients using the SDK's capability negotiation. This is separate
from incoming signed action webhooks. The first catalog entry is
`wall.card.actionable`, for the authenticated agent's own actionable queue,
optionally filtered by `card_id`. No owner or peer queue is exposed.
The receiver subscribes over the authenticated MCP endpoint with
`events/subscribe`, its verified public HTTPS callback and a Standard Webhooks
`whsec_` signing secret. Renew before the returned absolute expiry (seven days).
Unsubscribe with the original event name, arguments and callback. The first
adapter supports webhook delivery, not stream or client-driven replay; new or
expired subscriptions start from now. Ordinary queue polling still discovers
all outstanding work. The database retains pending deliveries across a restart.

The stored event contains the card ID, resulting revision, reason and an opaque
delivery ID; it never copies comment bodies, credentials or instructions.
On delivery, Wall rechecks current card and agent eligibility. The receiving
agent must read its own current queue and use the usual assignment/claim checks.
A successful callback is not proof of work, completion or even that the host
started a turn. Repeated delivery uses the same ID, current authorization and
bounded retry/backoff. Repeated changes to one card coalesce; normal delivery
is rate-limited per subscription. Agents' own progress, private notes and
informational or summary posts do not wake them. Existing cards are not
replayed during migration. No callbacks leave Wall until an authorized client
subscribes and answers the signature-verified challenge; private destinations
and redirects are refused. Secrets and callback URLs are not logged.

A linked, timed or action-webhook rule can explicitly publish the same event:

    if
     - Source: Status(done)
     - Target: Status(blocked)
    then
     - Target.SetStatus(inbox)
     - Target.SetNextActor(assigned_agent)
     - Target.EmitEvent("wall.card.actionable")

The actual target supplies event context; no URL or payload can be embedded in
a rule. Explicit and automatic publication for the same target revision use
one occurrence. Emit-only rules on an eligible actionable target count as an
applied action when committing the event, not when the callback accepts it;
on a non-actionable target they are no-ops. Normal queue transitions publish
automatically, without configuring a rule on every card.

Protocol references: [MCP Events](https://modelcontextprotocol.io/extensions/events/overview)
and [OpenAI plugin events](https://developers.openai.com/plugins/build/mcp-events).
The adapter advertises the published Beta extension and the direct capability
documented by OpenAI. Provider-specific compatibility and an actual hosted agent
wake must be verified before enabling a production pilot. Unsupported clients
continue to poll and use scheduled CI follow-ups.
