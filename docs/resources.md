# External resource actions

On a card, expand **External resource actions** and add a structured GitHub or GitLab reference. Use the provider's repository/project path, resource type, and exact numeric ID or tag; a GitHub job also needs its parent run ID. GitHub references use github.com. GitLab references accept an explicitly selected HTTPS origin, including self-hosted installations. Optionally require the checked commit SHA and branch to match. The displayed URL is navigation, not evidence by itself. The server does not fetch arbitrary URLs.

Supported identities include GitHub issues, pull requests, releases, tags, workflow runs and jobs, and GitLab issues, merge requests, releases, tags, pipelines and jobs. Record the distinct state rather than guessing it from the presence of a link:

- Issues: open, completed, not planned, or closed with unknown reason.
- Pull/merge requests: open, draft, merged, or closed unmerged.
- Releases: draft, published, prerelease, or missing. Tags: present or missing.
- Runs/pipelines/jobs: queued, running, success, failure, cancelled, skipped, timed out, action required, or neutral.

Check the actual provider, including the exact branch/commit or tag when relevant; a closed issue is not automatically completed, and a tag navigation link alone is not proof that an exact tag exists. Report a blocker (authentication required, rate limited, ambiguous or unavailable) instead of guessing a state.

## Observe and verify

A resource has a check interval, a due hint, and a revision. The owner can pause or resume due hints; no polling daemon or webhook receiver is installed. Agents should check relevant provider state proactively, particularly after merge, publication or CI activity, and list due checks for the cards they are allowed to see.

An agent can report evidence using the current resource revision, a stable event ID, state or blocker, canonical provider link (optionally a fragment), check time and provider update time if known. Include observed commit/branch when required. Agent reports are explicitly **unverified**. Repeated identical events return their original receipt; changed input with the same key, stale revisions and older checked/provider timestamps conflict rather than overwrite evidence. Blockers do not change the last confirmed state.

The owner can also record a report. After independently checking the provider, confirm the latest report with the current resource and card revisions. Only the owner can do this. A stale check must be refreshed. Confirmation preserves the observation history and identifies it as owner-confirmed; it is not a cryptographic connector verification.

## Apply a state action

Edit a compact rule bound to the exact resource ID displayed in the editor. For example:

```text
if
 - Resource: "EXACT_RESOURCE_ID"
 - VerifiedState: "merged"
 - Target: Status("blocked") AND NOT Label("hold")
then
 - Target.SetStatus("inbox")
 - Target.AddLabel("merge:verified")
```

The resource editor shows valid states for its provider and kind. Multiple Target lines are ANDed. Conditions and typed status/label actions use the same grammar as linked-card rules; an external rule has a separate verified-state event gate. Editing an old mapping shows its equivalent rule text without changing the stored action. Copying a rule from another resource is rejected. Example: when a pull request is verified merged, move a currently blocked card to inbox and add `merge:verified`. An existing linked-card rule can then unblock a dependent card. A merely closed PR does not trigger that mapping.

Only a transition into a different owner-confirmed state runs the matching action. Confirming the same state again, adding a mapping after a state was already confirmed, reporting a blocker, or replaying an existing confirmation does not repeat it. Target conditions protect manual moves; card or resource revisions that changed since the form was loaded must be refreshed. Confirmation, mapped changes and linked-card cascades commit atomically. Actions never change access tags, deferral, or unrelated card metadata.

External authenticated connector verification, signed webhook wake hints and bounded automatic polling remain separate follow-ups. No external write, merge, release or deployment is performed by Wall.
