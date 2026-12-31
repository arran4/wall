package wall

import (
	"context"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func agentCLIBearer(r *http.Request) string {
	if r.Header.Get("Origin") != "" || r.URL.RawQuery != "" || len(r.Header.Values("Authorization")) != 1 {
		return ""
	}
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(tok, agentCLIPrefix) {
		return ""
	}
	return tok
}
func (a *App) agentCLIAudience() string { return a.cfg.BaseURL + agentCLIAudience }
func (a *App) agentCLIAuth(r *http.Request) (AgentCLIClaims, Principal, error) {
	return authenticateAgentCLI(a.store.db, agentCLIBearer(r), a.issuerURL(), a.agentCLIAudience(), a.store.stamp())
}
func (a *App) agentCLIRoutes(m *http.ServeMux) {
	if !a.oauthEnabled() {
		return
	}
	m.HandleFunc("POST /account/agent-cli/revoke", a.action(a.ownerRevokeAgentCLI))
	m.HandleFunc("GET /api/v1/agent-cli/identity", a.agentCLIIdentity)
	m.HandleFunc("POST /api/v1/agent-cli/revoke", a.agentCLIRevoke)
	m.HandleFunc("POST /api/v1/agent-cli/cards/{id}/posts", a.agentCLIPost)
}
func invalidAgentCLI(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="Wall agent CLI"`)
	cliAPIError(w, 401, "invalid_agent_cli_token")
}
func (a *App) agentCLIIdentity(w http.ResponseWriter, r *http.Request) {
	c, p, e := a.agentCLIAuth(r)
	if e != nil {
		invalidAgentCLI(w)
		return
	}
	oauthJSON(w, 200, map[string]any{"origin": a.cfg.BaseURL, "tenant_id": a.cfg.TenantID, "agent_id": p.ID, "agent_name": p.Name, "credential": c})
}
func (a *App) agentCLIRevoke(w http.ResponseWriter, r *http.Request) {
	c, p, e := a.agentCLIAuth(r)
	if e != nil {
		invalidAgentCLI(w)
		return
	}
	if e = a.store.revokeAgentCLI(p, c.CardID, c.ID); e != nil {
		cliAPIStoreError(w, e)
		return
	}
	oauthJSON(w, 200, map[string]bool{"revoked": true})
}
func (a *App) agentCLIPost(w http.ResponseWriter, r *http.Request) {
	c, _, e := a.agentCLIAuth(r)
	if e != nil {
		invalidAgentCLI(w)
		return
	}
	if c.CardID != r.PathValue("id") {
		cliAPIError(w, 403, "scope_denied")
		return
	}
	a.withResultMultipart(w, r, map[string]bool{"body": true, "event_id": true}, func(files []FileInput, limits AttachmentLimits) {
		out, e := a.store.appendAgentCLI(agentCLIBearer(r), a.issuerURL(), a.agentCLIAudience(), c.CardID, firstCLIValue(r, "body"), firstCLIValue(r, "event_id"), files, limits)
		if e != nil {
			cliAPIStoreError(w, e)
			return
		}
		out.CardURL = a.cardCanonicalURL(c.CardID)
		out.PostURL = a.postCanonicalURL(c.CardID, out.ID)
		for i := range out.Attachments {
			out.Attachments[i].URL = a.cfg.BaseURL + out.Attachments[i].URL
		}
		status := 201
		if out.Replayed {
			status = 200
		} else {
			a.changed(c.CardID)
		}
		oauthJSON(w, status, out)
	})
}
func (a *App) registerAgentCLITools(srv *mcp.Server, p Principal) {
	if !a.oauthEnabled() {
		return
	}
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(true), Name: "wall_issue_agent_cli_token", Annotations: mutableToolHints(false), Description: "Mint a signed, revocable agent-only bearer for append informational posts/files to exactly one authorized card. Default 60 minutes, range 1–1440. No owner authorization, read, routing, status, or broad API scope. Optional activity_generation binds an already-active lease of this agent/card; a newly committed informational append may renew only that exact live generation, never begin or restore it. Secret returned once: never print or place in URL; use protected local credential input."}, func(_ context.Context, _ *mcp.CallToolRequest, in AgentCLIInput) (*mcp.CallToolResult, AgentCLIGrant, error) {
		v, e := a.store.issueAgentCLI(p, a.issuerURL(), a.agentCLIAudience(), in)
		return nil, v, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_list_agent_cli_tokens", Annotations: readToolHints(), Description: "List only your own signed agent CLI grant metadata on the given scoped card. No secret is ever returned."}, func(_ context.Context, _ *mcp.CallToolRequest, in struct {
		CardID string `json:"card_id"`
	}) (*mcp.CallToolResult, struct {
		Grants []AgentCLIGrant `json:"grants"`
	}, error) {
		v, e := a.store.listAgentCLI(p, in.CardID, a.issuerURL(), a.agentCLIAudience())
		return nil, struct {
			Grants []AgentCLIGrant `json:"grants"`
		}{v}, safeError(e)
	})
	mcp.AddTool(srv, &mcp.Tool{Meta: oauthToolMeta(false), Name: "wall_revoke_agent_cli_token", Annotations: mutableToolHints(true), Description: "Revoke your own signed agent CLI credential by card_id and grant id, even when your card write permission has been withdrawn. Does not change posts or card status."}, func(_ context.Context, _ *mcp.CallToolRequest, in JobUploadSelector) (*mcp.CallToolResult, struct {
		Revoked bool `json:"revoked"`
	}, error) {
		e := a.store.revokeAgentCLI(p, in.CardID, in.ID)
		return nil, struct {
			Revoked bool `json:"revoked"`
		}{e == nil}, safeError(e)
	})
}

func (a *App) ownerRevokeAgentCLI(w http.ResponseWriter, r *http.Request, s Session) {
	if e := a.store.ownerRevokeAgentCLI(s, r.PostForm.Get("id")); e != nil {
		a.browserFail(w, r, e)
		return
	}
	http.Redirect(w, r, settingsAccountPath, http.StatusSeeOther)
}
