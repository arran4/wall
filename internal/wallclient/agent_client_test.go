package wallclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func syntheticAgentToken() string {
	return "wall_agent_cli_" + strings.Repeat("a", 40) + "." + strings.Repeat("b", 43)
}
func TestAgentCredentialProfiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "wall")
	c := AgentCredential{"https://wall.example.test", "", strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32), time.Now().Add(time.Hour).UnixMilli(), syntheticAgentToken()}
	if e := saveAgentCredential(dir, c, false); e != nil {
		t.Fatal(e)
	}
	if e := saveAgentCredential(dir, c, false); e != nil {
		t.Fatal("exact repeat", e)
	}
	i, e := os.Stat(filepath.Join(dir, agentFilename(c)))
	if e != nil || i.Mode().Perm() != 0600 {
		t.Fatal("private credential", e)
	}
	if got, e := loadAgentCredential(dir, c.Origin, "", c.AgentID, c.CardID); e != nil || got != c {
		t.Fatal("load", e)
	}
	if _, e := Load(dir, c.Origin, ""); e == nil {
		t.Fatal("owner selector accepted agent profile")
	}
	c2 := c
	c2.TenantID = strings.Repeat("d", 32)
	if e := saveAgentCredential(dir, c2, false); e != nil {
		t.Fatal(e)
	}
	if _, e := loadAgentCredential(dir, c.Origin, "", c.AgentID, c.CardID); e == nil {
		t.Fatal("ambiguous tenant selected")
	}
	if got, e := loadAgentCredential(dir, c.Origin, c2.TenantID, c.AgentID, c.CardID); e != nil || got != c2 {
		t.Fatal("explicit tenant", e)
	}
	renewed := c
	renewed.GrantID = strings.Repeat("e", 32)
	if e := saveAgentCredential(dir, renewed, false); e == nil {
		t.Fatal("implicit replacement")
	}
	if e := saveAgentCredential(dir, renewed, true); e != nil {
		t.Fatal("explicit replacement", e)
	}
	if e := removeAgentCredential(dir, c); e == nil {
		t.Fatal("stale profile removed")
	}
	if e := removeAgentCredential(dir, renewed); e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(dir, agentFilename(c))
	if e = os.Symlink(filepath.Join(dir, agentFilename(c2)), p); e != nil {
		t.Fatal(e)
	}
	if e = saveAgentCredential(dir, c, true); e == nil {
		t.Fatal("symlink replaced")
	}
}
func TestAgentClientIdentityScopeAndExpiry(t *testing.T) {
	token := syntheticAgentToken()
	agent := strings.Repeat("a", 32)
	card := strings.Repeat("b", 32)
	calls := 0
	var id AgentIdentity
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("wrong authorization")
		}
		if r.URL.Path != agentEndpoint+"/identity" {
			t.Error("unexpected request")
		}
		json.NewEncoder(w).Encode(id)
	}))
	defer srv.Close()
	id.Origin = srv.URL
	id.AgentID = agent
	id.Credential.ID = strings.Repeat("c", 32)
	id.Credential.Actor = agent
	id.Credential.CardID = card
	id.Credential.Issuer = srv.URL
	id.Credential.Audience = srv.URL + agentEndpoint
	id.Credential.Scope = "post:append"
	id.Credential.Issued = time.Now().UnixMilli()
	id.Credential.Expires = time.Now().Add(time.Hour).UnixMilli()
	if _, e := New(srv.URL, token, nil); e == nil {
		t.Fatal("owner client accepted agent token")
	}
	if _, e := NewAgent(srv.URL, "wall_cli_"+strings.Repeat("a", 64), nil); e == nil {
		t.Fatal("agent accepted owner token")
	}
	a, e := NewAgent(srv.URL, token, nil)
	if e != nil {
		t.Fatal(e)
	}
	got, e := a.Identity(context.Background())
	if e != nil || got.AgentID != agent {
		t.Fatal("identity", e)
	}
	if _, e = a.Append(context.Background(), got, strings.Repeat("d", 32), "x", "event", nil); e == nil {
		t.Fatal("wrong card accepted")
	}
	if calls != 1 {
		t.Fatal("wrong card was transmitted")
	}
	got.Credential.Expires = 1
	if _, e = a.Append(context.Background(), got, card, "x", "event", nil); e == nil {
		t.Fatal("expired token accepted")
	}
	if calls != 1 {
		t.Fatal("expired append was transmitted")
	}
	id.Credential.Actor = strings.Repeat("d", 32)
	if _, e = a.Identity(context.Background()); e == nil {
		t.Fatal("wrong subject accepted")
	}
	id.Credential.Actor = agent
	id.Credential.Audience = "https://wrong.test"
	if _, e = a.Identity(context.Background()); e == nil {
		t.Fatal("wrong audience accepted")
	}
}
