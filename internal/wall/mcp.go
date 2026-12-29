package wall

import (
	"context"
	"encoding/base64"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"strings"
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
	ID        string `json:"id"`
	EventID   string `json:"event_id,omitempty"`
	Body      string `json:"body,omitempty"`
	AgentNote bool   `json:"agent_note,omitempty"`
	Done      bool   `json:"done,omitempty"`
	Images    []struct {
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
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_cards", Description: "List scoped cards; filter by status, title/post/URL search, link_query (Link.Host, Link.Scheme, Link.Path, Link.Type with AND/OR/NOT), access tag and workflow label (including exact AND/OR/NOT expressions in tag_query and label_query), namespace, external ID, unread, deferred, updated_since_ms and limit/offset."}, func(_ context.Context, _ *mcp.CallToolRequest, v Filter) (*mcp.CallToolResult, Page, error) {
		x, e := a.store.List(p, v)
		for i := range x.Cards {
			x.Cards[i].URL = a.cfg.BaseURL + x.Cards[i].URL
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_changes", Description: "List scoped activity in durable cursor order; omit cursor for a baseline. Use next_cursor, has_more and resync_required; get referenced cards for current authorized content."}, func(_ context.Context, _ *mcp.CallToolRequest, v ChangeFilter) (*mcp.CallToolResult, ChangePage, error) {
		x, e := a.store.ListChanges(p, v)
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_resources", Description: "List structured external resource links, current observations, verified state, and due-check hints for scoped cards."}, func(_ context.Context, _ *mcp.CallToolRequest, v ResourceFilter) (*mcp.CallToolResult, ResourcesPage, error) {
		x, e := a.store.ListResources(p, v)
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_due_resource_checks", Description: "Find scoped external records due for an independent provider check. Check the actual provider; no URL is fetched by Wall. Report evidence or a blocker using wall_observe_resource."}, func(_ context.Context, _ *mcp.CallToolRequest, v ResourceFilter) (*mcp.CallToolResult, ResourcesPage, error) {
		v.DueOnly = true
		x, e := a.store.ListResources(p, v)
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_observe_resource", Description: "Record an independently checked provider state or blocker with exact resource revision, stable event_id and evidence URL. An agent report is unverified and never applies card actions; owner confirmation is required."}, func(_ context.Context, _ *mcp.CallToolRequest, v ObserveResourceInput) (*mcp.CallToolResult, ResourceObservation, error) {
		x, e := a.store.ObserveResource(p, v)
		if e == nil {
			a.changed("")
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_relations", Description: "List active directional conditions/actions where both linked cards are in your exact current scope. Includes canonical rule_text using if/then bullets. Owner configures rules; source false-to-true transitions can update scoped target metadata."}, func(_ context.Context, _ *mcp.CallToolRequest, v getArgs) (*mcp.CallToolResult, RelationList, error) {
		x, e := a.store.ListRelations(p, v.ID)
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
		x.Card.URL = a.cfg.BaseURL + x.Card.URL
		if x.Parent != nil {
			x.Parent.URL = a.cfg.BaseURL + x.Parent.URL
		}
		for i := range x.Children {
			x.Children[i].URL = a.cfg.BaseURL + x.Children[i].URL
		}
		for i := range x.Posts {
			for j := range x.Posts[i].Attachments {
				x.Posts[i].Attachments[j].URL = a.cfg.BaseURL + x.Posts[i].Attachments[j].URL
			}
			for j := range x.Posts[i].Images {
				x.Posts[i].Images[j].URL = a.cfg.BaseURL + x.Posts[i].Images[j].URL
			}
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_upsert_card", Description: "Create idempotent external card within granted namespace (exact scope tag also present in tags); existing match returned unchanged. Use update to modify."}, func(_ context.Context, _ *mcp.CallToolRequest, v Put) (*mcp.CallToolResult, Card, error) {
		x, e := a.store.Put(p, v)
		x.URL = a.cfg.BaseURL + x.URL
		if e == nil {
			a.changed(x.ID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_update_card", Description: "Update title, external link, status, access tags, workflow labels or defer_until_ms (UTC Unix milliseconds; zero clears), omitting unchanged fields. Pass expected_revision from get/list; event_id makes retries idempotent and requires expected_revision."}, func(_ context.Context, _ *mcp.CallToolRequest, v Update) (*mcp.CallToolResult, Card, error) {
		x, e := a.store.Update(p, v)
		x.URL = a.cfg.BaseURL + x.URL
		if e == nil {
			a.changed("")
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_set_card_link", Description: "Attach an ordinary typed external reference to a scoped card. Supply card_id, relationship (e.g. dependency, source, reference), URL and optional label. Same relationship/URL/label returns existing reference. To edit supply its id and expected_revision. No resource action or network request."}, func(_ context.Context, _ *mcp.CallToolRequest, v SetCardLink) (*mcp.CallToolResult, CardLink, error) {
		x, e := a.store.PutLink(p, v)
		if e == nil {
			a.changed(v.CardID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_remove_card_link", Description: "Remove an ordinary reference from a scoped card by card_id, id and expected_revision; does not delete the external resource."}, func(_ context.Context, _ *mcp.CallToolRequest, v RemoveCardLink) (*mcp.CallToolResult, map[string]bool, error) {
		e := a.store.DeleteLink(p, v)
		if e == nil {
			a.changed(v.CardID)
		}
		return nil, map[string]bool{"removed": e == nil}, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_append_post", Description: "Append public reply or agent-only note (owner and author only), with optional up to 3 base64 PNG/JPEG/GIF images (4 MiB each). General files use optional files (name, base64; max 3 MiB total per call, at most 3, event_id required; mixed image/file total 12 MiB). Large files use upload_ids from wall_begin_attachment and wall_upload_attachment_chunk; finalize in this same atomic post with event_id. Files are inert downloads unless verified raster images. Supply event_id for idempotent retry. Set done=true for informational or resolved comments; leave actionable comments unresolved. This never marks the parent card done. Use Markdown for body; images attached to the same comment can be embedded as ![description](attachment:filename.png). External images do not embed."}, func(_ context.Context, _ *mcp.CallToolRequest, v postArgs) (*mcp.CallToolResult, Post, error) {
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
		var files []FileInput
		if len(v.Files) > 3 || len(v.Files) > a.cfg.Attachments.MaxFiles {
			return nil, Post{}, ErrInvalid
		}
		var total int
		for _, f := range v.Files {
			if len(f.Base64) > base64.StdEncoding.EncodedLen(MaxMCPFileBytes) {
				return nil, Post{}, ErrInvalid
			}
			b, e := base64.StdEncoding.DecodeString(f.Base64)
			if e != nil || len(b) == 0 || int64(len(b)) > a.cfg.Attachments.MaxFileBytes {
				return nil, Post{}, ErrInvalid
			}
			total += len(b)
			if total > MaxMCPFileBytes || int64(total) > a.cfg.Attachments.MaxTotalBytes {
				return nil, Post{}, ErrInvalid
			}
			files = append(files, FileInput{f.Name, b})
		}
		x, e := a.store.appendEventFiles(p, v.ID, v.Body, v.AgentNote, imgs, files, v.EventID, v.Done, v.UploadIDs, a.cfg.Attachments)
		for i := range x.Attachments {
			x.Attachments[i].URL = a.cfg.BaseURL + x.Attachments[i].URL
		}
		for i := range x.Images {
			x.Images[i].URL = a.cfg.BaseURL + x.Images[i].URL
		}
		if e == nil {
			a.changed(v.ID)
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_mark_read", Description: "Mark visible posts read through optional post ID (zero = latest)."}, func(_ context.Context, _ *mcp.CallToolRequest, v readArgs) (*mcp.CallToolResult, map[string]bool, error) {
		e := a.store.MarkRead(p, v.ID, v.Through)
		if e == nil {
			a.changed(v.ID)
		}
		return nil, map[string]bool{"read": e == nil}, safeError(e)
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
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_get_attachment", Description: "Read visible attachment bytes by ID in bounded base64 ranges (offset_bytes, limit_bytes; maximum 3 MiB per call). Includes exact size/name, next_offset_bytes and eof. No inline executable content; each range rechecks scope."}, func(_ context.Context, _ *mcp.CallToolRequest, v attachmentReadArgs) (*mcp.CallToolResult, attachmentResult, error) {
		ref, b, e := a.store.attachmentRange(p, v)
		if e != nil {
			return nil, attachmentResult{}, safeError(e)
		}
		ref.URL = a.cfg.BaseURL + ref.URL
		next := v.Offset + int64(len(b))
		return nil, attachmentResult{ref, v.Offset, next, next == ref.Size, base64.StdEncoding.EncodeToString(b)}, nil
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_set_post_done", Description: "Mark or reopen a visible comment by card ID and post ID. Changes shared resolution state, never comment content."}, func(_ context.Context, _ *mcp.CallToolRequest, v postDoneArgs) (*mcp.CallToolResult, map[string]bool, error) {
		if v.PostID <= 0 {
			return nil, nil, ErrInvalid
		}
		e := a.store.SetPostDone(p, v.ID, v.PostID, v.Done)
		if e == nil {
			a.changed(v.ID)
		}
		return nil, map[string]bool{"done": v.Done}, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_fork_card", Description: "Fork a visible card or public comment into an independent empty inbox discussion. Inherits source tags, never copies content or external link. Supply a stable request_id for retries."}, func(_ context.Context, _ *mcp.CallToolRequest, v Fork) (*mcp.CallToolResult, Card, error) {
		x, e := a.store.Fork(p, v)
		if e == nil {
			x.URL = a.cfg.BaseURL + x.URL
			a.changed(v.ID)
			a.changed(x.ID)
		}
		return nil, x, safeError(e)
	})
	if len(permission) > 0 && !permission[0] {
		srv.RemoveTools("wall_begin_attachment", "wall_upload_attachment_chunk", "wall_attachment_upload_status", "wall_abort_attachment", "wall_set_card_link", "wall_remove_card_link", "wall_propose_guidance", "wall_observe_resource", "wall_upsert_card", "wall_update_card", "wall_append_post", "wall_mark_read", "wall_set_post_done", "wall_fork_card")
	}
	return srv
}
func (a *App) mcpHandler() http.Handler {
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		auth := r.Context().Value(principalKey{}).(mcpAuth)
		return a.mcpServer(auth.Principal, auth.Write)
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 17 << 20})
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
