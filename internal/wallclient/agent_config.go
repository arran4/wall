package wallclient

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type AgentCredential struct {
	Origin   string `json:"origin"`
	TenantID string `json:"tenant_id"`
	AgentID  string `json:"agent_id"`
	CardID   string `json:"card_id"`
	GrantID  string `json:"grant_id"`
	Expires  int64  `json:"expires_ms"`
	Token    string `json:"token"`
}

func agentFilename(c AgentCredential) string {
	h := sha256.Sum256([]byte(c.Origin + "\x00" + c.TenantID + "\x00" + c.AgentID + "\x00" + c.CardID))
	return "agent-credential-" + hex.EncodeToString(h[:]) + ".json"
}
func validateAgentCredential(c AgentCredential) error {
	o, e := Origin(c.Origin)
	if e != nil || o != c.Origin || len(c.Token) > 4096 || !agentTokenRE.MatchString(c.Token) || !cardIDRE.MatchString(c.AgentID) || !cardIDRE.MatchString(c.CardID) || !cardIDRE.MatchString(c.GrantID) || (c.TenantID != "" && !cardIDRE.MatchString(c.TenantID)) || c.Expires <= 0 {
		return errors.New("invalid Wall agent credential record")
	}
	return nil
}
func agentCredential(id AgentIdentity, token string) AgentCredential {
	return AgentCredential{id.Origin, id.TenantID, id.AgentID, id.Credential.CardID, id.Credential.ID, id.Credential.Expires, token}
}
func readAgentCredential(path string) (AgentCredential, error) {
	var c AgentCredential
	i, e := os.Lstat(path)
	if e != nil {
		return c, e
	}
	if !i.Mode().IsRegular() || i.Mode().Perm() != 0600 || i.Size() > 8192 {
		return c, errors.New("agent credential file must be a private regular file (mode 0600)")
	}
	f, e := os.Open(path)
	if e != nil {
		return c, e
	}
	defer f.Close()
	actual, e := f.Stat()
	if e != nil || !os.SameFile(i, actual) {
		return c, errors.New("agent credential changed while opening")
	}
	b, e := io.ReadAll(io.LimitReader(f, 8193))
	if e != nil || len(b) > 8192 || json.Unmarshal(b, &c) != nil {
		return c, errors.New("could not read agent credential")
	}
	if e = validateAgentCredential(c); e != nil || agentFilename(c) != filepath.Base(path) {
		return AgentCredential{}, errors.New("agent credential does not match origin/tenant/agent/card filename")
	}
	return c, nil
}
func saveAgentCredential(dir string, c AgentCredential, replace bool) error {
	if e := validateAgentCredential(c); e != nil {
		return e
	}
	if e := privateDir(dir, true); e != nil {
		return e
	}
	dest := filepath.Join(dir, agentFilename(c))
	previous, e := readAgentCredential(dest)
	if e == nil && previous == c {
		return nil
	}
	if e == nil && !replace {
		return errors.New("this agent/card profile already exists; explicitly replace or log out first")
	}
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	f, e := os.CreateTemp(dir, ".agent-credential-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = json.NewEncoder(f).Encode(c); e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return errors.New("could not save agent credential")
	}
	// Create-only uses a hard link to atomically refuse unexpected replacement.
	if !replace {
		e = os.Link(f.Name(), dest)
	} else {
		current, readErr := readAgentCredential(dest)
		if !os.IsNotExist(readErr) && (readErr != nil || current != previous) {
			return errors.New("agent credential changed during replacement")
		}
		e = os.Rename(f.Name(), dest)
	}
	if e != nil {
		return errors.New("could not atomically store agent credential")
	}
	root, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer root.Close()
	return root.Sync()
}
func loadAgentCredential(dir, origin, tenant, agent, card string) (AgentCredential, error) {
	o, e := Origin(origin)
	if e != nil {
		return AgentCredential{}, e
	}
	if card != "" {
		card, e = CardID(o, card)
		if e != nil {
			return AgentCredential{}, e
		}
	}
	if e = privateDir(dir, false); e != nil {
		return AgentCredential{}, e
	}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return AgentCredential{}, e
	}
	found := []AgentCredential{}
	for _, item := range entries {
		if !strings.HasPrefix(item.Name(), "agent-credential-") || !strings.HasSuffix(item.Name(), ".json") {
			continue
		}
		c, e := readAgentCredential(filepath.Join(dir, item.Name()))
		if e != nil {
			return AgentCredential{}, e
		}
		if c.Origin == o && (tenant == "" || c.TenantID == tenant) && (agent == "" || c.AgentID == agent) && (card == "" || c.CardID == card) {
			found = append(found, c)
		}
	}
	if len(found) != 1 {
		return AgentCredential{}, errors.New("select exactly one agent credential using --hostname, --tenant-id, --agent-id and --card")
	}
	return found[0], nil
}
func removeAgentCredential(dir string, c AgentCredential) error {
	if e := validateAgentCredential(c); e != nil {
		return e
	}
	if e := privateDir(dir, false); e != nil {
		return e
	}
	path := filepath.Join(dir, agentFilename(c))
	current, e := readAgentCredential(path)
	if e != nil {
		return e
	}
	if current != c {
		return errors.New("agent credential changed; will not remove it")
	}
	return os.Remove(path)
}
