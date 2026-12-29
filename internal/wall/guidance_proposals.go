package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

type GuidanceProposalInput struct {
	EventID          string `json:"event_id"`
	ExpectedRevision string `json:"expected_revision"`
	Operation        string `json:"operation"`
	Body             string `json:"body"`
	Reason           string `json:"reason"`
}

type GuidanceProposalReceipt struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

type GuidanceProposal struct {
	GuidanceProposalReceipt
	AgentID, Author, EventID, BaseRevision, BaseBody, Operation, Body, ProposedBody, Reason string
	Created, Decided                                                                        int64
	DecisionAuthor, ApprovedRevision                                                        string
	Stale                                                                                   bool
}

type GuidanceDiffLine struct {
	Kind, Text string
}

// A line-oriented diff keeps the unchanged common prefix/suffix out of the
// changed block without interpreting markdown or HTML supplied by agents.
func (p GuidanceProposal) Diff() []GuidanceDiffLine {
	lines := func(v string) []string {
		if v == "" {
			return nil
		}
		return strings.Split(v, "\n")
	}
	before, after := lines(p.BaseBody), lines(p.ProposedBody)
	var result []GuidanceDiffLine
	for len(before) > 0 && len(after) > 0 && before[0] == after[0] {
		result = append(result, GuidanceDiffLine{" ", before[0]})
		before, after = before[1:], after[1:]
	}
	var suffix []GuidanceDiffLine
	for len(before) > 0 && len(after) > 0 && before[len(before)-1] == after[len(after)-1] {
		suffix = append(suffix, GuidanceDiffLine{" ", before[len(before)-1]})
		before, after = before[:len(before)-1], after[:len(after)-1]
	}
	for _, v := range before {
		result = append(result, GuidanceDiffLine{"-", v})
	}
	for _, v := range after {
		result = append(result, GuidanceDiffLine{"+", v})
	}
	for i := len(suffix) - 1; i >= 0; i-- {
		result = append(result, suffix[i])
	}
	return result
}

const proposalCols = "id,status,agent_id,author,event_id,base_revision,base_body,operation,body,proposed_body,reason,created,decided,decision_author,COALESCE(approved_revision,'')"

func scanProposal(row scanner) (GuidanceProposal, error) {
	var p GuidanceProposal
	e := row.Scan(&p.ID, &p.Status, &p.AgentID, &p.Author, &p.EventID, &p.BaseRevision, &p.BaseBody, &p.Operation, &p.Body, &p.ProposedBody, &p.Reason, &p.Created, &p.Decided, &p.DecisionAuthor, &p.ApprovedRevision)
	return p, e
}

func agentGuidanceBase(r *GuidanceRevision) (revision, body string) {
	if r != nil && r.Shared {
		return defaultGuidanceVersion + ":" + r.ID, r.Body
	}
	return defaultGuidanceVersion, ""
}

// Proposals are installation-wide suggestions, not card mutations. Only an
// active agent may submit; the stored base is precisely what that agent saw.
// An unshared legacy revision is never visible or inadvertently included.
func (s *Store) ProposeGuidance(p Principal, in GuidanceProposalInput) (GuidanceProposalReceipt, error) {
	if p.Owner {
		return GuidanceProposalReceipt{}, ErrScope
	}
	if len(in.EventID) == 0 || len(in.EventID) > 128 || len(in.ExpectedRevision) > 128 ||
		len(in.Body) > 24000 || len(in.Reason) > 2000 || !utf8.ValidString(in.Body) || !utf8.ValidString(in.Reason) ||
		!utf8.ValidString(in.EventID) || (in.Operation != "append" && in.Operation != "amend") ||
		strings.TrimSpace(in.Reason) == "" || (in.Operation == "append" && strings.TrimSpace(in.Body) == "") {
		return GuidanceProposalReceipt{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.requireWrite(p); e != nil {
		return GuidanceProposalReceipt{}, e
	}
	tx, e := s.db.Begin()
	if e != nil {
		return GuidanceProposalReceipt{}, e
	}
	defer tx.Rollback()
	var name string
	e = tx.QueryRow("SELECT name FROM agents WHERE id=? AND revoked=0", p.ID).Scan(&name)
	if errors.Is(e, sql.ErrNoRows) {
		return GuidanceProposalReceipt{}, ErrScope
	}
	if e != nil {
		return GuidanceProposalReceipt{}, e
	}
	prior, e := scanProposal(tx.QueryRow("SELECT "+proposalCols+" FROM guidance_proposals WHERE agent_id=? AND event_id=?", p.ID, in.EventID))
	if e == nil {
		if prior.BaseRevision != in.ExpectedRevision || prior.Operation != in.Operation || prior.Body != in.Body || prior.Reason != in.Reason {
			return GuidanceProposalReceipt{}, fmt.Errorf("%w: event_id already used with different content", ErrConflict)
		}
		return prior.GuidanceProposalReceipt, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return GuidanceProposalReceipt{}, e
	}
	current, e := currentGuidance(tx)
	if e != nil {
		return GuidanceProposalReceipt{}, e
	}
	revision, body := agentGuidanceBase(current)
	if revision != in.ExpectedRevision {
		return GuidanceProposalReceipt{}, fmt.Errorf("%w: refresh guidance before proposing", ErrConflict)
	}
	next := in.Body
	if in.Operation == "append" && body != "" {
		next = body + "\n\n" + in.Body
	}
	if len(next) > 24000 || next == body {
		return GuidanceProposalReceipt{}, ErrInvalid
	}
	id, e := randomID(16)
	if e != nil {
		return GuidanceProposalReceipt{}, e
	}
	if _, e = tx.Exec("INSERT INTO guidance_proposals(id,agent_id,author,event_id,base_revision,base_body,operation,body,proposed_body,reason,created) VALUES(?,?,?,?,?,?,?,?,?,?,?)",
		id, p.ID, name, in.EventID, revision, body, in.Operation, in.Body, next, in.Reason, s.stamp()); e != nil {
		return GuidanceProposalReceipt{}, e
	}
	return GuidanceProposalReceipt{id, "pending"}, tx.Commit()
}

func (s *Store) GuidanceProposals(p Principal) ([]GuidanceProposal, error) {
	if !p.Owner {
		return nil, ErrScope
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, e := currentGuidance(s.db)
	if e != nil {
		return nil, e
	}
	revision, _ := agentGuidanceBase(current)
	rows, e := s.db.Query("SELECT " + proposalCols + " FROM guidance_proposals ORDER BY status='pending' DESC,created DESC,id DESC")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []GuidanceProposal
	for rows.Next() {
		prop, e := scanProposal(rows)
		if e != nil {
			return nil, e
		}
		prop.Stale = prop.BaseRevision != revision || (current != nil && !current.Shared)
		out = append(out, prop)
	}
	return out, rows.Err()
}

// Approval and recording the decision are one transaction. The proposal's
// base must still be current, and owner-only legacy guidance must first be
// explicitly transitioned by its owner.
func (s *Store) DecideGuidanceProposal(p Principal, id, decision string) error {
	if !p.Owner {
		return ErrScope
	}
	if decision != "approved" && decision != "dismissed" {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	prop, e := scanProposal(tx.QueryRow("SELECT "+proposalCols+" FROM guidance_proposals WHERE id=?", id))
	if errors.Is(e, sql.ErrNoRows) {
		return ErrNotFound
	}
	if e != nil {
		return e
	}
	if prop.Status != "pending" {
		if prop.Status == decision {
			return nil
		}
		return ErrConflict
	}
	var approved any
	if decision == "approved" {
		current, e := currentGuidance(tx)
		if e != nil {
			return e
		}
		revision, _ := agentGuidanceBase(current)
		if revision != prop.BaseRevision || (current != nil && !current.Shared) {
			return fmt.Errorf("%w: guidance changed; dismiss and request an updated proposal", ErrConflict)
		}
		var active bool
		if e = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM agents WHERE id=? AND revoked=0)", prop.AgentID).Scan(&active); e != nil {
			return e
		}
		if !active {
			return fmt.Errorf("%w: proposing agent is no longer registered", ErrConflict)
		}
		expected := ""
		if current != nil {
			expected = current.ID
		}
		r, e := s.setGuidance(tx, p, expected, prop.ProposedBody, true)
		if e != nil {
			return e
		}
		approved = r.ID
	}
	if _, e = tx.Exec("UPDATE guidance_proposals SET status=?,decided=?,decision_author=?,approved_revision=? WHERE id=?", decision, s.stamp(), p.ID, approved, id); e != nil {
		return e
	}
	return tx.Commit()
}
