# Parallel source reconciliation (experimental)

Wall's generic reconciliation package is a testable foundation for a separate
adapter, not a deployed integration or replacement for an existing tracker.

- Explicitly register the stable external task ID and Wall card ID with a
  private mapping key and selected normalized fields. The two records must
  start with matching field values; the adapter never guesses a winner,
  creates tasks, resets an existing mapping or overwrites an initial mismatch.
- Read both authorized sides and compare each selected field against its last
  shared baseline. Copy a change from only one side via a conditional write;
  acknowledge equal concurrent edits; merge different-field edits
  independently. Preserve both sides and record the baseline and divergent
  values when the same field changes differently. Resolve such a conflict
  deliberately on the original surfaces, then reconcile again.
- Persist each exact pending operation (target, expected revision, values and
  unique event ID) before sending it. A lost response is retried with that
  same durable event ID. A backend must guarantee conditional mutation and
  idempotent exact replay, including after restart, before participating.
  A definitive precondition conflict permits rereading; uncertain outcomes
  retain the pending key. A missing/unavailable/out-of-scope record is not
  evidence of deletion: pause without overwriting either side.
- The local JSON state file is for one adapter writer; use a dedicated
  private directory (mode 0700) and owner-only file (0600). Changes use atomic
  rename and file/directory sync. It contains task IDs, selected field
  values, conflicts, checkpoints and receipts; keep it private and back it
  up appropriately. No access tokens or secrets belong there.
- A source feed page supplies the observed prior/next opaque cursor and
  deliberately selected existing mapping keys. Save a new checkpoint only
  after all mappings in that batch converge. Failed or conflicting batches
  retain their prior checkpoint and are safe to retry. When a provider
  requires resnapshot, reconcile the current expressly visible set without
  inferring deletion from omissions. Keep unrepresentable metadata and
  private notes in their originating system.

## Backend contract and next pilot

The Go package implements conditional shared metadata and explicitly selected
public append-only comment/attachment exchanges. It never mirrors private notes,
read markers, resolution flags, or arbitrary thread contents. Select a specific
source post and exact attachment IDs (an empty list shares no files); the pilot
adapter bounds those selected bytes to 4 MiB total per comment. This deliberately
small pilot bound is not Wall's upload limit. A stable revision and verified
SHA-256 fingerprint bind each selected post and its bytes to an event ID saved
before any write. Exact replays return the same target receipt; receipt IDs and
fingerprints prevent copies from being selected again as new origins. Changed
source or target content blocks that selection: do not overwrite or delete it.
Pause/resume and dry-run use the same private mapping and scoped reads. The
checkpoint stores IDs and hashes, not copied post or file contents.

The SDK-based Wall adapter (internal/reconcile.WallBackend) consumes a
caller-owned authenticated MCP session. Its metadata allowlist is title, status,
link and deferral timestamp (when the source can represent it). Access tags are
not writable through this adapter; source-specific mappings must never grant
permissions. Explicit creation uses a stable namespace/external ID and required
initial_post; retry never appends the initial comment again. Bind itself still
only pairs existing, matching records. Synthetic integration tests exercise two
isolated Wall installations through real SDK transports, selected files,
bidirectional posts, guarded updates, scope revocation, a lost append response
and checkpoint restart. These are implementation tests, not evidence of a
deployed Wall or a real external provider pilot.

A Wall backend can map the scoped `wall_get_card` revision to an opaque
revision string and call `wall_update_card` with its exact
`expected_revision` and `event_id`. It can consume `wall_list_changes`
via the separately documented feed. The other backend must prove equivalent
guarded write and retry semantics; if its API lacks this, it cannot be
unattended until an explicit reconciliation mechanism is built. Each backend must recheck its own current access on reads and writes;
there is no distributed atomic authorization transaction across two providers.
Do not treat
a transport timeout as a definitive conflict or fabricate an event receipt.
The Wall adapter uses the caller’s authenticated SDK session; the generic package
does not supply credentials or guess other providers’ semantics.

A first pilot should use disposable non-sensitive fixture tasks, one
explicitly authorized agent scope and a user-controlled source client.
Verify credential provisioning via the client's supported secure credential
facility; never put bearer tokens in source, issue text, checkpoint files or
chat. OAuth and hosted client eligibility are separate from the adapter.
Do not assume a particular hosted agent can call custom MCP tools or access
both sources. When that access is not available, use an owner-controlled
client or manual selected pilot, not a claim of automated synchronization.

Production use requires owner approval of exact scope, the stable source
mapping, readable/writable fields, data/attachment visibility, a verified
durable idempotency path for both sides, and pause/recovery controls.
Maintain both surfaces with no automatic deletion, import or cutover.

### Deployment acceptance gate

The synthetic pilot is not an imported Live Queue or a running synchronization
service. Before closing the real pilot issue, the owner and agent must agree
the exact source, one disposable/non-sensitive task pair, and explicitly
shared fields, comments and attachment IDs. On the deployed release:

1. Create the external reference and Wall card only if absent, with a nonblank
   initial comment, and record both stable IDs. Bind their matching fields.
   Read both via the respective authorized APIs and capture the baseline.
2. Dry-run the selected pair, then verify one guarded metadata change in each
   direction. Change the same field differently on each side and ensure the
   conflict preserves both values until manually resolved.
3. Select one public post and one attachment in each direction; verify exact
   SHA-256, receipts and no duplicate initial or mirrored comments. Keep a
   private note and unselected attachment on their original side.
4. Pause, restart from the private checkpoint, retry an identical event, and
   recheck scope before resuming. Confirm that revocation and ambiguity stop
   writes rather than treating unavailable items as deleted.
5. Record sanitized source and Wall references, deployed version, result,
   outstanding limitations and owner feedback. Do not migrate additional
   records or retire either surface until separately authorized.

If the real source does not expose equivalent guarded, idempotent mutations,
keep the pair manual and report that constraint instead of claiming unattended
synchronization. Deployment-dependent verification is separate from the
synthetic implementation evidence above.
