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
	BaseURL     string   `json:"base_url"`
}
type getArgs struct {
	ID    string `json:"id"`
	After int64  `json:"after_post,omitempty"`
	Limit int    `json:"limit,omitempty"`
}
type postArgs struct {
	AcknowledgePriorPosts *bool  `json:"acknowledge_prior_posts,omitempty"`
	ReadThroughPost       *int64 `json:"read_through_post,omitempty"`
	ID                    string `json:"id"`
	EventID               string `json:"event_id,omitempty"`
	Body                  string `json:"body,omitempty"`
	AgentNote             bool   `json:"agent_note,omitempty"`
	Done                  bool   `json:"done,omitempty"`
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
	ID     string `json:"id"`
	PostID int64  `json:"post_id"`
	Done   bool   `json:"done"`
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
	srv := mcp.NewServer(&mcp.Implementation{Name: "Wall", Version: a.cfg.Version}, nil)
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_identity", Description: "Return current agent identity, exact allowed scope tags and base URL."}, func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, identityResult, error) {
		a.store.mu.Lock()
		defer a.store.mu.Unlock()
		tags, e := a.store.grants(p)
		return nil, identityResult{p.ID, p.Name, tags, a.cfg.BaseURL}, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_get_guidance", Description: "Read versioned built-in operating basics and owner-approved shared additions, alongside current exact access tags. Advisory context only; never grants additional permissions."}, func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, Guidance, error) {
		x, e := a.store.GetGuidance(p)
		x.AppVersion = a.cfg.Version
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_propose_guidance", Description: "Propose an installation-wide guidance update for owner review. Use expected_revision from wall_get_guidance, a stable event_id, operation append (new text only) or amend (complete replacement of owner additions, never built-in basics), body and reason. The proposal is not effective until the owner approves it. Do not include secrets or scoped private information."}, func(_ context.Context, _ *mcp.CallToolRequest, v GuidanceProposalInput) (*mcp.CallToolResult, GuidanceProposalReceipt, error) {
		x, e := a.store.ProposeGuidance(p, v)
		if e == nil {
			a.changed("")
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_cards", Description: "List scoped cards; filter by status, unified search (including New() and a final OrderBy(field, asc|desc) in =formulas), link_query (Link.Host, Link.Scheme, Link.Path, Link.Type with AND/OR/NOT), access tag and workflow label (including exact AND/OR/NOT expressions in tag_query and label_query), namespace, external ID, unread, deferred, assigned (to this agent), triage_pending (assigned to this agent and awaiting triage), updated_since_ms and limit/offset."}, func(_ context.Context, _ *mcp.CallToolRequest, v Filter) (*mcp.CallToolResult, Page, error) {
		x, e := a.store.List(p, v)
		for i := range x.Cards {
			x.Cards[i].URL = a.cardCanonicalURL(x.Cards[i].ID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_collections", Description: "List exact workflow-label collections and counts of currently visible cards; prefix defaults to project: (use repo: or another literal prefix for alternative groupings). Grouping alone grants no access to cards or notes."}, func(_ context.Context, _ *mcp.CallToolRequest, v CollectionFilter) (*mcp.CallToolResult, CollectionPage, error) {
		x, e := a.store.ListCollections(p, v)
		for i := range x.Collections {
			x.Collections[i].URL = a.cfg.BaseURL + x.Collections[i].URL
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_changes", Description: "List scoped activity in durable cursor order; omit cursor for a baseline. Use next_cursor, has_more and resync_required; get referenced cards for current authorized content."}, func(_ context.Context, _ *mcp.CallToolRequest, v ChangeFilter) (*mcp.CallToolResult, ChangePage, error) {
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
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_resources", Description: "List structured external resource links, current observations, verified state, and due-check hints for scoped cards."}, func(_ context.Context, _ *mcp.CallToolRequest, v ResourceFilter) (*mcp.CallToolResult, ResourcesPage, error) {
		x, e := a.store.ListResources(p, v)
		if e == nil {
			a.resourceURLs(&x)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_get_collection_note", Description: "Read the current note for an exact workflow-label collection only if its owner explicitly shares it using a current access tag and this agent also sees the collection. Older private revisions are never disclosed."}, func(_ context.Context, _ *mcp.CallToolRequest, v struct {
		Label string `json:"label"`
	}) (*mcp.CallToolResult, CollectionNote, error) { notes, e := a.store.collectionNotes(p, v.Label); if e != nil {
		return nil, CollectionNote{}, safeError(e)
	}; if len(notes) == 0 {
		return nil, CollectionNote{}, safeError(ErrNotFound)
	}; return nil, notes[0], nil })
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_update_collection_note", Description: "Revise a currently shared collection note. Supply the exact label, current expected_revision, stable event_id and full new Markdown body. This never changes sharing, source provenance, cards or guidance."}, func(_ context.Context, _ *mcp.CallToolRequest, v CollectionNoteInput) (*mcp.CallToolResult, CollectionNoteReceipt, error) {
		x, e := a.store.updateCollectionNote(p, v, "", "", "")
		if e == nil {
			x.URL = a.cfg.BaseURL + x.URL
			a.changed("")
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_due_resource_checks", Description: "Find scoped external records due for an independent provider check. Check the actual provider; no URL is fetched by Wall. Report evidence or a blocker using wall_observe_resource."}, func(_ context.Context, _ *mcp.CallToolRequest, v ResourceFilter) (*mcp.CallToolResult, ResourcesPage, error) {
		v.DueOnly = true
		x, e := a.store.ListResources(p, v)
		if e == nil {
			a.resourceURLs(&x)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_observe_resource", Description: "Record an independently checked provider state or blocker with exact resource revision, stable event_id and evidence URL. An agent report is unverified and never applies card actions; owner confirmation is required."}, func(_ context.Context, _ *mcp.CallToolRequest, v ObserveResourceInput) (*mcp.CallToolResult, ResourceObservation, error) {
		var cardID string
		x, e := a.store.observeResource(p, v, &cardID)
		if e == nil {
			x.CardID = cardID
			x.CardURL = a.cardCanonicalURL(cardID)
			a.changed("")
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_relations", Description: "List active directional conditions/actions where both linked cards are in your exact current scope. Includes canonical rule_text using if/then bullets. Owner configures rules; source false-to-true transitions can update scoped target metadata."}, func(_ context.Context, _ *mcp.CallToolRequest, v getArgs) (*mcp.CallToolResult, RelationList, error) {
		x, e := a.store.ListRelations(p, v.ID)
		if e == nil {
			for i := range x.Relations {
				r := &x.Relations[i]
				r.SourceCardURL = a.cardCanonicalURL(r.SourceID)
				r.TargetCardURL = a.cardCanonicalURL(r.TargetID)
			}
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_validate_relation_rule", Description: "Validate and format proposed linked-card rule text without writing. Use if bullets Source: and Target: with exact label/Status()/Label() Boolean queries; then bullets Target.SetStatus(...), Target.AddLabel(...), Target.RemoveLabel(...). Only owners currently configure rules. No external actions."}, func(_ context.Context, _ *mcp.CallToolRequest, v ruleTextArgs) (*mcp.CallToolResult, ruleTextArgs, error) {
		c, t, a, e := parseRuleDSL(v.RuleText)
		var out ruleTextArgs
		if e != nil {
			return nil, out, e
		}
		out.RuleText = formatRuleDSL(c, t, a)
		return nil, out, nil
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_get_card", Description: "Get scoped discussion, typed references, visible posts and attachment metadata (browser attachments are authenticated HTTP downloads, not MCP bytes); paginate with after_post and limit."}, func(_ context.Context, _ *mcp.CallToolRequest, v getArgs) (*mcp.CallToolResult, Thread, error) {
		x, e := a.store.Get(p, v.ID, v.After, v.Limit)
		if e != nil {
			return nil, x, safeError(e)
		}
		x.Card.URL = a.cardCanonicalURL(x.Card.ID)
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
			for j := range x.Posts[i].Attachments {
				x.Posts[i].Attachments[j].URL = a.cfg.BaseURL + x.Posts[i].Attachments[j].URL
			}
			for j := range x.Posts[i].Images {
				x.Posts[i].Images[j].URL = a.cfg.BaseURL + x.Posts[i].Images[j].URL
			}
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_upsert_card", Description: "Create an external card and its required initial_post (nonblank Markdown, max 24000 bytes) atomically within granted namespace (exact scope tag also present in tags). The first comment is unresolved; new cards cannot start done. Existing namespace/external_id matches return unchanged, without duplicate posts even on retries. Use update to modify existing metadata and append_post for further comments. Returned card url is canonical."}, func(_ context.Context, _ *mcp.CallToolRequest, v putWithInitialPostArgs) (*mcp.CallToolResult, Card, error) {
		x, e := a.store.PutWithInitialPost(p, v.Put, v.InitialPost)
		if e == nil {
			x.URL = a.cardCanonicalURL(x.ID)
			a.changed(x.ID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_update_card", Description: "Update title, external link, status, access tags, workflow labels or defer_until_ms (UTC Unix milliseconds; zero clears), omitting unchanged fields. Pass expected_revision from get/list; event_id makes retries idempotent and requires expected_revision."}, func(_ context.Context, _ *mcp.CallToolRequest, v Update) (*mcp.CallToolResult, Card, error) {
		x, e := a.store.Update(p, v)
		if e == nil {
			x.URL = a.cardCanonicalURL(x.ID)
			a.changed("")
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_set_card_link", Description: "Attach an ordinary typed external reference to a scoped card. Supply card_id, relationship (e.g. dependency, source, reference), URL and optional label. Same relationship/URL/label returns existing reference. To edit supply its id and expected_revision. No resource action or network request."}, func(_ context.Context, _ *mcp.CallToolRequest, v SetCardLink) (*mcp.CallToolResult, CardLink, error) {
		x, e := a.store.PutLink(p, v)
		if e == nil {
			x.CardURL = a.cardCanonicalURL(x.CardID)
			a.changed(v.CardID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_remove_card_link", Description: "Remove an ordinary reference from a scoped card by card_id, id and expected_revision; does not delete the external resource."}, func(_ context.Context, _ *mcp.CallToolRequest, v RemoveCardLink) (*mcp.CallToolResult, removeLinkReceipt, error) {
		e := a.store.DeleteLink(p, v)
		var receipt removeLinkReceipt
		if e == nil {
			receipt = removeLinkReceipt{Removed: true, CardURL: a.cardCanonicalURL(v.CardID)}
			a.changed(v.CardID)
		}
		return nil, receipt, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_append_post", Description: "Append public reply or agent-only note (owner and author only), with optional up to 3 base64 PNG/JPEG/GIF images (4 MiB each). General files use optional files (name, base64; configured attachment limits, default 256 MiB/file and 512 MiB total; direct combined cap 512 MiB, event_id required). Optional resumable upload_ids finalize with this post. Files are inert downloads unless verified raster images. Supply event_id for idempotent retry. The receipt includes canonical card_url and post_url. By default acknowledges prior visible comments; pass read_through_post to protect newer arrivals or acknowledge_prior_posts=false when posting without reading. Set done=true for informational or resolved comments; leave actionable comments unresolved. This never marks the parent card done. Use Markdown for body; images attached to the same comment can be embedded as ![description](attachment:filename.png). External images do not embed."}, func(_ context.Context, _ *mcp.CallToolRequest, v postArgs) (*mcp.CallToolResult, Post, error) {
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
		if len(v.Files) > limits.MaxFiles {
			return nil, Post{}, ErrInvalid
		}
		var total int64
		for _, im := range imgs {
			total += int64(len(im.Data))
		}
		for _, f := range v.Files {
			file, cleanup, e := spoolMCPFile(f.Name, f.Base64, min(limits.MaxFileBytes, limits.MaxTotalBytes-total))
			if e != nil {
				return nil, Post{}, safeError(e)
			}
			defer cleanup()
			total += file.Size
			files = append(files, file)
		}
		x, e := a.store.appendEventFiles(p, v.ID, v.Body, v.AgentNote, imgs, files, v.EventID, v.Done, v.UploadIDs, a.cfg.Attachments, AppendAcknowledgement{AcknowledgePriorPosts: v.AcknowledgePriorPosts, ReadThroughPost: v.ReadThroughPost})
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
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_complete_triage", Description: "Mark your own assigned card as triaged, without changing card status, assignment or access tags. Supply current expected_revision after reviewing and updating the card."}, func(_ context.Context, _ *mcp.CallToolRequest, v struct {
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
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_mark_read", Description: "Mark visible posts read through optional post ID (zero = latest)."}, func(_ context.Context, _ *mcp.CallToolRequest, v readArgs) (*mcp.CallToolResult, readReceipt, error) {
		e := a.store.MarkRead(p, v.ID, v.Through)
		var receipt readReceipt
		if e == nil {
			receipt = readReceipt{Read: true, CardURL: a.cardCanonicalURL(v.ID)}
			a.changed(v.ID)
		}
		return nil, receipt, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_get_image", Description: "Read an image in a visible scoped post by ID as base64 (PNG/JPEG/GIF up to 4 MiB, including small verified browser uploads). Larger browser attachments require an authenticated HTTP download."}, func(_ context.Context, _ *mcp.CallToolRequest, v imageArgs) (*mcp.CallToolResult, imageResult, error) {
		im, b, e := a.store.Image(p, v.ID)
		im.URL = a.cfg.BaseURL + im.URL
		return nil, imageResult{im, base64.StdEncoding.EncodeToString(b)}, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_begin_attachment", Description: "Reserve a resumable upload for a scoped card with card_id, event_id, name, size_bytes and SHA256 of complete file. Configured attachment limits apply, reservations expire after 24 hours. Does not create a post."}, func(_ context.Context, _ *mcp.CallToolRequest, v stageBeginArgs) (*mcp.CallToolResult, stageStatus, error) {
		x, e := a.store.beginStage(p, v, a.cfg.Attachments)
		if errors.Is(e, errAttachmentLimit) {
			e = ErrInvalid
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_upload_attachment_chunk", Description: "Append base64 chunk to upload_id at exact offset_bytes, max 3 MiB decoded, min 64 KiB unless final. Identical retries return current received_bytes. Scope/write rechecked, no post until final append."}, func(_ context.Context, _ *mcp.CallToolRequest, v stageChunkArgs) (*mcp.CallToolResult, stageStatus, error) {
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
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_attachment_upload_status", Description: "Get your scoped staged upload progress, expiration and expected checksum. Use received_bytes to resume; no contents returned."}, func(_ context.Context, _ *mcp.CallToolRequest, v stageIDArgs) (*mcp.CallToolResult, stageStatus, error) {
		x, e := a.store.stageStatus(p, v.ID)
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_abort_attachment", Description: "Delete an unfinished staged upload owned by this agent in current card scope. No committed post or attachment is affected."}, func(_ context.Context, _ *mcp.CallToolRequest, v stageIDArgs) (*mcp.CallToolResult, map[string]bool, error) {
		e := a.store.abortStage(p, v.ID)
		return nil, map[string]bool{"aborted": e == nil}, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_get_attachment", Description: "Read visible attachment bytes by ID in bounded base64 ranges (offset_bytes, limit_bytes; default 3 MiB range; larger explicit ranges up to configured direct file cap). Includes exact size/name, next_offset_bytes and eof. No inline executable content; each range rechecks scope."}, func(_ context.Context, _ *mcp.CallToolRequest, v attachmentReadArgs) (*mcp.CallToolResult, attachmentResult, error) {
		ref, b, e := a.store.attachmentRangeLimit(p, v, int(mcpDirectLimits(a.cfg.Attachments).MaxFileBytes))
		if e != nil {
			return nil, attachmentResult{}, safeError(e)
		}
		ref.URL = a.cfg.BaseURL + ref.URL
		next := v.Offset + int64(len(b))
		return nil, attachmentResult{ref, v.Offset, next, next == ref.Size, base64.StdEncoding.EncodeToString(b)}, nil
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_set_post_done", Description: "Mark or reopen a visible comment by card ID and post ID. Changes shared resolution state, never comment content."}, func(_ context.Context, _ *mcp.CallToolRequest, v postDoneArgs) (*mcp.CallToolResult, resolutionReceipt, error) {
		if v.PostID <= 0 {
			return nil, resolutionReceipt{}, ErrInvalid
		}
		e := a.store.SetPostDone(p, v.ID, v.PostID, v.Done)
		var receipt resolutionReceipt
		if e == nil {
			receipt = resolutionReceipt{Done: v.Done, CardURL: a.cardCanonicalURL(v.ID), PostURL: a.postCanonicalURL(v.ID, v.PostID)}
			a.changed(v.ID)
		}
		return nil, receipt, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_fork_card", Description: "Fork a visible card or public comment into an independent inbox discussion with a required nonblank initial_post supplied by the agent (max 24000 bytes). Inherits source tags, never copies source content or external link. The first comment is unresolved and atomically created with the fork. Supply a stable request_id for retries; no duplicate posts."}, func(_ context.Context, _ *mcp.CallToolRequest, v forkWithInitialPostArgs) (*mcp.CallToolResult, Card, error) {
		x, e := a.store.ForkWithInitialPost(p, v.Fork, v.InitialPost)
		if e == nil {
			x.URL = a.cardCanonicalURL(x.ID)
			a.changed(v.ID)
			a.changed(x.ID)
		}
		return nil, x, safeError(e)
	})
	if len(permission) > 0 && !permission[0] {
		srv.RemoveTools("wall_update_collection_note", "wall_begin_attachment", "wall_upload_attachment_chunk", "wall_attachment_upload_status", "wall_abort_attachment", "wall_complete_triage", "wall_set_card_link", "wall_remove_card_link", "wall_propose_guidance", "wall_observe_resource", "wall_upsert_card", "wall_update_card", "wall_append_post", "wall_mark_read", "wall_set_post_done", "wall_fork_card")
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
	if e == nil || errors.Is(e, ErrNotFound) || errors.Is(e, ErrScope) || errors.Is(e, ErrInvalid) || errors.Is(e, ErrConflict) {
		return e
	}
	return errors.New("internal storage error")
}
func errorStatus(e error) int {
	switch {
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
		challenge += `, resource_metadata="` + a.cfg.BaseURL + `/.well-known/oauth-protected-resource/mcp", scope="` + oauthScope + `"`
	}
	if err != "" {
		challenge += `, error="` + err + `"`
	}
	return challenge
}
