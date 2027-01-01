package wall

import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (a *App) registerActionWebhookTools(srv *mcp.Server, p Principal, write bool) {
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_validate_action_webhook", Annotations: readToolHints(), Description: "Validate new target-only when / - Webhook() / if Target: / then Target action / optional invalidate rule; no ID or signing key is allocated."}, func(_ context.Context, _ *mcp.CallToolRequest, in ruleTextArgs) (*mcp.CallToolResult, ruleTextArgs, error) {
		d, e := parseWebhookRule(in.RuleText)
		if e != nil {
			return nil, ruleTextArgs{}, e
		}
		return nil, ruleTextArgs{RuleText: formatWebhookRule("", d)}, nil
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_action_webhooks", Annotations: readToolHints(), Description: "Inspect signed action callbacks on a scoped card; signing keys are never returned. Includes immutable rule and hook ID, scope, expiry, revocation and lifetime, and up to 50 recent delivery receipts for your own rules."}, func(_ context.Context, _ *mcp.CallToolRequest, in getArgs) (*mcp.CallToolResult, struct {
		Webhooks []ActionWebhook `json:"webhooks"`
	}, error) {
		x, e := a.store.ListActionWebhooks(p, in.ID)
		a.webhookURLs(x)
		return nil, struct {
			Webhooks []ActionWebhook `json:"webhooks"`
		}{x}, safeError(e)
	})
	if !write {
		return
	}
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_create_action_webhook", Annotations: additiveToolHints(true), Description: "Atomically create a signed target-only callback with existing scoped write grant, exact card revision, stable event_id, expires_ms (future Unix milliseconds, max 365 days), label and validated unbound Webhook() DSL. Optional rule_id issues another independent hook for your identical existing immutable rule, without changing it. Signing secret hex returned once only; store securely in the external system, never include in comments or logs. Retry recovers same URL but not secret; revoke/recreate if lost. Receipt actions are server-defined; requests cannot choose actions."}, func(_ context.Context, _ *mcp.CallToolRequest, in ActionWebhookInput) (*mcp.CallToolResult, ActionWebhookCreation, error) {
		x, e := a.store.CreateActionWebhook(p, in)
		if e == nil {
			x.URL = a.actionWebhookURL(x.HookID)
			a.changed("")
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_update_action_webhook", Annotations: mutableToolHints(false), Description: "Update only your callback display label and/or finite expiry (future Unix milliseconds within 365 days). Supply card_id, hook_id and expected_revision from metadata_revision. Does not change key, URL, action, guard or authority; revoked, invalidated and expired hooks cannot be revived. Owner can manage any scoped hook."}, func(_ context.Context, _ *mcp.CallToolRequest, in ActionWebhookMetadataInput) (*mcp.CallToolResult, ActionWebhook, error) {
		x, e := a.store.UpdateActionWebhookMetadata(p, in)
		if e == nil {
			x.URL = a.actionWebhookURL(x.HookID)
			a.changed("")
		}
		return nil, x, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_revoke_action_webhook", Annotations: mutableToolHints(true), Description: "Permanently revoke your own signed callback, retaining audit receipts. Owner may revoke any; action definition and target are immutable after creation."}, func(_ context.Context, _ *mcp.CallToolRequest, in struct {
		CardID string `json:"card_id"`
		HookID string `json:"hook_id"`
	}) (*mcp.CallToolResult, map[string]bool, error) {
		e := a.store.RevokeActionWebhook(p, in.CardID, in.HookID)
		if e == nil {
			a.changed("")
		}
		return nil, map[string]bool{"revoked": e == nil}, safeError(e)
	})
}
