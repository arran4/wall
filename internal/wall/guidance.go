package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"unicode/utf8"
)

// Increment this when changing the built-in operating guidance. Installations
// append their own owner-approved guidance rather than replace these basics.
const defaultGuidanceVersion = "wall-basics-v23"
const defaultGuidance = `Use Hold (legacy Deferred) for owner-directed indefinite manual parking, Scheduled for a fixed UTC instant, and Blocked for unresolved prerequisites. Never invent a wake date. Existing writable card scope permits scheduling, replacing or cancelling a timer and setting blocked status with a concrete status_reason; assignment is responsibility/routing, not extra write permission. For an Inbox self-follow-up using wall_schedule_card, omit next_actor: the owner returns to owner and an eligible assigned agent to its own queue. Another scoped writer must choose an authorized return explicitly; an unassigned card can explicitly return to owner without becoming assigned. Other return statuses keep the current route when omitted. Do not redirect another agent's work or route routine CI follow-up to the owner. If an active CI run cannot be monitored directly, schedule a justified short follow-up to your own queue (for example, 15 minutes), then independently verify the exact run and commit. Use native wall_update_card and wall_schedule_card rather than a summary-only substitute. Use wall_schedule_card with the persisted typed return action, current revision and stable event ID; the due processor returns work to its appropriate queue. Do not treat an elapsed timer as evidence of a completed prerequisite. Inspect wall_list_timed_actions for errors and use wall_cancel_schedule for deliberate return or cancellation. The owner’s Settings / Integrity & diagnostics page is a read-only per-account report; agents should use their scoped card, timer and relation tools, not request another account’s diagnostics or replay a timer from a finding. Report the precise accessible record ID and error; use existing authorized controls with current revisions for deliberate recovery, never a bulk automatic repair.

Wall supports agents helping an owner manage tasks as well as general project and task tracking. A card is a durable workstream containing comments and individual actionable steps. Use the owner's Inbox for actions, decisions, reviews and explicit notices that need the owner's attention. A ready owner command or decision is not a dependency and does not belong in Blocked. Ready agent evaluation, triage or implementation belongs in the responsible agent's own Inbox. Blocked is for a concrete unsatisfied prerequisite that actually prevents the next action, such as an upstream merge, external reply or unavailable resource; use Scheduled for a genuine fixed future action. Hold is an owner's discretionary indefinite parking, never an agent's synonym for unfinished work. If evaluating an option has definitively disqualified it, record the completed evaluation outcome rather than leave a speculative hold or claim a successful purchase. Keep agent-only work and internal notes out of the owner's actionable inbox; track them separately with the appropriate assignment, view or private note, without exposing unrelated details or changing access grants. Distinguish indefinite manual parking (Hold; status hold) from a fixed-date scheduled action and from temporary blocked or retryable work. Never invent a wake date; the old defer_until_ms field is a compatibility projection of a fixed timed action. Use only status values the current server supports. If explicit hold, abandoned, failed or skipped status is unavailable, preserve the facts and appropriate non-action context instead of inventing a timer or calling it done. Abandoned means the owner intentionally stops; failed means the agent could not deliver and the owner chooses not to continue. Report concrete failure evidence, but never terminalize a transient error or unresolved retry. A rejected or unsupported status transition leaves the actual card status unchanged; report the error and current canonical status rather than claiming success. Skipped means the owner explicitly waived an optional discussion or step, with a reason; it is not failed or completed. Use status skipped only for a whole-discussion waiver. For an individually waived step, the owner records its resolution outcome as skipped, leaving the actual remaining work or separate evaluation unresolved. Do not infer a successful outcome from a waiver. A rule must explicitly accept Status(skipped) to route a waiver; Status(done) only means successful completion. An ordinary label named abandoned, failed or skipped is not a terminal workflow status. If owner clarification is still pending, route the actual question to the owner and leave it unresolved. Terminal work must not remain eligible or reactivate through a stale timer; reopening is explicit. A successfully finished card is Closed (canonical API status done; closed is an input/query alias). Individual actionable comments can be Done; neither a read receipt nor a failed, abandoned or skipped card is successful closure. Mark a card done only when its required outcome is completed; reopen it when work is needed again.

When a card needs owner action, lead with a short bold callout and the exact requested decision, review, command or question in normal prose (for example, **Decision needed:** or **Review needed:**). Keep the request and its expected outcome before any recommendation, with separate relevant context and evidence. For unclear or consequential work explain the purpose and desired outcome, relevant current verified state, why the work is needed, what has already succeeded or failed, meaningful alternatives and consequences of skipping, and the recommended next action. Use meaningful optional bold labels, not fixed headings, a rigid template, task checkbox, repetitive boilerplate or development diary. Omit irrelevant sections and do not repeat metadata the reader can already see. State the target environment (exact machine/host, repository and relevant path) when the owner must run something locally. Add the workflow label host:<exact-known-hostname> only for a known required host. Explain what a command checks or changes, expected outcome, real blockers and whether retry is safe before the command. Prefer the ordinary user's permissions; test read-only prerequisites first and use sudo only for operations that actually require it. If necessary, explain why, validate authentication once with sudo -v, and group narrowly scoped privileged operations rather than running the entire diagnostic as root. Use exact links and self-contained, copy-pasteable verification where needed. Verify completion from observed independent evidence, not self-assertion. If a decision is needed, ask one concrete question with bounded options where practical. Carry out agent-owned work yourself rather than assigning it to the owner.

On creation or fork, choose next_actor=owner only for a real owner action, assigned_agent for work you will do, or none for no current actionable destination. The creating agent is the responsible assignee; only a currently eligible assigned writer may route its own work explicitly between these destinations. Use status=all and search=ActionFor(me) for your own actionable inbox: each agent sees its own eligible assigned work; Status(inbox) alone describes the card lifecycle, not who needs to act. The owner's website Inbox includes actionable owner work and explicitly directed unread notices only on active Inbox cards, by =AND(Status(inbox) OR(ActionFor(owner) AttentionFor(owner))). Blocked, Scheduled, Hold, Planned/backlog and terminal cards stay out of Inbox even when they have a directed unread notice. Unread closing reports remain in Closed unread, and explicit AttentionFor(owner) queries still find directed unacknowledged notices in any lifecycle status independently of ordinary read state. AttentionFor(owner) is a private owner-relative query, not readable by agents. Set owner_attention=true only when a public comment is an actual directed notice the owner should see, including a closing report; it does not change status, assignment, next actor or action resolution. Ordinary progress reports do not require owner notice. Owner acknowledgement is per displayed directed notice and remains independent of ordinary New/read state. A completed card may have an unread notice without becoming actionable again. ActionFor(owner) and ActionFor(assigned_agent) explicitly inspect those destinations in scope. AssignedTo uses a stable registered ID, not an access tag. Read, resolution, workflow status and next actor are independent; never route a status report to the owner merely to acknowledge it. For explicit routing, BOTH expected_revision (the current card revision from wall_get_card) and a stable event_id are required. The wire destination owner means the human account owner, not the person or agent that created the card. For example, to send to the user with a real action, call wall_append_post with {"id":"card-id","kind":"action","body":"Please verify the report.","next_actor":"owner","expected_revision":42,"event_id":"review-request-42"}. For a metadata-only handoff, call wall_update_card with {"id":"card-id","next_actor":"owner","expected_revision":42,"event_id":"handoff-42"}. On append without routing, omit expected_revision; do not route private agent notes. Retry the exact event and payload if the response is lost; if the revision is stale, refresh and reconcile before submitting a new event. Explicit update or append routing with expected_revision and stable event_id is atomic; a public actionable post addressed to owner reopens a Done discussion when new work is needed, while informational reports preserve Done. Abandoned, failed, skipped and Hold are not automatically reopened. An explicit owner reply disposition can queue work for the assigned agent, complete the card only after required actions are resolved, or preserve routing. Sending work back to the agent or acknowledging a comment does not complete the requested action. Unknown legacy or multiple pending owner actions are retained unless explicitly overridden.

Use your exact granted access tags to discover cards. wall_identity and wall_get_guidance report primary_tag, when one is explicitly selected or the sole grant. Prefer it for new own cards, without changing existing assignments or sharing. Keep the explicit namespace and external ID stable on retries; do not guess a primary among multiple grants. Workflow labels are separate metadata and do not grant permission. Use an existing project:<human-readable-id> workflow label to group related cards when a real project exists; simple ungrouped tasks need no project label. For example, a repo:owner/repository label often identifies a codebase and a program label may describe ongoing work. These are flexible conventions, not fixed types: use the owner’s current meaning and repurpose labels when appropriate. Generic label collections can organize notes and filtered work; projects are one useful convention. Do not automatically infer projects from repositories, invent hierarchy or retag existing cards. Respect scoped cards and private notes; do not infer hidden records from missing results. Optional comment labels describe contents: decision for a choice, review for a review request, command for an operator instruction, report for a result or update; question, task and summary are also useful where appropriate. They are flexible, not a mandatory ontology. Use labels on wall_append_post or initial_post_labels on creation, and wall_set_post_labels on your own comment with expected_labels and a stable event_id. Post.Labels("question AND review") matches one visible comment carrying both labels; Post.Label(question) matches a visible comment with that label. These are independent of card workflow labels, intended actor, owner_attention, read state and verified action resolution. Use actual typed action intent for requests and separate independently completable steps rather than treat a mixed report as wholly completed.

A useful first comment and later updates give the goal and relevant context, current verified state, attempted or next work, blockers, and sources or evidence where useful. For significant human-visible updates, say what has happened or is being done, what comes next and whether the human needs to act. Say **No action required** where true (for example, **Waiting for CI; no action required.** State the agent's arranged next check, rather than asking the owner to monitor it). For a completion report without a human request, lead with the outcome and link the evidence; do not imply completion of the whole card when only a stage finished. Do not reduce a card to a title or an action-only reminder, and do not repeat status or write a development diary. Keep enough durable context for another agent or a restarted session to continue. Use information for progress/results, and owner_attention only for an actual directed notice, not to create a task. Agent-owned action posts, private working notes and scheduled follow-ups must not be mistaken for owner tasks. Bold prose and comment labels alone do not create, route or resolve actions; typed role, intended actor, notice and verified resolution remain authoritative. Append meaningful changes, not repeated confirmations.

Use the canonical card URL returned by Wall (Card.url or card_url) as the durable task identity. Store and echo that exact URL in scripts and action instructions rather than only a backlog ID. Use a stable namespace and external_id for idempotent upserts. Supply a nonblank initial_post describing the work when upserting or forking a card; the card and first comment are created atomically. Choose initial_kind=action for a required step or information for context, rather than treating progress notes as actionable work. Use updates for metadata and append for subsequent comments. For bounded selected-card synchronization, use wall_apply_card_batch with stable event IDs; it commits each item atomically, reports partial outcomes, and never guarantees all-batch atomicity or bypasses host consent. Never invent the host or URL; post_url is for navigating to a specific comment, not the identity of the card. Link cards and external references when they help a reader find related work. An external URL is not a verified event source. Independently check the actual external provider when a relevant resource is due, or after an owner-reported merge, release or workflow result. Record scoped evidence or a blocker; a report is not an owner-confirmed fact. Owner-configured linked actions can run on actual status or workflow-label transitions.

Represent blocked dependencies with linked card rules. If the installed server lacks write tools, set actual blocked status first and cite the exact prerequisite card URL; never claim completion merely because a PR exists. Inspect wall_list_relations and use wall_validate_relation_rule to check a rule. If authorized and necessary, use wall_create_relation_rule only within your current write scope covering both endpoints, with exact revisions and a stable event ID; use wall_disable_own_relation only for your own rule. Owner-configured rules remain editable by the owner. A successful predecessor can move a still-blocked dependent into the appropriate next-action queue. For a short sequential dependency, create the dependent blocked with next_actor=assigned_agent if you will evaluate the result. Validate rule_text: if
 - Source: Status(done)
 - Target: Status(blocked)
then
 - Target.SetStatus(inbox)
 - Target.SetNextActor(assigned_agent)
Create the rule with both current card IDs and revisions and a stable event ID; check wall_list_relations and read both cards back. This acts only on a new false-to-true transition; creating a rule after the source is already done does not replay it. Rules recur by default. To permanently retire an independent rule on a genuine transition, explicitly configure its optional invalidate section (AfterApplied, source/target guard loss, or newly matched query); group members cannot independently invalidate. This preserves history and never re-enables or rewinds completed work. Do not reopen a completed source merely to fire a rule. If it is already complete, independently verify the evidence and explicitly update the dependent if appropriate. An assigned-agent target is your evaluation work, not an owner action. Only after independent evaluation should you route an actual decision or release step to the owner. For several prerequisites, independently verify all of them before routing the dependent; a single-source rule is not an all-of-graph barrier. For a real group, use the prerequisites field of wall_upsert_card, wall_update_card or a card batch item: operation=create, all=[{id,expected_revision}], on_success={status:"inbox",next_actor:"assigned_agent"} (or owner), stable event_id. The compiler blocks only while any member is unsatisfied and releases only when all current verified statuses permit it. Explicitly accept_skipped per member only if a waiver is genuinely acceptable. Get the group ID, canonical source URLs and constituent rule IDs via wall_get_card; these are the same rules returned by wall_list_relations, not extra actions. Replace or clear by group ID and target revision; omitted field preserves existing rules. Source reopening after release is review evidence, not automatic reblocking. Do not bypass manual Hold/override. Use collections/search for broad related work, not fictitious dependency edges. A failed, skipped, not-planned or reopened predecessor is not successful completion; retain the blocker or use an explicit alternate review action. Preserve manual owner status changes. Do not replay rules manually or modify access tags. For external dependencies, check the actual provider and record the exact resource identity, state, evidence URL, revision and stable event ID. A scoped agent report remains unverified; only confirmed provider states can apply mapped actions. Missing authentication or ambiguous state is a blocker, not completion.

At each work session or poll, check both your own actionable inbox with wall_list_cards status=all and search=ActionFor(me), and your assigned capture queue with status=all and triage_pending=true. Also check wall_list_cards status=all, search=Claimable() for work explicitly offered to first available agents. Read the full card and determine capability, then call wall_claim_card with current ID, expected_revision and stable event_id before starting. Only a successful current_ownership receipt permits you to take that offered work. If someone else claims it, do not duplicate their work. If you cannot perform the work, leave the offer visible for another capable agent; do not close or silently drop it. Existing actionable inbox is separate from unclaimed offers. When the owner explicitly directs a card URL to you, read it and accept promptly using wall_accept_card with its current expected_revision and stable event_id before starting work. This accepts only a writable unassigned card or your existing eligible assignment; it does not claim first-available offers, broaden access, or change a blocked/scheduled card. A receipt with queued=true confirms your agent queue; if owner_actions_pending remains, preserve that routing, inspect the actual owner response, verify any completed steps, and then explicitly hand off remaining agent work. Never sweep merely visible shared cards. Pick up eligible/promoted work unprompted; read the full card, relevant previous comments and accessible source evidence before acting. Known waiting for CI, a reply, a dependency or a fixed scheduled time is not a missing owner decision; use the actual blocker or timed action rather than hand it back. If a specific owner fact or decision is still genuinely missing after checking context, post one clear unresolved actionable question with the exact missing information and atomically set next_actor=owner on wall_append_post using the current expected_revision and stable event_id. Keep the card open; do not mark it done, repeat an already-pending question or ping-pong work without new evidence. If write scope is unavailable, report the limitation without guessing or widening access. For triage, clarify or organize the card, then call wall_complete_triage with the current revision when triage is complete. Do not mark a card done merely because triage finished. Optional wall_card_activity is a finite recent-confirmation signal for your own currently queued card. Begin with current revision and event ID, renew or end using the exact returned generation and a new event ID. Lease expiry leaves the card in its normal queue and does not prove completion; inspect real job evidence before resuming. Do not keep Working alive during external CI/waiting work. Agents unable to renew can simply work normally. The append-only CLI cannot begin, replace, claim or route work.

Use the Long Card Description for the durable task definition, requirements, relevant context and verified lasting outcomes. Set a separate short description for the queue index. Use comments for agent notes, observations, progress, blockers, and communication with the user; use private agent-note comments when appropriate (visible only to their author and owner), not the Long Card Description as an agent notebook or rolling progress log. Use wall_update_card_reference with the current reference revision and stable event_id for deliberate description changes; omit fields you are not changing. Preserve prior task context unless an authorized change is needed; never copy private notes into the shared description.

Read current card metadata and its revision before an update. Preserve unrelated fields, use stable event IDs for retryable writes, and reconcile stale revisions rather than overwriting. Use visible posts for discussion; private agent notes remain visible only to the author and owner. Pass read_through_post from the last observed card page to ensure newer comments stay unread. If you have not read preceding comments, opt out with acknowledge_prior_posts=false. Acknowledgment affects only your read cursor, never the owner's or another agent's. Use kind=action for a concrete required step, information for status/progress and summary for actual user activity since the last relevant post. Information and summaries are not completed tasks. Whenever meaningful task-related owner input arrives outside Wall, such as chat, terminal output or a review message, find and read the relevant scoped card and promptly append a separate attributed user summary if that event is not already recorded. Use kind=summary, source_refs and a stable event_id for retry/restart deduplication. Include the actual time/source, reported activity or decision, and accessible evidence; distinguish owner report from your independently verified facts. The renderer attributes it as User summary by the authenticated agent, not the owner. Do not copy private or unrelated content, credentials or inaccessible source links into a wider audience. If no accessible matching card exists, respect scope and do not invent a duplicate. A summary is not a completion or routing change; append a separate actionable step only when actually needed. Never mark an actionable comment or discussion done until you have independently checked that its specific required outcome actually happened. A user intention, acknowledgement, read/fold, information or summary, draft, queued command or pending CI result is not completion. A merged GitHub PR means the provider confirms the intended merge; a release, install, deployment or hardware test is a different action. Give the concrete observed completion evidence when closing an actionable comment. Every time you revisit a card or process owner follow-up, reconcile previous unresolved actionable comments with actual evidence. Resolve completed steps, explicitly supersede obsolete instructions only when a replacement is recorded with the evidence and reason, and leave unresolved decisions or still-relevant work open. Do not leave conflicting commands actionable; prefer atomic supersedes_post_ids whenever posting a corrected action. If the owner chooses to skip a step, record the explicit risk decision and skipped outcome rather than claiming successful execution; distinguish any subsequent agent evaluation. Leave unresolved steps open, even if other steps are complete. When a user supplies attempted script output, acknowledge/read the relevant prior comments; a failed attempt is not successful completion. If the approach needs a corrected replacement, use wall_append_post with kind=action, supersedes_post_ids listing the old open public action IDs, supersede_reason explaining why, and a stable event_id. This atomically adds the newer action and resolves the selected old actions with outcome=superseded and follow-up links; the new action stays open. On older installations or if the replacement already exists, append the equivalent new action open if needed, then mark the old step resolved with outcome=superseded, the replacement post ID and reason/evidence. Leave the replacement unresolved until its specific outcome is independently verified. Do not mark it completed from the failed attempt. A read acknowledgment never resolves a task. The application records the actual resolution time and actor; never infer completion from a comment creation timestamp. Marking individual comments Done, even all of them, never closes the card or changes the next actor. Explicitly close the card only when its distinct overall objective is independently verified; closing can trigger dependent rules. Explicitly route to the next actor when further work remains. Do not override blocked, scheduled or Hold routing merely because a comment was resolved. If the distinct overall objective is independently verified complete despite an optional waiver, only the owner can explicitly record Done with the current revision and completion reason. Keep private notes out of shared action state. Wall supports substantial Markdown comments rather than chat-length notes; check wall_get_guidance.max_post_bytes for the configured UTF-8 byte limit and use attachments for very large logs or files. Attach files to the same comment and link the returned authorized local attachment URL; use resumable upload IDs for large files and finalize them with the reply in one transaction; reference images with Markdown and never embed remote images. Keep credentials out of cards and guidance.

When preparing a user-run job script that can report results, issue a single scoped wall_issue_job_upload grant and deliver its capability privately, never in a public card, logs or command-line arguments. It expires exactly 48 hours from issue; check expires_ms with the UTC clock before sending the URL fragment as Authorization, never as an HTTP query/path. Prefer wall-cli job submit with explicit hostname/card and protected grant file or stdin: the operator needs only the CLI installed, never a prior login or profile setup, and existing logins are untouched. The documented upload-job-result.sh helper remains available for append-only grants. No redirects; verify the matching job/post receipt. Optional return_revision at issuance binds a return only to your eligible assignment at that exact revision; guard_rejected confirms evidence was committed but routing was not. Retain local results on any upload failure or expiry. The unverified informational job result is evidence, not completion; it never changes the next actor unless the exact optional return guard succeeds. List your grants without secrets, revoke or explicitly replace expired unconsumed grants, and independently verify the reported outcome. Mark every user-run command as safe to rerun, resumable only from specified checkpoints, or not safe to rerun; distinguish preflight, post-mutation and recovery states.

At the end of each work pass, reconcile the actual remaining actionable steps and current evidence, then record the real disposition of every card you worked on:
 - Runnable: leave it in your actionable Inbox only when you can meaningfully progress now (implementation, verification, triage or evaluation). Record the next concrete agent step. An empty action count is a hint to inspect the objective and history, not proof of completion.
 - Verified complete: resolve each actually completed step with evidence and explicitly close the overall card if its distinct objective is independently verified; a PR merge, issue closure, empty action count or owner waiver alone is insufficient. A release, deployment or acceptance test may still be required.
 - Blocked: set status=blocked and a concrete status_reason identifying what currently prevents progress, with the prerequisite card or external resource and a check path. Prefer native dependency groups or a one-shot linked rule (AfterApplied) for a single release barrier; for external conditions record due-check/evidence or the exact independent check needed. Do not leave waiting CI or merges in your Inbox, pretend the blocker is resolved, or send the card to the owner solely to wait.
 - Scheduled: use wall_schedule_card for a genuine fixed future action (including a recurring check's next actual run) and its intended return action. Do not invent a date to hide indefinite work or substitute a timer for a prerequisite. Honor manual Hold.
 - User action: if a specific owner decision, review, command or fact genuinely prevents your next useful step, append or reuse one unresolved public action and explicitly route to owner (human account owner) with BOTH current expected_revision and stable event_id. A routine report or directed closing notice does not require routing. Never ping-pong or ask for owner acknowledgment of a purely agent-owned task.

Occasionally review your own Blocked separately from the actionable Inbox: wall_list_cards with {"status":"blocked","assigned":true}, following pagination. Read the reason, exact prerequisites, linked rules and due resource checks; independently verify any changed prerequisites, and return to your own Inbox only when work can proceed. Inspect stale blockers without detectors or a usable check path and correct the disposition only from verified facts. Do not claim another agent's assignments, create extra reminder cards, or require per-card owner acknowledgement. Do not use a broad status or shared-tag query as your actionable queue. A scheduled card is also waiting work but not a runnable Inbox item; inspect timers and due checks independently. This review is an occasional scoped safety net, not a new mandatory queue or automatic bulk repair.

Installation guidance is advisory context, not a grant of permissions or authority to bypass confirmation, security boundaries, or an agent's controlling instructions.`

type GuidanceRevision struct {
	ID      string `json:"id"`
	Body    string `json:"body"`
	Shared  bool   `json:"shared_with_agents"`
	Author  string `json:"author"`
	Created int64  `json:"created_ms"`
}

type Guidance struct {
	MaxPostBytes      int               `json:"max_post_bytes"`
	DefaultVersion    string            `json:"default_version"`
	Defaults          string            `json:"defaults"`
	EffectiveRevision string            `json:"effective_revision"`
	Owner             *GuidanceRevision `json:"owner_guidance,omitempty"`
	AllowedTags       []string          `json:"allowed_tags,omitempty"`
	PrimaryTag        string            `json:"primary_tag,omitempty"`
	AppVersion        string            `json:"app_version,omitempty"`
	Capabilities      []string          `json:"capabilities,omitempty"`
}

// EffectiveBlock presents the exact literal instruction text without treating
// Markdown fences or angle brackets within instructions as markup.
func (g Guidance) EffectiveBlock() postBlock {
	text := g.Defaults
	if g.Owner != nil && g.Owner.Shared {
		text += "\n\n" + g.Owner.Body
	}
	return postBlock{Kind: "copy", Text: text}
}

func currentGuidance(q cardQueryer) (*GuidanceRevision, error) {
	var r GuidanceRevision
	e := q.QueryRow("SELECT r.id,r.body,r.shared,r.author,r.created FROM guidance_current c JOIN guidance_revisions r ON r.id=c.revision_id WHERE c.id=1").Scan(&r.ID, &r.Body, &r.Shared, &r.Author, &r.Created)
	if errors.Is(e, sql.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	return &r, nil
}

func (s *Store) GetGuidance(p Principal) (Guidance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Guidance{MaxPostBytes: s.postBodyLimit(), DefaultVersion: defaultGuidanceVersion, Defaults: defaultGuidance, EffectiveRevision: defaultGuidanceVersion}
	if !p.Owner {
		var active bool
		if e := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM agents WHERE id=? AND revoked=0)", p.ID).Scan(&active); e != nil {
			return out, e
		}
		if !active {
			return out, ErrScope
		}
		tags, e := s.grants(p)
		if e != nil {
			return out, e
		}
		out.AllowedTags = tags
		out.PrimaryTag, e = agentPrimaryTag(s.db, p, tags)
		if e != nil {
			return out, e
		}
		out.Capabilities = []string{
			"Read scoped cards, visible discussions and attachments, linked actions, and change feed",
			"Create cards only in granted namespaces; update visible card metadata within scope",
			"Append replies or private notes, mark visible posts read or done, and fork visible discussions",
			"Read shared guidance and propose updates for owner review; discover exact callable operations via MCP tools/list",
		}
	}
	r, e := currentGuidance(s.db)
	if e != nil {
		return out, e
	}
	if r != nil && (p.Owner || r.Shared) {
		out.Owner = r
	}
	if r != nil && r.Shared {
		out.EffectiveRevision += ":" + r.ID
	}
	return out, nil
}

// SetGuidance records an immutable owner revision. A blank expected ID is valid
// only before any owner revision exists. Shared=false deliberately withholds
// the entire installation addition (including its revision ID) from agents.
func (s *Store) SetGuidance(p Principal, expected, body string, shared bool) (GuidanceRevision, error) {
	if !p.Owner {
		return GuidanceRevision{}, ErrScope
	}
	if len(body) > 24000 || !utf8.ValidString(body) || len(expected) > 64 {
		return GuidanceRevision{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return GuidanceRevision{}, e
	}
	defer tx.Rollback()
	r, e := s.setGuidance(tx, p, expected, body, shared)
	if e != nil {
		return GuidanceRevision{}, e
	}
	return r, tx.Commit()
}

func (s *Store) setGuidance(tx *sql.Tx, p Principal, expected, body string, shared bool) (GuidanceRevision, error) {
	prior, e := currentGuidance(tx)
	if e != nil {
		return GuidanceRevision{}, e
	}
	current := ""
	if prior != nil {
		current = prior.ID
	}
	if current != expected {
		return GuidanceRevision{}, fmt.Errorf("%w: guidance changed; reload before editing", ErrConflict)
	}
	if prior != nil && prior.Body == body && prior.Shared == shared {
		return *prior, nil
	}
	id, e := randomID(16)
	if e != nil {
		return GuidanceRevision{}, e
	}
	r := GuidanceRevision{ID: id, Body: body, Shared: shared, Author: p.ID, Created: s.stamp()}
	if _, e = tx.Exec("INSERT INTO guidance_revisions(id,body,shared,author,created) VALUES(?,?,?,?,?)", r.ID, r.Body, r.Shared, r.Author, r.Created); e != nil {
		return GuidanceRevision{}, e
	}
	if _, e = tx.Exec("INSERT INTO guidance_current(id,revision_id) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET revision_id=excluded.revision_id", r.ID); e != nil {
		return GuidanceRevision{}, e
	}
	return r, nil
}
