package wall

import (
	"context"
	"encoding/base64"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"strings"
	"time"
)

type principalKey struct{}
type mcpAuth struct {
	Principal Principal
	Write     bool
}
type identityResult struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	AllowedTags []string `json:"allowed_tags"`
	PrimaryTag  string   `json:"primary_tag,omitempty"`
	BaseURL     string   `json:"base_url"`
}
type getArgs struct {
	MetadataBefore int64  `json:"metadata_before_revision,omitempty"`
	ID             string `json:"id"`
	After          int64  `json:"after_post,omitempty"`
	Limit          int    `json:"limit,omitempty"`
}
type postArgs struct {
	Labels                []string `json:"labels,omitempty"`
	OwnerAttention        bool     `json:"owner_attention,omitempty"`
	NextActor             string   `json:"next_actor,omitempty" jsonschema:"Route to owner (human account owner, not creator), assigned_agent or none. Requires BOTH current expected_revision and stable event_id; public posts only."`
	ExpectedRevision      *int64   `json:"expected_revision,omitempty" jsonschema:"Current positive card revision from wall_get_card; required with next_actor and otherwise omitted."`
	AcknowledgePriorPosts *bool    `json:"acknowledge_prior_posts,omitempty"`
	ReadThroughPost       *int64   `json:"read_through_post,omitempty"`
	ID                    string   `json:"id"`
	EventID               string   `json:"event_id,omitempty" jsonschema:"Stable caller-generated ID; required with next_actor. Reuse exact event ID and payload on retry."`
	Body                  string   `json:"body,omitempty"`
	AgentNote             bool     `json:"agent_note,omitempty"`
	Done                  *bool    `json:"done,omitempty"`
	Kind                  string   `json:"kind,omitempty"`
	SourceRefs            []string `json:"source_refs,omitempty"`
	ResolutionEvidence    string   `json:"resolution_evidence,omitempty"`
	SupersedesPostIDs     []int64  `json:"supersedes_post_ids,omitempty" jsonschema:"Open public same-card action IDs replaced by this new action (max 100); use with supersede_reason and stable event_id."`
	SupersedeReason       string   `json:"supersede_reason,omitempty" jsonschema:"Reason the selected prior actions are obsolete; required with supersedes_post_ids."`
	Images                []struct {
		Name   string `json:"name"`
		Base64 string `json:"base64"`
	} `json:"images,omitempty"`
	Files []struct {
		Name   string `json:"name"`
		Base64 string `json:"base64"`
	} `json:"files,omitempty"`
	UploadIDs []string `json:"upload_ids,omitempty"`
}
type readArgs struct {
	ID      string `json:"id"`
	Through int64  `json:"through_post,omitempty"`
}
type postDoneArgs struct {
	Outcome        string `json:"outcome,omitempty"`
	FollowUpPostID int64  `json:"follow_up_post_id,omitempty"`
	Evidence       string `json:"evidence,omitempty"`
	ID             string `json:"id"`
	PostID         int64  `json:"post_id"`
	Done           bool   `json:"done"`
}
type readReceipt struct {
	Read    bool   `json:"read"`
	CardURL string `json:"card_url,omitempty"`
}
type resolutionReceipt struct {
	Done    bool   `json:"done"`
	CardURL string `json:"card_url,omitempty"`
	PostURL string `json:"post_url,omitempty"`
}
type removeLinkReceipt struct {
	Removed bool   `json:"removed"`
	CardURL string `json:"card_url,omitempty"`
}

type imageArgs struct {
	ID string `json:"id"`
}
type imageResult struct {
	Image  ImageRef `json:"image"`
	Base64 string   `json:"base64"`
}

type ruleTextArgs struct {
	RuleText string `json:"rule_text"`
}

func (a *App) mcpServer(p Principal, permission ...bool) *mcp.Server {
	eventsEnabled := !p.Owner && (len(permission) == 0 || permission[0])
	var opts *mcp.ServerOptions
	if eventsEnabled {
		caps := &mcp.ServerCapabilities{Logging: &mcp.LoggingCapabilities{}}
		caps.AddExtension(mcpEventsExtension, nil)
		opts = &mcp.ServerOptions{Capabilities: caps}
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "Wall", Title: "Wall", Version: a.cfg.Version, WebsiteURL: a.cfg.BaseURL, Icons: []mcp.Icon{{Source: a.cfg.BaseURL + "/assets/favicon.svg", MIMEType: "image/svg+xml", Sizes: []string{"any"}}}}, opts)
	if eventsEnabled {
		a.registerOutboundEvents(srv, p, sendOutboundEvent)
		srv.AddReceivingMiddleware(legacyEventCapability)
	}
	a.registerAgentCLITools(srv, p)
	a.registerActionWebhookTools(srv, p, len(permission) == 0 || permission[0])
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_identity", Annotations: readToolHints(), Description: "Return current agent identity, exact allowed scope tags, optional primary_tag (owner preference or sole grant), and base URL. Use primary_tag for new own cards; keep explicit namespace for stable retries."}, func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, identityResult, error) {
		a.store.mu.Lock()
		defer a.store.mu.Unlock()
		tags, e := a.store.grants(p)
		if e != nil {
			return nil, identityResult{}, safeError(e)
		}
		primary, e := agentPrimaryTag(a.store.db, p, tags)
		return nil, identityResult{ID: p.ID, Name: p.Name, AllowedTags: tags, PrimaryTag: primary, BaseURL: a.cfg.BaseURL}, safeError(e)
	})
	a.registerWorkQueueTool(srv, p, len(permission) == 0 || permission[0])
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_get_guidance", Annotations: readToolHints(), Description: "Read versioned built-in guidance and exact owner-approved additions with current access tags. No arguments returns the unchanged full operating basics. Prefer format=compact at session start; its topic IDs can be retrieved individually using format=topic and topic=<id>. Effective revision remains the canonical full guidance revision. Advisory only; never grants permission."}, func(_ context.Context, _ *mcp.CallToolRequest, v GuidanceViewArgs) (*mcp.CallToolResult, GuidanceView, error) {
		x, e := a.store.GetGuidance(p)
		if e != nil {
			return nil, GuidanceView{}, safeError(e)
		}
		x.AppVersion = a.cfg.Version
		view, e := selectGuidanceView(x, v)
		return nil, view, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_propose_guidance", Annotations: additiveToolHints(true), Description: "Propose an installation-wide guidance update for owner review. Use expected_revision from wall_get_guidance, a stable event_id, operation append (new text only) or amend (complete replacement of owner additions, never built-in basics), body and reason. The proposal is not effective until the owner approves it. Do not include secrets or scoped private information."}, func(_ context.Context, _ *mcp.CallToolRequest, v GuidanceProposalInput) (*mcp.CallToolResult, GuidanceProposalReceipt, error) {
		x, e := a.store.ProposeGuidance(p, v)
		if e == nil {
			a.changed("")
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_timed_actions", Annotations: readToolHints(), Description: "List recent scheduled actions and outcomes on a scoped card. Pending, applied, cancelled and needs_review are distinct. No external wake callbacks."}, func(_ context.Context, _ *mcp.CallToolRequest, v getArgs) (*mcp.CallToolResult, []TimedAction, error) {
		n := v.Limit
		if n == 0 {
			n = 20
		}
		x, e := a.store.ListTimedActions(p, v.ID, n)
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_schedule_card", Annotations: mutableToolHints(true), Description: "Schedule one fixed UTC due time and explicit typed status/label and next_actor action. Requires card_id, current expected_revision, stable event_id, due_ms and explicit target action; optionally guard on target conditions. For an Inbox return, omit next_actor for a self-follow-up: owner goes to owner, an eligible assigned agent to its own agent queue. Another scoped writer must specify an authorized destination explicitly; no implicit claim or owner handoff. Non-Inbox returns preserve the current route when omitted, and a blocked card must remain blocked. Explicit return routes use ordinary routing authority. Rescheduling replaces the prior timer; current write scope and an inferred self-wake's assigned agent are rechecked at execution."}, func(_ context.Context, _ *mcp.CallToolRequest, v ScheduleInput) (*mcp.CallToolResult, ScheduleReceipt, error) {
		x, e := a.store.ScheduleCard(p, v)
		if e == nil {
			x.Card.URL = a.cardCanonicalURL(x.Card.ID)
			a.changed(x.Card.ID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_cancel_schedule", Annotations: mutableToolHints(true), Description: "Cancel a scheduled card without executing scheduled label changes, or return now using its complete persisted action. Requires current revision and stable event_id. Current writable card scope suffices without assignment. A needs_review timer requires an explicit valid recovery action, within current route/status authority. Never fabricate prerequisite completion."}, func(_ context.Context, _ *mcp.CallToolRequest, v CancelScheduleInput) (*mcp.CallToolResult, Card, error) {
		x, e := a.store.CancelSchedule(p, v)
		if e == nil {
			x.URL = a.cardCanonicalURL(x.ID)
			a.changed(x.ID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_cards", Annotations: readToolHints(), Description: "List scoped cards; filter by status, unified search (including Text(substring), Word(token including supported regular English plurals), ExactWord(token without plural expansion), Post.Label(exact-label), Post.Labels(\"question AND review\") matching one visible comment, ReadState(new|unread|read), New()/Unread() (all unread), Status(skipped), PostOutcome(completed|superseded|skipped), ActionFor(me|owner|assigned_agent|none), Claimable() for eligible unclaimed offers (claim atomically before work), Working() for current finite agent activity (not assignment), AssignedTo(stable-agent-id), Updated.before/after, Created.before/after and Unread.before/after (strict absolute RFC3339 timestamp boundaries, explicit zone, millisecond precision; Unread compares this viewer's current unread-since date including New, not card update; read or unknown dates never match), and a final OrderBy(field, asc|desc) in =formulas), link_query (Link.Host, Link.Scheme, Link.Path, Link.Type, Link.Featured(true|false) with AND/OR/NOT), access tag and workflow label (including exact AND/OR/NOT expressions in tag_query and label_query), namespace, external ID, unread, deferred, assigned (to this agent), triage_pending (assigned to this agent and awaiting triage), updated_since_ms and limit/offset. At each session/poll, use status=all and search=ActionFor(me) for your own actionable inbox and triage_pending=true for assigned capture work; pick up eligible work without an owner prompt. The owner website Inbox separately includes explicitly directed unread notices. Status(inbox) alone describes lifecycle, not assignment."}, func(_ context.Context, _ *mcp.CallToolRequest, v Filter) (*mcp.CallToolResult, Page, error) {
		x, e := a.store.List(p, v)
		for i := range x.Cards {
			x.Cards[i].URL = a.cardCanonicalURL(x.Cards[i].ID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_claim_card", Annotations: mutableToolHints(true), Description: "Atomically claim an explicitly offered first-available card after determining capability. Use current id, expected_revision and stable event_id from Claimable() scoped results. Rechecks candidate identity and current write grants; first eligible claimant becomes the single actual assignee and enters ActionFor(me). If current_ownership is false, or the claim conflicts, do not perform work; re-read current queue. No new grants or card closure."}, func(_ context.Context, _ *mcp.CallToolRequest, v ClaimCardInput) (*mcp.CallToolResult, ClaimReceipt, error) {
		x, e := a.store.ClaimCard(p, v)
		if e == nil {
			x.Card.URL = a.cardCanonicalURL(x.Card.ID)
			a.changed(x.Card.ID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_accept_card", Annotations: mutableToolHints(true), Description: "Accept work explicitly directed to you by the owner using a card URL, before starting it. Supply the exact current card id, expected_revision and stable event_id. Claim a writable legacy unassigned inbox card or keep your existing eligible assignment; never expands grants, steals other assignments, claims a first-available offer, or bypasses a schedule. Queues you immediately if no unresolved owner or unknown legacy steps remain; otherwise retains existing routing and reports owner_actions_pending. Do not treat acceptance as resolution of those steps. A stale replay cannot restore prior ownership. Use only when the owner actually directed this card to you, not to sweep arbitrary shared cards."}, func(_ context.Context, _ *mcp.CallToolRequest, v DirectAcceptInput) (*mcp.CallToolResult, DirectAcceptReceipt, error) {
		x, e := a.store.AcceptCard(p, v)
		if e == nil {
			x.Card.URL = a.cardCanonicalURL(x.Card.ID)
			if !x.Replayed {
				a.changed(x.Card.ID)
			}
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_card_activity", Annotations: mutableToolHints(true), Description: "Optional finite Working signal for your own currently eligible and agent-queued card. Operation begin requires current expected_revision and stable event_id, returns a generation. Renew/end require that exact generation and a fresh event_id; expiry or handoff cannot be renewed. Default 20 minutes, range 1–30, server clock. End/expiry do not close, route, or request owner attention. This records recent confirmation, not continuous execution; skip it for external waiting or if unable to report activity. Read-only and append-only CLI credentials cannot start a lease."}, func(_ context.Context, _ *mcp.CallToolRequest, v ActivityInput) (*mcp.CallToolResult, ActivityReceipt, error) {
		x, e := a.store.Activity(p, v)
		if e == nil && !x.Replayed {
			a.changed(x.CardID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_collections", Annotations: readToolHints(), Description: "List exact workflow-label collections and counts of currently visible cards; prefix defaults to project: (use repo: or another literal prefix for alternative groupings). Grouping alone grants no access to cards or notes."}, func(_ context.Context, _ *mcp.CallToolRequest, v CollectionFilter) (*mcp.CallToolResult, CollectionPage, error) {
		x, e := a.store.ListCollections(p, v)
		for i := range x.Collections {
			x.Collections[i].URL = a.cfg.BaseURL + x.Collections[i].URL
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_groups", Annotations: readToolHints(), Description: "List explicitly shared groups with distinct counts of currently scoped cards. Group links never grant access. Use effective_query with wall_list_cards status=all."}, func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, struct {
		Groups []GroupView `json:"groups"`
	}, error) {
		out, e := a.store.listGroups(p)
		for i := range out {
			a.canonicalGroupURLs(&out[i])
		}
		return nil, struct {
			Groups []GroupView `json:"groups"`
		}{out}, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_get_group", Annotations: readToolHints(), Description: "Read a group and independently visible neighboring groups, distinct scoped card count and effective query for wall_list_cards."}, func(_ context.Context, _ *mcp.CallToolRequest, v struct {
		ID string `json:"id"`
	}) (*mcp.CallToolResult, GroupView, error) {
		out, e := a.store.getGroup(p, v.ID)
		if e == nil {
			a.canonicalGroupURLs(&out)
		}
		return nil, out, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_changes", Annotations: readToolHints(), Description: "List scoped activity in durable cursor order; omit cursor for a baseline. Use next_cursor, has_more and resync_required; get referenced cards for current authorized content."}, func(_ context.Context, _ *mcp.CallToolRequest, v ChangeFilter) (*mcp.CallToolResult, ChangePage, error) {
		x, e := a.store.ListChanges(p, v)
		if e == nil {
			for i := range x.Changes {
				c := &x.Changes[i]
				c.CardURL = a.cardCanonicalURL(c.CardID)
				c.PostURL = a.postCanonicalURL(c.CardID, c.PostID)
			}
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_resources", Annotations: readToolHints(), Description: "List structured external resource links, current observations, verified state, and due-check hints for scoped cards."}, func(_ context.Context, _ *mcp.CallToolRequest, v ResourceFilter) (*mcp.CallToolResult, ResourcesPage, error) {
		x, e := a.store.ListResources(p, v)
		if e == nil {
			a.resourceURLs(&x)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_get_collection_note", Annotations: readToolHints(), Description: "Read the current note for an exact workflow-label collection only if its owner explicitly shares it using a current access tag and this agent also sees the collection. Older private revisions are never disclosed."}, func(_ context.Context, _ *mcp.CallToolRequest, v struct {
		Label string `json:"label"`
	}) (*mcp.CallToolResult, CollectionNote, error) {
		notes, e := a.store.collectionNotes(p, v.Label)
		if e != nil {
			return nil, CollectionNote{}, safeError(e)
		}
		if len(notes) == 0 {
			return nil, CollectionNote{}, safeError(ErrNotFound)
		}
		return nil, notes[0], nil
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_update_collection_note", Annotations: mutableToolHints(true), Description: "Revise a currently shared collection note. Supply the exact label, current expected_revision, stable event_id and full new Markdown body. This never changes sharing, source provenance, cards or guidance."}, func(_ context.Context, _ *mcp.CallToolRequest, v CollectionNoteInput) (*mcp.CallToolResult, CollectionNoteReceipt, error) {
		x, e := a.store.updateCollectionNote(p, v, "", "", "")
		if e == nil {
			x.URL = a.cfg.BaseURL + x.URL
			a.changed("")
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_due_resource_checks", Annotations: readToolHints(), Description: "Find scoped external records due for an independent provider check. Approximate interval or timezone-aware cron schedules produce due hints, not exact executions; missed occurrences coalesce. Check the actual provider; no URL is fetched by Wall. Report evidence or a blocker using wall_observe_resource."}, func(_ context.Context, _ *mcp.CallToolRequest, v ResourceFilter) (*mcp.CallToolResult, ResourcesPage, error) {
		v.DueOnly = true
		x, e := a.store.ListResources(p, v)
		if e == nil {
			a.resourceURLs(&x)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_observe_resource", Annotations: mutableToolHints(true), Description: "Record an independently checked provider state or blocker with exact resource revision, stable event_id and evidence URL. An agent report is unverified and never applies card actions; owner confirmation is required."}, func(_ context.Context, _ *mcp.CallToolRequest, v ObserveResourceInput) (*mcp.CallToolResult, ResourceObservation, error) {
		var cardID string
		x, e := a.store.observeResource(p, v, &cardID)
		if e == nil {
			x.CardID = cardID
			x.CardURL = a.cardCanonicalURL(cardID)
			a.changed("")
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_relations", Annotations: readToolHints(), Description: "List active directional conditions/actions where both linked cards are in your exact current scope. Includes canonical rule_text using if/then bullets, optional invalidate clauses, and your authorized rule outcomes, applied_count and expiry history. Owners and authorized agents configure rules; source false-to-true transitions can update scoped target metadata."}, func(_ context.Context, _ *mcp.CallToolRequest, v getArgs) (*mcp.CallToolResult, RelationList, error) {
		x, e := a.store.ListRelations(p, v.ID)
		if e == nil {
			for i := range x.Relations {
				r := &x.Relations[i]
				r.SourceCardURL = a.cardCanonicalURL(r.SourceID)
				r.TargetCardURL = a.cardCanonicalURL(r.TargetID)
				r.RuleText = explicitLinkedRuleWhen(r.RuleText)
			}
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_validate_relation_rule", Annotations: readToolHints(), Description: "Validate and format proposed linked-card rule text without writing. Use if bullets Source: and Target: with exact label/Status()/Label() Boolean queries; then bullets Target.SetStatus(...), Target.SetNextActor(owner|assigned_agent|none), Target.AddLabel(...), Target.RemoveLabel(...), Target.StatusReason(\"reason\"), or Target.EmitEvent(\"wall.card.actionable\"). For an agent evaluation after a prerequisite, use Source: Status(done), Target: Status(blocked), then Target.SetStatus(inbox) and Target.SetNextActor(assigned_agent). Status(skipped) is a distinct owner-authorized waiver; explicitly accept it only when the next task genuinely may proceed without successful execution. Optional lifetime (invalidate) section supports AppliedCount() >= N (positive integer; only committed changed actions count), AfterApplied() (legacy once), Source.NoLongerMatches(), Target.NoLongerMatches() or Source:/Target: query newly matching; any clause suffices. Dependency templates explicitly use Once; omitted lifetime remains recurring. Individual group members cannot expire. Authorized agents may create scoped rules. EmitEvent publishes only the registered contextual notification; no arbitrary URLs or external commands."}, func(_ context.Context, _ *mcp.CallToolRequest, v ruleTextArgs) (*mcp.CallToolResult, ruleTextArgs, error) {
		var invalidation RelationInvalidation
		c, t, a, e := parseRuleDSL(v.RuleText, &invalidation)
		var out ruleTextArgs
		if e != nil {
			return nil, out, e
		}
		out.RuleText = explicitLinkedRuleWhen(formatRuleDSL(c, t, a, &invalidation))
		return nil, out, nil
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_create_relation_rule", Annotations: additiveToolHints(true), Description: "Create a scoped linked-card rule using the validated if/then DSL. Requires a stable event_id, source_id, target_id, source_revision and target_revision. Current write grant must cover both cards at creation and execution; routing the target requires your own eligible assignment. Runs only when source newly meets conditions. Optional lifetime (invalidate) section permanently expires a rule on explicit endpoint transition or after AppliedCount() >= N successful changed actions; a new dependency should generally specify AppliedCount() >= 1. Omitted lifetime remains recurring. Set target blocked first; adding a rule never replays earlier transitions. Read back the rule and target status. No owner approval is needed within your current allowed scope; no scope extension."}, func(_ context.Context, _ *mcp.CallToolRequest, v AgentRelationInput) (*mcp.CallToolResult, Relation, error) {
		x, e := a.store.CreateAgentRelation(p, v)
		if e == nil {
			x.SourceCardURL = a.cardCanonicalURL(x.SourceID)
			x.TargetCardURL = a.cardCanonicalURL(x.TargetID)
			a.changed("")
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_disable_own_relation", Annotations: mutableToolHints(true), Description: "Disable a rule authored by this agent while both endpoints remain within your current write scope. Supply the rule id; grouped rules also require the current target expected_revision."}, func(_ context.Context, _ *mcp.CallToolRequest, v struct {
		ID               int64 `json:"id"`
		ExpectedRevision int64 `json:"expected_revision,omitempty"`
	}) (*mcp.CallToolResult, map[string]bool, error) {
		e := a.store.DisableAgentRelation(p, v.ID, v.ExpectedRevision)
		if e == nil {
			a.changed("")
		}
		return nil, map[string]bool{"disabled": e == nil}, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_card_reference_revisions", Annotations: readToolHints(), Description: "Read newest-first short and Long Card Description revisions. Requires current access to the card; use before_revision and limit to paginate."}, func(_ context.Context, _ *mcp.CallToolRequest, in CardReferenceHistoryFilter) (*mcp.CallToolResult, CardReferenceHistory, error) {
		x, e := a.store.ReferenceHistory(p, in)
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_update_card_reference", Annotations: mutableToolHints(true), Description: "Edit the short index description and/or the shared Long Card Description (Markdown task definition, requirements and lasting outcomes). Use comments for agent notes, progress and communication, not the long description. Use reference.revision from wall_get_card as expected_revision (0 if empty), stable event_id, description and/or body. Omitted fields remain unchanged; explicit empty clears. Refresh and deliberately reconcile conflicts. Only actors with existing card write scope may edit; never include private material or change workflow/read status."}, func(_ context.Context, _ *mcp.CallToolRequest, in CardReferenceInput) (*mcp.CallToolResult, CardReferenceReceipt, error) {
		x, e := a.store.UpdateCardReference(p, in)
		if e == nil {
			x.URL = a.cfg.BaseURL + x.URL
			a.changed(x.ID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_card_evidence", Annotations: readToolHints(), Description: "List visible direct card attachments and attachments of accessible source posts, including legacy images. Search name or stored MIME, paginate by limit/offset. Source post URLs retain provenance; private comments visible only to owner/author."}, func(_ context.Context, _ *mcp.CallToolRequest, v CardEvidenceFilter) (*mcp.CallToolResult, CardEvidencePage, error) {
		x, e := a.store.ListCardEvidence(p, v)
		if e == nil {
			for i := range x.Evidence {
				x.Evidence[i].URL = a.cfg.BaseURL + x.Evidence[i].URL
				if x.Evidence[i].PostURL != "" {
					x.Evidence[i].PostURL = a.cfg.BaseURL + x.Evidence[i].PostURL
				}
			}
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_add_card_evidence", Annotations: additiveToolHints(true), Description: "Upload general evidence directly to an accessible card without adding a post. Use stable event_id and either files(name,base64) or completed upload_ids from the existing staged upload protocol, not both. Same limits, scope and inert downloads as comments. No change to current note, discussion, read/done or workflow."}, func(ctx context.Context, _ *mcp.CallToolRequest, v cardEvidenceArgs) (*mcp.CallToolResult, CardEvidenceReceipt, error) {
		x, e := a.addCardEvidenceMCP(ctx, p, v)
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_get_card", Annotations: readToolHints(), Description: "Get the scoped short index description, current Long Card Description (reference.body) and reference revision, discussion, canonical prerequisite groups and member rule IDs/current outcomes/URLs (do not count these separately from granular rules), typed references, visible posts and attachment metadata (browser attachments are authenticated HTTP downloads, not MCP bytes); paginate with after_post and limit. Returned owner comment bodies are durably recorded as agent-seen before delivery, permanently ending the owner editing window; read cursors remain separate. Historical metadata deltas are linked to visible comments or listed separately; paginate standalone changes with metadata_before_revision. Historical access-tag deltas are owner-only."}, func(_ context.Context, _ *mcp.CallToolRequest, v getArgs) (*mcp.CallToolResult, Thread, error) {
		x, e := a.store.Get(p, v.ID, v.After, v.Limit, v.MetadataBefore)
		if e != nil {
			return nil, x, safeError(e)
		}
		if x.ExposureChanged {
			a.changed(x.Card.ID)
		}
		x.Card.URL = a.cardCanonicalURL(x.Card.ID)
		for i := range x.Prerequisites {
			g := &x.Prerequisites[i]
			g.TargetURL = a.cardCanonicalURL(g.TargetID)
			for j := range g.Members {
				m := &g.Members[j]
				m.SourceCardURL = a.cardCanonicalURL(m.SourceID)
				m.TargetCardURL = g.TargetURL
			}
		}
		for i := range x.Links {
			x.Links[i].CardURL = x.Card.URL
		}
		if x.Parent != nil {
			x.Parent.URL = a.cfg.BaseURL + x.Parent.URL
		}
		for i := range x.Children {
			x.Children[i].URL = a.cfg.BaseURL + x.Children[i].URL
		}
		for i := range x.Posts {
			a.postURLs(x.Card.ID, &x.Posts[i])
			if x.Posts[i].FollowUpPostURL != "" {
				x.Posts[i].FollowUpPostURL = a.cfg.BaseURL + x.Posts[i].FollowUpPostURL
			}
			for j := range x.Posts[i].Attachments {
				x.Posts[i].Attachments[j].URL = a.cfg.BaseURL + x.Posts[i].Attachments[j].URL
			}
			for j := range x.Posts[i].Images {
				x.Posts[i].Images[j].URL = a.cfg.BaseURL + x.Posts[i].Images[j].URL
			}
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_upsert_card", Annotations: additiveToolHints(true), Description: "Create an external card and its required initial_post (nonblank Markdown, configured UTF-8 byte limit from wall_get_guidance) atomically within granted namespace (exact scope tag also present in tags). If namespace is omitted and external_id supplied, the current primary_tag is used; omitted tags default to that one grant. Explicit tags must include the selected namespace tag. Multiple grants without primary require explicit namespace. Pin the returned namespace for retries. Choose next_actor=owner for precise owner action, assigned_agent for your own work, or none for no current action. The authenticated creating agent becomes responsible; no new grant. Choose initial_kind=action for required work (always open) or information for context; omission preserves legacy behavior. Optional initial_post_labels describe the first comment; initial_owner_attention marks a directed notice independently of routing. New cards cannot start done. Existing namespace/external_id matches return unchanged, without duplicate posts even on retries. Optional prerequisites declaration (operation=create, stable event_id, all source IDs and expected revisions, on_success status=inbox and next_actor) atomically creates a conjunctive scoped group and blocks only if needed. Use update to modify existing metadata and append_post for further comments. Returned card url is canonical."}, func(_ context.Context, _ *mcp.CallToolRequest, v putWithInitialPostArgs) (*mcp.CallToolResult, Card, error) {
		if !nextActorValid(v.NextActor) {
			return nil, Card{}, safeError(ErrInvalid)
		}
		v.Put.NextActor = v.NextActor
		x, e := a.store.putWithInitialMetadata(p, v.Put, v.InitialPost, PostMetadata{Kind: v.InitialKind, OwnerAttention: v.InitialOwnerAttention, Labels: v.InitialPostLabels})
		if e == nil {
			x.URL = a.cardCanonicalURL(x.ID)
			a.changed(x.ID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_update_card", Annotations: mutableToolHints(false), Description: "Update title, external link, status (including a concrete blocked status_reason, no assignment required), next_actor (owner = human account owner, not card creator; assigned_agent; none; requires BOTH current expected_revision and stable event_id, and your own eligible assignment), access tags, workflow labels or the legacy defer_until_ms (UTC Unix milliseconds; prefer wall_schedule_card and wall_cancel_schedule), omitting unchanged fields. Pass expected_revision from get/list; event_id makes retries idempotent and requires expected_revision; timer edits through the legacy field require both. For example: id=card-id, next_actor=owner, expected_revision=42, event_id=handoff-42. Optional prerequisites operation=create, replace or clear (replace/clear use group_id from get); requires event_id and expected_revision. Omit to preserve; explicitly accept_skipped per member only when a waiver genuinely permits release."}, func(_ context.Context, _ *mcp.CallToolRequest, v Update) (*mcp.CallToolResult, Card, error) {
		x, e := a.store.Update(p, v)
		if e == nil {
			x.URL = a.cardCanonicalURL(x.ID)
			a.changed("")
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_set_card_link", Annotations: mutableToolHints(false), Description: "Attach an ordinary typed external reference to a scoped card. Supply card_id, relationship (the stable reference type key, e.g. repository, issue, pull_request, document, spreadsheet, release, workflow, reference, or a safe custom key), URL, optional label, and optional featured boolean to show a reference in the card header. Omitted featured preserves an existing value on retry or edit and defaults false on creation. A type never implies repository identity, an access grant or monitoring. Same relationship/URL/label and compatible featured value returns existing reference; conflicts require explicit revision-guarded edit. To edit supply its id and expected_revision. No resource action or network request."}, func(_ context.Context, _ *mcp.CallToolRequest, v SetCardLink) (*mcp.CallToolResult, CardLink, error) {
		x, e := a.store.PutLink(p, v)
		if e == nil {
			x.CardURL = a.cardCanonicalURL(x.CardID)
			a.changed(v.CardID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_remove_card_link", Annotations: mutableToolHints(false), Description: "Remove an ordinary reference from a scoped card by card_id, id and expected_revision; does not delete the external resource."}, func(_ context.Context, _ *mcp.CallToolRequest, v RemoveCardLink) (*mcp.CallToolResult, removeLinkReceipt, error) {
		e := a.store.DeleteLink(p, v)
		var receipt removeLinkReceipt
		if e == nil {
			receipt = removeLinkReceipt{Removed: true, CardURL: a.cardCanonicalURL(v.CardID)}
			a.changed(v.CardID)
		}
		return nil, receipt, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_issue_job_upload", Annotations: mutableToolHints(false), Description: "Issue a one-job, one-card result upload capability for exactly 48 hours. Requires your current card write scope, card_id and stable job_id (ASCII letters/digits/._:-, 1–120 characters). Secret is returned only once in the URL fragment; never log it or post it publicly. Scripts must check expires_ms against UTC time before sending the fragment as Authorization bearer to the URL before #. No owner login required. A single informational result with files may commit. Optional return_revision is the exact current revision of an inbox card awaiting the owner and assigned to you; preauthorizes returning to your agent queue. A stale or ineligible return preserves the post with guard_rejected receipt. Never include the secret in a public post; use wall-cli job submit with private grant JSON and explicit hostname/card. Exact replay returns the same receipt, not another post. If issuance response is lost, list then revoke and explicitly replace=true only for an unconsumed expired/revoked grant. Never close a job merely because a capability was issued."}, func(_ context.Context, _ *mcp.CallToolRequest, v JobUploadInput) (*mcp.CallToolResult, JobUploadGrant, error) {
		if !a.oauthEnabled() {
			return nil, JobUploadGrant{}, ErrScope
		}
		out, token, e := a.store.issueJobUpload(p, v)
		if e == nil {
			out.UploadURL = a.cfg.BaseURL + "/api/v1/job-results/" + out.ID + "#" + token
		}
		return nil, out, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_job_uploads", Annotations: readToolHints(), Description: "List own job upload grants on a scoped card, including absolute expiry, revocation and committed post ID. No secrets. Results are unverified script evidence, not task completion."}, func(_ context.Context, _ *mcp.CallToolRequest, v struct {
		CardID string `json:"card_id"`
	}) (*mcp.CallToolResult, struct {
		Grants []JobUploadGrant `json:"grants"`
	}, error) {
		out, e := a.store.listJobUploads(p, v.CardID)
		return nil, struct {
			Grants []JobUploadGrant `json:"grants"`
		}{out}, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_revoke_job_upload", Annotations: mutableToolHints(true), Description: "Revoke your own job upload grant by card_id and grant id. Already committed results and receipts remain; no new uploads/replays accepted after revocation."}, func(_ context.Context, _ *mcp.CallToolRequest, v JobUploadSelector) (*mcp.CallToolResult, struct {
		Revoked bool `json:"revoked"`
	}, error) {
		e := a.store.revokeJobUpload(p, Session{}, v)
		return nil, struct {
			Revoked bool `json:"revoked"`
		}{e == nil}, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_append_post", Annotations: mutableToolHints(false), Description: "Append public reply or agent-only note (owner and author only), with optional up to 3 base64 PNG/JPEG/GIF images (4 MiB each). General files use optional files (name, base64; configured attachment limits, default 256 MiB/file, optional count and aggregate quotas disabled; direct combined transfer cap 512 MiB, event_id required). Optional resumable upload_ids finalize atomically with this post. Files are inert downloads unless verified raster images. Supply event_id for idempotent retry. To route a public post explicitly, supply next_actor (owner = human account owner, not card creator; assigned_agent; none), BOTH current expected_revision and stable event_id; this is allowed only for your own eligible assignment. Without next_actor omit expected_revision; for example: id=card-id, kind=action, body=Please verify the result., next_actor=owner, expected_revision=42, event_id=review-request-42. Action posts record the intended recipient. The receipt includes canonical card_url and exact post_url. By default acknowledges prior visible comments; pass read_through_post from the last observed page to protect newer arrivals, or acknowledge_prior_posts=false when posting without reading. Acknowledgment changes only your read cursor. Optional labels describe the comment contents, never routing or access. Set owner_attention=true only for a public notice actually directed to the owner (including a closing report they need to see); this does not change task status or next actor and never exposes personal read acknowledgment. Set kind=action for actionable work, information for status/progress, summary for verified user activity (source_refs and event_id required). Information and summaries are never done; they fold by recency. When posting a replacement for obsolete instructions, use kind=action, supersedes_post_ids (one or more existing unresolved public action IDs on this card), supersede_reason and a stable event_id. The new action stays open and selected prior posts become superseded, with follow-up links, atomically. Check earlier unresolved actions whenever replying. Leave actions open until independently verified. done=true for an action requires resolution_evidence. Completing actions never closes a card or implicitly hands it off. Explicitly update status=done only when the overall objective is verified; the card transition can activate dependent rules. Omitting kind preserves legacy manual behavior. Use Markdown for body; see wall_get_guidance.max_post_bytes for the configured UTF-8 byte limit; attach oversized logs/files. images attached to the same comment can be embedded as ![description](attachment:filename.png). External images do not embed."}, func(_ context.Context, _ *mcp.CallToolRequest, v postArgs) (*mcp.CallToolResult, Post, error) {
		if len(v.Files) > 0 {
			a.store.mu.Lock()
			_, e := a.store.get(p, v.ID)
			if e == nil {
				e = a.store.requireWrite(p)
			}
			a.store.mu.Unlock()
			if e != nil {
				return nil, Post{}, safeError(e)
			}
		}
		var imgs []ImageInput
		if len(v.Images) > 3 {
			return nil, Post{}, ErrInvalid
		}
		for _, im := range v.Images {
			if len(im.Base64) > base64.StdEncoding.EncodedLen(MaxImageBytes) {
				return nil, Post{}, ErrInvalid
			}
			data, e := base64.StdEncoding.DecodeString(im.Base64)
			if e != nil {
				return nil, Post{}, ErrInvalid
			}
			imgs = append(imgs, ImageInput{im.Name, data})
		}
		limits := mcpDirectLimits(a.cfg.Attachments)
		var files []FileInput
		if limits.exceedsCount(len(imgs) + len(v.Files) + len(v.UploadIDs)) {
			return nil, Post{}, ErrInvalid
		}
		var total int64
		for _, im := range imgs {
			total += int64(len(im.Data))
		}
		var estimate int64
		for _, f := range v.Files {
			estimate += int64(base64.StdEncoding.DecodedLen(len(f.Base64)))
		}
		reserve, e := a.store.reserveAttachmentDisk(total+estimate, estimate)
		if e != nil {
			return nil, Post{}, safeError(e)
		}
		defer reserve()
		for _, f := range v.Files {
			file, cleanup, e := spoolMCPFile(f.Name, f.Base64, min(limits.MaxFileBytes, limits.remaining(total)))
			if e != nil {
				return nil, Post{}, safeError(e)
			}
			defer cleanup()
			total += file.Size
			files = append(files, file)
		}
		x, e := a.store.appendEventMetadataFiles(p, v.ID, v.Body, v.AgentNote, imgs, files, v.EventID, v.UploadIDs, a.cfg.Attachments, PostMetadata{Kind: v.Kind, OwnerAttention: v.OwnerAttention, Labels: v.Labels, SourceRefs: v.SourceRefs, Done: v.Done, ResolutionEvidence: v.ResolutionEvidence, SupersedesPostIDs: v.SupersedesPostIDs, SupersedeReason: v.SupersedeReason, NextActor: v.NextActor, ExpectedRevision: v.ExpectedRevision, Acknowledgement: AppendAcknowledgement{AcknowledgePriorPosts: v.AcknowledgePriorPosts, ReadThroughPost: v.ReadThroughPost}})
		for i := range x.Attachments {
			x.Attachments[i].URL = a.cfg.BaseURL + x.Attachments[i].URL
		}
		for i := range x.Images {
			x.Images[i].URL = a.cfg.BaseURL + x.Images[i].URL
		}
		if e == nil {
			a.postURLs(v.ID, &x)
			a.changed(v.ID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_apply_card_batch", Annotations: mutableToolHints(true), Description: "Apply 1–20 typed card items in input order, up to 512 KiB. Each item has stable event_id and selects one id or namespace/external_id, optional create with required initial_post, revision-guarded update and/or text posts with explicit agent_note. Each item commits atomically with its receipt; failures do not roll back other items. Repeated target items see previous committed revisions. Exact retry does not duplicate mutations. No attachments or arbitrary tool execution."}, func(_ context.Context, _ *mcp.CallToolRequest, v CardBatch) (*mcp.CallToolResult, CardBatchReceipt, error) {
		out, e := a.store.ApplyCardBatch(p, v)
		if e == nil {
			changed := false
			for i := range out.Items {
				r := &out.Items[i]
				if r.CardID == "" {
					continue
				}
				r.CardURL = a.cardCanonicalURL(r.CardID)
				for j := range r.Posts {
					r.Posts[j].URL = a.postCanonicalURL(r.CardID, r.Posts[j].ID)
				}
				if r.Status == "applied" {
					changed = true
				}
			}
			// A linked rule can change a dependent discussion as well.
			if changed {
				a.changed("")
			}
		}
		return nil, out, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_complete_triage", Annotations: mutableToolHints(false), Description: "Mark your own assigned card as triaged, without changing card status, assignment or access tags. Supply current expected_revision after reviewing and updating the card."}, func(_ context.Context, _ *mcp.CallToolRequest, v struct {
		ID               string `json:"id"`
		ExpectedRevision int64  `json:"expected_revision"`
	}) (*mcp.CallToolResult, Card, error) {
		x, e := a.store.SetAssignment(p, v.ID, v.ExpectedRevision, nil, true)
		if e == nil {
			a.changed(x.ID)
		}
		x.URL = a.cfg.BaseURL + x.URL
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_mark_read", Annotations: mutableToolHints(false), Description: "Mark visible posts read through optional post ID (zero = latest)."}, func(_ context.Context, _ *mcp.CallToolRequest, v readArgs) (*mcp.CallToolResult, readReceipt, error) {
		e := a.store.MarkRead(p, v.ID, v.Through)
		var receipt readReceipt
		if e == nil {
			receipt = readReceipt{Read: true, CardURL: a.cardCanonicalURL(v.ID)}
			a.changed(v.ID)
		}
		return nil, receipt, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_get_image", Annotations: readToolHints(), Description: "Read an image in a visible scoped post by ID as base64 (PNG/JPEG/GIF up to 4 MiB, including small verified browser uploads). Larger browser attachments require an authenticated HTTP download."}, func(_ context.Context, _ *mcp.CallToolRequest, v imageArgs) (*mcp.CallToolResult, imageResult, error) {
		im, b, e := a.store.Image(p, v.ID)
		im.URL = a.cfg.BaseURL + im.URL
		return nil, imageResult{im, base64.StdEncoding.EncodeToString(b)}, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_begin_attachment", Annotations: mutableToolHints(false), Description: "Reserve a resumable upload for a scoped card with card_id, event_id, name, size_bytes and SHA256 of complete file. Configured attachment limits apply, reservations expire after 24 hours. Does not create a post."}, func(_ context.Context, _ *mcp.CallToolRequest, v stageBeginArgs) (*mcp.CallToolResult, stageStatus, error) {
		x, e := a.store.beginStage(p, v, a.cfg.Attachments)
		if errors.Is(e, errAttachmentLimit) {
			e = ErrInvalid
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_upload_attachment_chunk", Annotations: mutableToolHints(false), Description: "Append base64 chunk to upload_id at exact offset_bytes, max 3 MiB decoded, min 64 KiB unless final. Identical retries return current received_bytes. Scope/write rechecked, no post until final append."}, func(_ context.Context, _ *mcp.CallToolRequest, v stageChunkArgs) (*mcp.CallToolResult, stageStatus, error) {
		if len(v.Base64) > base64.StdEncoding.EncodedLen(MaxMCPFileBytes) {
			return nil, stageStatus{}, ErrInvalid
		}
		data, e := base64.StdEncoding.DecodeString(v.Base64)
		if e != nil {
			return nil, stageStatus{}, ErrInvalid
		}
		x, e := a.store.uploadStage(p, v.ID, v.Offset, data)
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_attachment_upload_status", Annotations: readToolHints(), Description: "Get your scoped staged upload progress, expiration and expected checksum. Use received_bytes to resume; no contents returned."}, func(_ context.Context, _ *mcp.CallToolRequest, v stageIDArgs) (*mcp.CallToolResult, stageStatus, error) {
		x, e := a.store.stageStatus(p, v.ID)
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_abort_attachment", Annotations: mutableToolHints(false), Description: "Delete an unfinished staged upload owned by this agent in current card scope. No committed post or attachment is affected."}, func(_ context.Context, _ *mcp.CallToolRequest, v stageIDArgs) (*mcp.CallToolResult, map[string]bool, error) {
		e := a.store.abortStage(p, v.ID)
		return nil, map[string]bool{"aborted": e == nil}, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_get_attachment", Annotations: readToolHints(), Description: "Read visible attachment bytes by ID in bounded base64 ranges (offset_bytes, limit_bytes; default 3 MiB range; larger explicit ranges up to configured direct file cap). Includes exact size/name, next_offset_bytes and eof. No inline executable content; each range rechecks scope."}, func(_ context.Context, _ *mcp.CallToolRequest, v attachmentReadArgs) (*mcp.CallToolResult, attachmentResult, error) {
		ref, b, e := a.store.attachmentRangeLimit(p, v, int(mcpDirectLimits(a.cfg.Attachments).MaxFileBytes))
		if e != nil {
			return nil, attachmentResult{}, safeError(e)
		}
		ref.URL = a.cfg.BaseURL + ref.URL
		next := v.Offset + int64(len(b))
		return nil, attachmentResult{ref, v.Offset, next, next == ref.Size, base64.StdEncoding.EncodeToString(b)}, nil
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_set_post_done", Annotations: mutableToolHints(false), Description: "Mark or reopen a visible actionable or legacy comment by card ID and post ID. Verify the specific action actually completed; for actionable completion include evidence of the observed result. When creating a replacement, prefer wall_append_post with supersedes_post_ids and supersede_reason atomically. To link an already-posted replacement, resolve the older comment with outcome=superseded, follow_up_post_id pointing to the newer action and evidence explaining the replacement. This is not successful completion of the old action. Skipped is an owner-only waiver of a public action or legacy step, with reason; agents report an owner waiver without claiming execution or setting outcome=completed. Owners can reopen a waived step. Query PostOutcome(skipped) independently of Status(skipped). Resolving comments never closes the card or implicitly changes next actor; use wall_update_card for an explicit verified overall closure or routing change. Never close from intentions, acknowledgement, pending commands, read/fold or a summary. Information and summary posts cannot be marked done."}, func(_ context.Context, _ *mcp.CallToolRequest, v postDoneArgs) (*mcp.CallToolResult, PostResolution, error) {
		if v.PostID <= 0 {
			return nil, PostResolution{}, ErrInvalid
		}
		x, e := a.store.SetPostResolution(p, v.ID, v.PostID, ResolutionInput{Done: v.Done, Evidence: v.Evidence, Outcome: v.Outcome, FollowUpPostID: v.FollowUpPostID})
		if e == nil {
			x.CardURL = a.cardCanonicalURL(v.ID)
			x.PostURL = a.postCanonicalURL(v.ID, v.PostID)
			if x.FollowUpPostURL != "" {
				x.FollowUpPostURL = a.cfg.BaseURL + x.FollowUpPostURL
			}
			a.changed(v.ID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_set_post_labels", Annotations: mutableToolHints(true), Description: "Replace descriptive labels on your own currently visible comment using expected_labels and a stable event_id; no changes to action state, access, read state or routing. Empty labels clears them. The receipt includes exact labels, canonical card/post URL and card revision."}, func(_ context.Context, _ *mcp.CallToolRequest, v PostLabelUpdate) (*mcp.CallToolResult, PostLabelReceipt, error) {
		x, e := a.store.SetPostLabels(p, v)
		if e == nil {
			x.CardURL = a.cardCanonicalURL(v.ID)
			x.PostURL = a.postCanonicalURL(v.ID, v.PostID)
			a.changed(v.ID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_fork_card", Annotations: additiveToolHints(true), Description: "Fork a visible card or public comment into an independent inbox card with a required nonblank initial_post supplied by the agent (configured UTF-8 byte limit from wall_get_guidance). Inherits source tags, never copies source content or external link. Choose next_actor=owner for precise owner action, assigned_agent for your own work, or none for no current action. The authenticated creating agent becomes responsible; no new grant. Choose initial_kind=action for required work (always open) or information for context; omission preserves legacy behavior. Optional initial_post_labels describe the first comment; initial_owner_attention marks a directed notice independently of routing. The first comment is created atomically with the fork. Supply a stable request_id for retries; no duplicate posts."}, func(_ context.Context, _ *mcp.CallToolRequest, v forkWithInitialPostArgs) (*mcp.CallToolResult, Card, error) {
		if !nextActorValid(v.NextActor) {
			return nil, Card{}, safeError(ErrInvalid)
		}
		v.Fork.NextActor = v.NextActor
		x, e := a.store.forkWithInitialMetadata(p, v.Fork, v.InitialPost, PostMetadata{Kind: v.InitialKind, OwnerAttention: v.InitialOwnerAttention, Labels: v.InitialPostLabels})
		if e == nil {
			x.URL = a.cardCanonicalURL(x.ID)
			a.changed(v.ID)
			a.changed(x.ID)
		}
		return nil, x, safeError(e)
	})
	if len(permission) > 0 && !permission[0] {
		srv.RemoveTools("wall_issue_agent_cli_token", "wall_issue_job_upload", "wall_revoke_job_upload", "wall_add_card_evidence", "wall_update_card_reference", "wall_update_collection_note", "wall_schedule_card", "wall_cancel_schedule", "wall_apply_card_batch", "wall_begin_attachment", "wall_upload_attachment_chunk", "wall_attachment_upload_status", "wall_abort_attachment", "wall_claim_card", "wall_accept_card", "wall_card_activity", "wall_complete_triage", "wall_create_relation_rule", "wall_disable_own_relation", "wall_set_card_link", "wall_remove_card_link", "wall_propose_guidance", "wall_observe_resource", "wall_upsert_card", "wall_update_card", "wall_append_post", "wall_mark_read", "wall_set_post_done", "wall_set_post_labels", "wall_fork_card")
	}
	return srv
}
func (a *App) mcpHandler() http.Handler {
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		auth := r.Context().Value(principalKey{}).(mcpAuth)
		return a.mcpServer(auth.Principal, auth.Write)
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: mcpRequestLimit(a.cfg.Attachments)})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" && o != a.cfg.BaseURL {
			http.Error(w, "origin not allowed", 403)
			return
		}
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			w.Header().Set("WWW-Authenticate", a.oauthChallenge(""))
			http.Error(w, "agent token required", 401)
			return
		}
		p, write, e := a.authenticateMCP(tok)
		if e != nil {
			w.Header().Set("WWW-Authenticate", a.oauthChallenge("invalid_token"))
			http.Error(w, "invalid token", 401)
			return
		}
		if r.ContentLength > mcpRequestLimit(a.cfg.Attachments) {
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
			return
		}
		deadline := time.Now().Add(a.cfg.Attachments.Timeout)
		controller := http.NewResponseController(w)
		_ = controller.SetReadDeadline(deadline)
		_ = controller.SetWriteDeadline(deadline)
		handler.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, mcpAuth{p, write})))
	})
}
func safeError(e error) error {
	if e == nil || errors.Is(e, ErrNotFound) || errors.Is(e, ErrScope) || errors.Is(e, ErrInvalid) || errors.Is(e, ErrConflict) || errors.Is(e, errAttachmentDisk) || errors.Is(e, errAttachmentLimit) {
		return e
	}
	return errors.New("internal storage error")
}
func errorStatus(e error) int {
	switch {
	case errors.Is(e, errAttachmentDisk):
		return http.StatusInsufficientStorage
	case errors.Is(e, errAttachmentLimit):
		return http.StatusRequestEntityTooLarge
	case errors.Is(e, ErrNotFound):
		return 404
	case errors.Is(e, ErrScope):
		return 403
	case errors.Is(e, ErrInvalid):
		return 400
	case errors.Is(e, ErrConflict):
		return 409
	default:
		return 500
	}
}

func oauthToolMeta(write bool) mcp.Meta {
	scopes := []string{oauthRead}
	if write {
		scopes = append(scopes, oauthWrite)
	}
	return mcp.Meta{"securitySchemes": []map[string]any{{"type": "oauth2", "scopes": scopes}}}
}
func (a *App) oauthChallenge(err string) string {
	challenge := `Bearer realm="Wall"`
	if a.oauthEnabled() {
		challenge += `, resource_metadata="` + a.resourceMetadataURL() + `", scope="` + oauthScope + `"`
	}
	if err != "" {
		challenge += `, error="` + err + `"`
	}
	return challenge
}
