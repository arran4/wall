package wall

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// WorkQueueArgs gives each independently paged view its own continuation.
// No total is implied by the returned page length.
type WorkQueueArgs struct {
	Limit            int  `json:"limit,omitempty" jsonschema:"Cards per view, default 20, maximum 50."`
	ActionableOffset int  `json:"actionable_offset,omitempty"`
	CaptureOffset    int  `json:"capture_offset,omitempty"`
	ClaimableOffset  int  `json:"claimable_offset,omitempty"`
	IncludeWaiting   bool `json:"include_waiting,omitempty" jsonschema:"Include separately paged Blocked and Scheduled cards assigned to you, for occasional review only."`
	BlockedOffset    int  `json:"blocked_offset,omitempty"`
	ScheduledOffset  int  `json:"scheduled_offset,omitempty"`
}

type WorkQueueCard struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	URL           string `json:"url"`
	Revision      int64  `json:"revision"`
	Status        string `json:"status"`
	NextActor     string `json:"next_actor"`
	UpdatedMS     int64  `json:"updated_ms"`
	TriagePending bool   `json:"triage_pending,omitempty"`
	CanClaim      bool   `json:"can_claim,omitempty"`
	StatusReason  string `json:"status_reason,omitempty"`
	WaitingKind   string `json:"waiting_kind,omitempty"`
	RoutingIssue  string `json:"routing_issue,omitempty"`
	DueMS         int64  `json:"due_ms,omitempty"`
}

type WorkQueuePage struct {
	Cards      []WorkQueueCard `json:"cards"`
	NextOffset *int            `json:"next_offset,omitempty"`
}

type WorkQueue struct {
	WriteAvailable bool           `json:"write_available"`
	Actionable     WorkQueuePage  `json:"actionable"`
	Capture        WorkQueuePage  `json:"capture"`
	Claimable      WorkQueuePage  `json:"claimable"`
	Blocked        *WorkQueuePage `json:"blocked,omitempty"`
	Scheduled      *WorkQueuePage `json:"scheduled,omitempty"`
}

// GetWorkQueue uses the same predicates and enrichment as List. All views
// are sampled under the store mutex; no thread fetch, read acknowledgement,
// agent-seen mark, offer claim, assignment, or timer is changed.
func (s *Store) GetWorkQueue(p Principal, in WorkQueueArgs, write bool) (WorkQueue, error) {
	out := WorkQueue{WriteAvailable: write}
	if p.Owner {
		return out, ErrScope // This is the agent workflow, not the owner's multi-agent index.
	}
	if in.Limit == 0 {
		in.Limit = 20
	}
	if in.Limit < 1 || in.Limit > 50 || (!in.IncludeWaiting && (in.BlockedOffset != 0 || in.ScheduledOffset != 0)) {
		return out, ErrInvalid
	}
	for _, offset := range []int{in.ActionableOffset, in.CaptureOffset, in.ClaimableOffset, in.BlockedOffset, in.ScheduledOffset} {
		if offset < 0 || offset > 100000 {
			return out, ErrInvalid
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var active bool
	if e := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM agents WHERE id=? AND revoked=0)", p.ID).Scan(&active); e != nil {
		return out, e
	}
	if !active {
		return out, ErrScope
	}
	page := func(f Filter) (WorkQueuePage, error) {
		f.Limit = in.Limit
		result := WorkQueuePage{Cards: []WorkQueueCard{}}
		pg, e := s.listLocked(p, f)
		if e != nil {
			return result, e
		}
		result.NextOffset = pg.NextOffset
		for _, c := range pg.Cards {
			entry := WorkQueueCard{ID: c.ID, Title: c.Title, URL: c.URL, Revision: c.Revision, Status: c.Status, NextActor: c.NextActor, UpdatedMS: c.Updated, StatusReason: c.StatusReason, WaitingKind: c.WaitingKind, RoutingIssue: c.RoutingIssue, CanClaim: write && c.CanClaim}
			entry.TriagePending = c.Assignment != nil && c.Assignment.Pending
			if c.Schedule != nil {
				entry.DueMS = c.Schedule.DueMS
			}
			result.Cards = append(result.Cards, entry)
		}
		return result, nil
	}
	var e error
	if out.Actionable, e = page(Filter{Status: "all", Search: "ActionFor(me)", Offset: in.ActionableOffset}); e != nil {
		return out, e
	}
	// A capture parked in a non-inbox lifecycle status must not masquerade
	// as active work. Advanced List(TriagePending) still includes such rows.
	if out.Capture, e = page(Filter{Status: "inbox", TriagePending: true, Offset: in.CaptureOffset}); e != nil {
		return out, e
	}
	out.Claimable = WorkQueuePage{Cards: []WorkQueueCard{}}
	if write {
		if out.Claimable, e = page(Filter{Status: "all", Search: "Claimable()", Offset: in.ClaimableOffset}); e != nil {
			return out, e
		}
	}
	if in.IncludeWaiting {
		blocked, e := page(Filter{Status: "blocked", Assigned: true, Offset: in.BlockedOffset})
		if e != nil {
			return out, e
		}
		scheduled, e := page(Filter{Status: "scheduled", Assigned: true, Offset: in.ScheduledOffset})
		if e != nil {
			return out, e
		}
		out.Blocked, out.Scheduled = &blocked, &scheduled
	}
	return out, nil
}

func (a *App) registerWorkQueueTool(srv *mcp.Server, p Principal, write bool) {
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_get_work_queue", Annotations: readToolHints(), Description: "Poll your agent's actionable Inbox, assigned active capture/triage and eligible first-available offers in one read-only call. Compact cards contain current IDs, URLs and revisions, not discussions. A capture may also be actionable; triage it first, never process twice. Read full cards before acting and claim offers atomically. Optional include_waiting adds only your assigned Blocked/Scheduled for occasional review, including existing waiting_kind and scoped routing_issue, not work to claim. Each view has its own next_offset; these continue the live sorted list, not a frozen snapshot. write_available=false means no writes or claims are available. No assignment, read acknowledgement, or mutation."}, func(_ context.Context, _ *mcp.CallToolRequest, v WorkQueueArgs) (*mcp.CallToolResult, WorkQueue, error) {
		x, e := a.store.GetWorkQueue(p, v, write)
		fix := func(pg *WorkQueuePage) {
			if pg != nil {
				for i := range pg.Cards {
					pg.Cards[i].URL = a.cardCanonicalURL(pg.Cards[i].ID)
				}
			}
		}
		fix(&x.Actionable)
		fix(&x.Capture)
		fix(&x.Claimable)
		fix(x.Blocked)
		fix(x.Scheduled)
		return nil, x, safeError(e)
	})
}

type GuidanceViewArgs struct {
	Format string `json:"format,omitempty" jsonschema:"full (default legacy), compact, or topic."`
	Topic  string `json:"topic,omitempty" jsonschema:"Topic ID when format is topic; discover topics from compact guidance."`
}
type GuidanceTopic struct {
	ID      string `json:"id"`
	Summary string `json:"summary"`
}

// Embedding preserves the exact legacy response fields for no arguments.
// The canonical/default/effective revision remains the full source version.
type GuidanceView struct {
	Guidance
	Format      string          `json:"format,omitempty"`
	ViewVersion string          `json:"view_version,omitempty"`
	Topic       string          `json:"topic,omitempty"`
	Topics      []GuidanceTopic `json:"topics,omitempty"`
}

const compactGuidanceVersion = "wall-compact-v3"
const compactAgentWorkflow = `Wall agent workflow (advisory, no additional permission):
1. Poll wall_get_work_queue each session; follow pagination and include read cards. Progress your own eligible assigned_agent cards to verified completion, real blocker, fixed scheduled wait or owner question; continue other actionable cards. If the session must end, record the concrete next step and leave runnable work queued. Triage active captures (wall_complete_triage with current revision) before action, and inspect offered cards before wall_claim_card with ID, current expected_revision and stable event_id; only current_ownership=true permits work. If explicitly directed to a card URL, read it and call wall_accept_card with current revision and stable event ID; never sweep merely visible work, steal assignments or bypass blocked/scheduled state. Read full card, discussion and relevant source evidence before acting. Respect write_available, current access tags and owner additions.
2. Keep ready work with its responsible actor. For any genuine question requiring the owner's answer or other real human action, lead with a short bold callout and exact request; use wall_append_post with kind=action for one precise unresolved action addressed to owner (the account owner, not card creator) and route next_actor=owner atomically; for your own work use assigned_agent. Reuse a pending question; don't route rhetorical, internal or agent-directed questions. Every routing change requires both current expected_revision and stable event_id; omit revision on nonrouting append. Retry the exact event/payload on lost response, re-read and reconcile stale revisions. No assumed permission or implicit completion from a reply, read or claim.
3. At the end of a pass reconcile actual open actions. Record progress as information, required next step as action, verified owner activity as summary with source_refs/stable event ID. Human-visible updates say what happened/is underway, next work and **No action required** when true. Use meaningful optional labels (decision, review, command, report); labels and prose do not route or resolve actions. owner_attention is only a directed notice, not an owner task. Use wall_set_post_done only with concrete independent evidence; supersede obsolete instructions atomically using supersedes_post_ids and reason, leaving replacement open. Explicitly close via wall_update_card only when the overall objective is independently verified. Keep open work agent-assigned, owner-assigned, or genuinely waiting; do not leave ready work languishing or hide it in Blocked.
4. For unsatisfied dependencies use Blocked with the concrete reason/link/rule; use wall_schedule_card (Scheduled) with exact due time and typed return action for a known future time. Hold is owner-directed indefinite parking only. Waiting for CI, reply or prerequisite is not a human decision. Occasionally review your own Blocked separately and reactivate only on evidence. No invented timers, fake completion or automated bulk transition. Optional Working lease is recent confirmation, not completion; never renew it during waiting.
5. Maintain the durable shared card description/reference for task definition and lasting context; use comments for progress, blockers and agent working notes (private notes only where appropriate). Use scoped namespaces, stable IDs/canonical URLs; do not expose secrets, invent access or impersonate the owner. Request exact task-bound CLI/job grants if needed, never credentials in posts.
Read topical details before unfamiliar operations; full legacy guidance and MCP tools/list remain available.`

type guidanceTopicSpec struct {
	GuidanceTopic
	Prefixes []string
}

// Topic views are verbatim sections of the canonical guidance, never a
// second long maintenance copy. New paragraphs remain in full guidance and
// the other topic until assigned explicitly.
var guidanceTopicSpecs = []guidanceTopicSpec{
	{GuidanceTopic{"workflow", "Queue discovery, triage, ownership and end-of-pass dispositions"}, []string{"Wall supports agents", "At each work session", "At the end of each work pass", "Occasionally review"}},
	{GuidanceTopic{"routing", "Owner action callouts, routing, creation, revisions and receipts"}, []string{"On creation or fork", "When a card needs owner action"}},
	{GuidanceTopic{"scope", "Exact scope, search, canonical IDs, links and descriptive labels"}, []string{"Use your exact granted access tags", "Use the canonical card URL"}},
	{GuidanceTopic{"waiting", "Blocked, scheduled, hold, prerequisites and rule effects"}, []string{"Use Hold", "Represent blocked dependencies"}},
	{GuidanceTopic{"comments", "Card context, human-visible progress, notes, evidence and supersession"}, []string{"A useful first comment", "Maintain the shared Notes", "Use the Long Card Description", "Read current card metadata"}},
	{GuidanceTopic{"cli", "Scoped script result, job and CLI grant handling"}, []string{"When preparing a user-run job script"}},
	{GuidanceTopic{"other", "Additional canonical installation and safety guidance"}, nil},
}

func guidanceSection(paragraph string) string {
	for _, spec := range guidanceTopicSpecs {
		for _, prefix := range spec.Prefixes {
			if strings.HasPrefix(paragraph, prefix) {
				return spec.ID
			}
		}
	}
	return "other"
}

func selectGuidanceView(g Guidance, in GuidanceViewArgs) (GuidanceView, error) {
	out := GuidanceView{Guidance: g}
	switch in.Format {
	case "", "full":
		if in.Topic != "" {
			return out, ErrInvalid
		}
		return out, nil
	case "compact":
		if in.Topic != "" {
			return out, ErrInvalid
		}
		out.Defaults = compactAgentWorkflow
		out.Format = "compact"
		for _, spec := range guidanceTopicSpecs {
			out.Topics = append(out.Topics, spec.GuidanceTopic)
		}
	case "topic":
		var found bool
		for _, spec := range guidanceTopicSpecs {
			if spec.ID == in.Topic {
				found = true
				break
			}
		}
		if !found {
			return out, ErrInvalid
		}
		var details []string
		for _, paragraph := range strings.Split(g.Defaults, "\n\n") {
			if guidanceSection(paragraph) == in.Topic {
				details = append(details, paragraph)
			}
		}
		out.Defaults = strings.Join(details, "\n\n")
		out.Format, out.Topic = "topic", in.Topic
	default:
		return out, ErrInvalid
	}
	out.ViewVersion = compactGuidanceVersion
	return out, nil
}
