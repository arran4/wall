package wall

import (
	"errors"
	"testing"
)

const agentRuleText = "if\n - Source: Status(done)\n - Target: Status(blocked)\nthen\n - Target.SetStatus(inbox)"

func TestAgentRelationCreationAndCascade(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "alpha", "project:alpha")
	peer, _ := agent(t, s, "peer", "project:alpha")
	source := relationPut(t, s, "source", "done", "project:alpha")
	target := relationPut(t, s, "target", "blocked", "project:alpha")
	hidden := relationPut(t, s, "hidden", "blocked", "project:beta")
	relationAdd(t, s, Relation{SourceID: target.ID, TargetID: hidden.ID, Condition: Condition{Status: "inbox"}, Action: RelationAction{Status: "done"}})
	in := AgentRelationInput{SourceID: source.ID, TargetID: target.ID, SourceRevision: source.Revision, TargetRevision: target.Revision, EventID: "create:1", RuleText: agentRuleText}
	r, e := s.CreateAgentRelation(p, in)
	if e != nil || r.CreatorID != p.ID || r.ID == 0 {
		t.Fatal(r, e)
	}
	if relationGet(t, s, target.ID).Status != "blocked" {
		t.Fatal("retroactive replay")
	}
	retry, e := s.CreateAgentRelation(p, in)
	if e != nil || retry.ID != r.ID {
		t.Fatal(retry, e)
	}
	bad := in
	bad.RuleText += "\n - Target.AddLabel(ready)"
	if _, e = s.CreateAgentRelation(p, bad); !errors.Is(e, ErrConflict) {
		t.Fatal("event collision", e)
	}
	bad = in
	bad.EventID = "outside"
	bad.TargetID, bad.TargetRevision = hidden.ID, hidden.Revision
	if _, e = s.CreateAgentRelation(p, bad); !errors.Is(e, ErrNotFound) {
		t.Fatal("out-of-scope target", e)
	}
	bad = in
	bad.EventID = "stale"
	bad.TargetRevision++
	if _, e = s.CreateAgentRelation(p, bad); !errors.Is(e, ErrConflict) {
		t.Fatal("stale target revision", e)
	}
	bad = in
	bad.EventID = "cycle"
	bad.SourceID, bad.TargetID = target.ID, source.ID
	bad.SourceRevision, bad.TargetRevision = target.Revision, source.Revision
	if _, e = s.CreateAgentRelation(p, bad); !errors.Is(e, ErrConflict) {
		t.Fatal("cycle accepted", e)
	}
	if e = s.DisableAgentRelation(peer, r.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal("peer disabled rule", e)
	}
	// Owner triggers the rule, but its creator still constrains downstream
	// owner-authored actions and cannot launder access into hidden cards.
	inbox, done := "inbox", "done"
	relationUpdate(t, s, owner, Update{ID: source.ID, Status: &inbox})
	relationUpdate(t, s, owner, Update{ID: source.ID, Status: &done})
	if relationGet(t, s, target.ID).Status != "inbox" || relationGet(t, s, hidden.ID).Status != "blocked" {
		t.Fatal("cascade violated creator scope")
	}
	if e = s.DisableAgentRelation(p, r.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.DisableAgentRelation(p, r.ID); e != nil {
		t.Fatal(e)
	}
	r2, e := s.CreateAgentRelation(p, in)
	if e != nil || r2.Enabled || r2.ID != r.ID {
		t.Fatal("retry reenabled disabled rule", r2, e)
	}
}

func TestAgentRelationRechecksCurrentGrant(t *testing.T) {
	for _, mode := range []string{"revoked", "read-only", "retagged"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := newStore(t)
			p, _ := agent(t, s, "alpha", "project:alpha")
			source := relationPut(t, s, "source", "inbox", "project:alpha")
			target := relationPut(t, s, "target", "blocked", "project:alpha")
			in := AgentRelationInput{SourceID: source.ID, TargetID: target.ID, SourceRevision: source.Revision, TargetRevision: target.Revision, EventID: "create:1", RuleText: agentRuleText}
			r, e := s.CreateAgentRelation(p, in)
			if e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "revoked":
				e = s.Revoke(p.ID)
			case "read-only":
				e = s.UpdateAgent(p.ID, "alpha", []string{"project:alpha"}, false, 1)
			case "retagged":
				e = s.UpdateAgent(p.ID, "alpha", []string{"project:beta"}, true, 1)
			}
			if e != nil {
				t.Fatal(e)
			}
			done := "done"
			relationUpdate(t, s, owner, Update{ID: source.ID, Status: &done})
			if relationGet(t, s, target.ID).Status != "blocked" {
				t.Fatal("lost grant still executes")
			}
			var outcome string
			if e = s.db.QueryRow("SELECT outcome FROM relation_runs WHERE rule_id=?", r.ID).Scan(&outcome); e != nil || outcome != "scope_denied" {
				t.Fatal(outcome, e)
			}
			if _, e = s.CreateAgentRelation(p, in); !errors.Is(e, ErrScope) && !errors.Is(e, ErrNotFound) {
				t.Fatal("receipt leaks after grant change", e)
			}
		})
	}
}

func TestAgentRelationOAuthScope(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "oauth", "project:alpha")
	source := relationPut(t, s, "source", "inbox", "project:alpha")
	target := relationPut(t, s, "target", "blocked", "project:alpha")
	if _, e := s.db.Exec("INSERT INTO oauth_clients(id,name,redirects,created) VALUES('client','Synthetic','[]',1); INSERT INTO oauth_grants(id,client,resource,scope) VALUES(?,'client','https://example.invalid/mcp',?)", p.ID, oauthRead); e != nil {
		t.Fatal(e)
	}
	in := AgentRelationInput{SourceID: source.ID, TargetID: target.ID, SourceRevision: source.Revision, TargetRevision: target.Revision, EventID: "oauth:1", RuleText: agentRuleText}
	if _, e := s.CreateAgentRelation(p, in); !errors.Is(e, ErrScope) {
		t.Fatal("OAuth read grant can author", e)
	}
	if _, e := s.db.Exec("UPDATE oauth_grants SET scope=? WHERE id=?", oauthScope, p.ID); e != nil {
		t.Fatal(e)
	}
	r, e := s.CreateAgentRelation(p, in)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := s.db.Exec("UPDATE oauth_grants SET scope=? WHERE id=?", oauthRead, p.ID); e != nil {
		t.Fatal(e)
	}
	done := "done"
	relationUpdate(t, s, owner, Update{ID: source.ID, Status: &done})
	if relationGet(t, s, target.ID).Status != "blocked" {
		t.Fatal("OAuth downgrade ignored")
	}
	var outcome string
	if e = s.db.QueryRow("SELECT outcome FROM relation_runs WHERE rule_id=?", r.ID).Scan(&outcome); e != nil || outcome != "scope_denied" {
		t.Fatal(outcome, e)
	}
}
