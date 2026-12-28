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

The first Go package implements conditional shared **metadata** only. It does
not yet mirror comments, attachments, owner-private notes, source-specific
read/resolved semantics or actual provider operations. The tests use synthetic
in-memory source records and a real private checkpoint file, including
simulated lost response, concurrent revisions and scope loss across restart.

A Wall backend can map the scoped `wall_get_card` revision to an opaque
revision string and call `wall_update_card` with its exact
`expected_revision` and `event_id`. It can consume `wall_list_changes`
via the separately documented feed. The other backend must prove equivalent
guarded write and retry semantics; if its API lacks this, it cannot be
unattended until an explicit reconciliation mechanism is built. Each backend must recheck its own current access on reads and writes;
there is no distributed atomic authorization transaction across two providers.
Do not treat
a transport timeout as a definitive conflict or fabricate an event receipt.
The package intentionally does not implement HTTP authentication or
source-specific API calls.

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
