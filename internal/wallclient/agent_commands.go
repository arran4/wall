package wallclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"golang.org/x/term"
)

func agentInputToken(reader io.Reader) (string, error) {
	b, e := io.ReadAll(io.LimitReader(reader, 4097))
	if e != nil || len(b) > 4096 {
		return "", errors.New("agent credential unreadable")
	}
	token := strings.TrimSpace(string(b))
	if !agentTokenRE.MatchString(token) {
		return "", errors.New("invalid signed agent credential format")
	}
	return token, nil
}

// AgentAuthLogin is a subcommand `wall agent auth login` -- Save a verified card-scoped signed agent CLI credential, never an owner token.
// Flags:
//
//	hostname: --hostname Wall HTTPS origin
//	withToken: --with-token Read signed agent token from protected stdin
//	replace: --replace Explicitly replace the existing agent/card profile
func AgentAuthLogin(hostname string, withToken, replace bool) error {
	origin, e := Origin(hostname)
	if e != nil {
		return e
	}
	var token string
	if withToken {
		token, e = agentInputToken(os.Stdin)
	} else {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("interactive token entry needs a terminal; use --with-token for protected stdin")
		}
		fmt.Fprint(os.Stderr, "Signed agent token (input hidden): ")
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return errors.New("could not read signed agent credential")
		}
		token, e = agentInputToken(strings.NewReader(string(b)))
	}
	if e != nil {
		return e
	}
	c, e := NewAgent(origin, token, nil)
	if e != nil {
		return e
	}
	id, e := c.Identity(context.Background())
	if e != nil {
		return e
	}
	dir, e := ConfigDir()
	if e != nil {
		return e
	}
	if replace {
		fmt.Fprintln(os.Stderr, "Any prior token remains a separate grant; revoke it in Wall if still active.")
	}
	if e = saveAgentCredential(dir, agentCredential(id, token), replace); e != nil {
		return e
	}
	return json.NewEncoder(os.Stdout).Encode(id)
}
func agentConfigured(host, tenant, agent, card string, allowExpired bool) (string, AgentCredential, *AgentClient, error) {
	if host == "" && strings.Contains(card, "://") {
		u, e := url.Parse(card)
		if e == nil && u.User == nil {
			host = u.Scheme + "://" + u.Host
		}
	}
	dir, e := ConfigDir()
	if e != nil {
		return "", AgentCredential{}, nil, e
	}
	c, e := loadAgentCredential(dir, host, tenant, agent, card)
	if e != nil {
		return "", AgentCredential{}, nil, e
	}
	if !allowExpired && c.Expires <= time.Now().UnixMilli() {
		return "", AgentCredential{}, nil, errors.New("local agent credential expired; preserve result files and mint a fresh credential")
	}
	client, e := NewAgent(c.Origin, c.Token, nil)
	return dir, c, client, e
}
func verifyAgentProfile(c AgentCredential, client *AgentClient) (AgentIdentity, error) {
	id, e := client.Identity(context.Background())
	if e != nil {
		return id, e
	}
	if agentCredential(id, c.Token) != c {
		return AgentIdentity{}, errors.New("server agent identity does not match saved origin/tenant/agent/card/grant/expiry")
	}
	return id, nil
}

// AgentAuthStatus is a subcommand `wall agent auth status` -- Verify the selected agent/card grant and expiry, never print the secret.
// Flags:
//
//	hostname: --hostname Wall HTTPS origin
//	tenantID: --tenant-id Stable tenant ID when origin has multiple tenants
//	agentID: --agent-id Stable agent ID
//	card: --card Exact card ID or URL
func AgentAuthStatus(hostname, tenantID, agentID, card string) error {
	_, c, client, e := agentConfigured(hostname, tenantID, agentID, card, false)
	if e != nil {
		return e
	}
	id, e := verifyAgentProfile(c, client)
	if e != nil {
		return e
	}
	return json.NewEncoder(os.Stdout).Encode(id)
}

// AgentAuthLogout is a subcommand `wall agent auth logout` -- Revoke the selected agent credential and remove the local copy.
// Flags:
//
//	hostname: --hostname Wall HTTPS origin
//	tenantID: --tenant-id Stable tenant ID
//	agentID: --agent-id Stable agent ID
//	card: --card Exact card ID or URL
//	localOnly: --local-only Remove local copy only, e.g. when already expired or revoked
func AgentAuthLogout(hostname, tenantID, agentID, card string, localOnly bool) error {
	dir, c, client, e := agentConfigured(hostname, tenantID, agentID, card, localOnly)
	if e != nil {
		return e
	}
	if !localOnly {
		if _, e = verifyAgentProfile(c, client); e != nil {
			return e
		}
		if e = client.Revoke(context.Background()); e != nil {
			return fmt.Errorf("agent credential kept; server revocation not confirmed: %w", e)
		}
	} else {
		fmt.Fprintln(os.Stderr, "Local copy only; revoke the grant in Wall if it is still active.")
	}
	return removeAgentCredential(dir, c)
}

// AgentPostAdd is a subcommand `wall agent post add` -- Append an informational agent-authored post and optional files on its exact granted card.
// Flags:
//
//	hostname: --hostname Wall HTTPS origin (can be inferred from card URL)
//	tenantID: --tenant-id Stable tenant ID
//	agentID: --agent-id Stable agent ID
//	bodyFile: --body-file Markdown file or - for stdin
//	attach: --attach (type: []string) File to attach; repeat as needed
//	eventID: --event-id Stable event ID, identical for retries
//	card: @1 Card ID or canonical Wall card URL
func AgentPostAdd(hostname, tenantID, agentID, bodyFile string, attach []string, eventID, card string) error {
	_, c, client, e := agentConfigured(hostname, tenantID, agentID, card, false)
	if e != nil {
		return e
	}
	id, e := verifyAgentProfile(c, client)
	if e != nil {
		return e
	}
	var body string
	if bodyFile == "-" {
		body, e = ReadBody(os.Stdin)
	} else if bodyFile != "" {
		info, err := os.Stat(bodyFile)
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("body file must be a readable regular file")
		}
		f, err := os.Open(bodyFile)
		if err != nil {
			return errors.New("could not open body file")
		}
		defer f.Close()
		actual, err := f.Stat()
		if err != nil || !actual.Mode().IsRegular() {
			return errors.New("body file changed or is not regular")
		}
		body, e = ReadBody(f)
	}
	if e != nil {
		return e
	}
	result, e := client.Append(context.Background(), id, card, body, eventID, attach)
	if e != nil {
		return e
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
