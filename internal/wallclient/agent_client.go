package wallclient

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"time"
)

const agentEndpoint = "/api/v1/agent-cli"

var agentTokenRE = regexp.MustCompile(`^wall_agent_cli_[A-Za-z0-9_-]+\.[A-Za-z0-9_-]{43}$`)
var agentEventRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,119}$`)

type AgentIdentity struct {
	Origin     string `json:"origin"`
	TenantID   string `json:"tenant_id"`
	AgentID    string `json:"agent_id"`
	AgentName  string `json:"agent_name"`
	Credential struct {
		ID       string `json:"jti"`
		Actor    string `json:"sub"`
		CardID   string `json:"card_id"`
		Issuer   string `json:"iss"`
		Audience string `json:"aud"`
		Scope    string `json:"scope"`
		Issued   int64  `json:"issued_ms"`
		Expires  int64  `json:"expires_ms"`
	} `json:"credential"`
}
type AgentClient struct{ client *Client }

func NewAgent(origin, token string, transport http.RoundTripper) (*AgentClient, error) {
	o, e := Origin(origin)
	if e != nil {
		return nil, e
	}
	if len(token) > 4096 || !agentTokenRE.MatchString(token) {
		return nil, errors.New("invalid signed Wall agent CLI token format")
	}
	return &AgentClient{&Client{o, token, &http.Client{Transport: transport, Timeout: 6 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect refused") }}}}, nil
}
func (a *AgentClient) Identity(ctx context.Context) (AgentIdentity, error) {
	var id AgentIdentity
	if e := a.client.request(ctx, "GET", agentEndpoint+"/identity", "", nil, 0, &id); e != nil {
		return id, e
	}
	o, e := Origin(id.Origin)
	issuer := a.client.origin
	if id.TenantID != "" {
		if !cardIDRE.MatchString(id.TenantID) {
			return AgentIdentity{}, errors.New("invalid tenant identity")
		}
		issuer += "/t/" + id.TenantID
	}
	c := id.Credential
	if e != nil || o != a.client.origin || !cardIDRE.MatchString(id.AgentID) || c.Actor != id.AgentID || !cardIDRE.MatchString(c.CardID) || !cardIDRE.MatchString(c.ID) || c.Issuer != issuer || c.Audience != a.client.origin+agentEndpoint || c.Scope != "post:append" || c.Expires <= c.Issued || c.Expires-c.Issued > 24*time.Hour.Milliseconds() {
		return AgentIdentity{}, errors.New("Wall agent identity or scope did not match")
	}
	if c.Expires <= time.Now().UnixMilli() {
		return AgentIdentity{}, errors.New("Wall agent credential expired; mint a fresh credential")
	}
	return id, nil
}
func (a *AgentClient) Revoke(ctx context.Context) error {
	var out struct {
		Revoked bool `json:"revoked"`
	}
	if e := a.client.request(ctx, "POST", agentEndpoint+"/revoke", "", nil, 0, &out); e != nil {
		return e
	}
	if !out.Revoked {
		return errors.New("Wall did not confirm agent credential revocation")
	}
	return nil
}
func (a *AgentClient) Append(ctx context.Context, id AgentIdentity, cardRef, body, event string, paths []string) (PostResult, error) {
	card, e := CardID(a.client.origin, cardRef)
	if e != nil {
		return PostResult{}, e
	}
	if id.Credential.CardID != card || id.AgentID != id.Credential.Actor || id.Credential.Scope != "post:append" {
		return PostResult{}, errors.New("agent credential is restricted to its exact card and append scope")
	}
	if id.Credential.Expires <= time.Now().UnixMilli() {
		return PostResult{}, errors.New("Wall agent credential expired; preserve files and mint a fresh credential")
	}
	if !agentEventRE.MatchString(event) {
		return PostResult{}, errors.New("agent event ID requires 1–120 ASCII letters, digits or ._:-")
	}
	return a.client.appendTo(ctx, agentEndpoint, card, body, event, paths)
}
