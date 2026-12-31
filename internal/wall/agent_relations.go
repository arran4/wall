package wall

import (
	"database/sql"
	_ "embed"
	"errors"
)

//go:embed schema-v16.sql
var schemaV16 string

type AgentRelationInput struct {
	SourceID       string `json:"source_id"`
	TargetID       string `json:"target_id"`
	SourceRevision int64  `json:"source_revision"`
	TargetRevision int64  `json:"target_revision"`
	EventID        string `json:"event_id"`
	RuleText       string `json:"rule_text"`
}

// A durable rule is not a fresh credential. On every use check the current
// grant, including revocation, direct-token write permission and OAuth scope.
func checkRelationGrant(q cardQueryer, p Principal, source, target string) error {
	if p.Owner {
		return nil
	}
	var write bool
	e := q.QueryRow("SELECT COALESCE(g.scope=?,a.can_write) FROM agents a LEFT JOIN oauth_grants g ON g.id=a.id WHERE a.id=? AND a.revoked=0", oauthScope, p.ID).Scan(&write)
	if errors.Is(e, sql.ErrNoRows) || e == nil && !write {
		return ErrScope
	}
	if e != nil {
		return e
	}
	if _, e = relationCard(q, p, source); e != nil {
		return e
	}
	_, e = relationCard(q, p, target)
	return e
}

// CreateAgentRelation uses the same validated DSL and cycle guard as owner
// rules. Receipts are written with the rule in a single transaction.
func (s *Store) CreateAgentRelation(p Principal, in AgentRelationInput) (Relation, error) {
	if p.Owner || in.EventID == "" || in.SourceRevision < 1 || in.TargetRevision < 1 {
		return Relation{}, ErrInvalid
	}
	digest, e := mutationDigest(in.EventID, in)
	if e != nil {
		return Relation{}, e
	}
	var invalidation RelationInvalidation
	c, t, a, e := parseRuleDSL(in.RuleText, &invalidation)
	if e != nil {
		return Relation{}, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return Relation{}, e
	}
	defer tx.Rollback()
	if e = checkRelationGrant(tx, p, in.SourceID, in.TargetID); e != nil {
		return Relation{}, e
	}
	var oldDigest string
	var ruleID int64
	e = tx.QueryRow("SELECT digest,rule_id FROM relation_create_receipts WHERE actor=? AND event_id=?", p.ID, in.EventID).Scan(&oldDigest, &ruleID)
	if e == nil {
		if oldDigest != digest {
			return Relation{}, ErrConflict
		}
		return scanRelation(tx.QueryRow("SELECT "+relationCols+" FROM card_relations WHERE id=?", ruleID))
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return Relation{}, e
	}
	source, e := relationCard(tx, p, in.SourceID)
	if e != nil {
		return Relation{}, e
	}
	target, e := relationCard(tx, p, in.TargetID)
	if e != nil {
		return Relation{}, e
	}
	if source.Revision != in.SourceRevision || target.Revision != in.TargetRevision {
		return Relation{}, ErrConflict
	}
	v, e := insertRelation(tx, p, Relation{SourceID: in.SourceID, TargetID: in.TargetID, Condition: c, TargetCondition: t, Action: a, Invalidation: &invalidation})
	if e != nil {
		return Relation{}, e
	}
	if _, e = tx.Exec("INSERT INTO relation_create_receipts(actor,event_id,digest,rule_id) VALUES(?,?,?,?)", p.ID, in.EventID, digest, v.ID); e != nil {
		return Relation{}, e
	}
	return v, tx.Commit()
}

func (s *Store) DisableAgentRelation(p Principal, id int64, revision ...int64) error {
	if p.Owner || id < 1 {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	r, e := scanRelation(tx.QueryRow("SELECT "+relationCols+" FROM card_relations WHERE id=? AND creator=?", id, p.ID))
	if errors.Is(e, sql.ErrNoRows) {
		return ErrNotFound
	}
	if e != nil {
		return e
	}
	if e = checkRelationGrant(tx, p, r.SourceID, r.TargetID); e != nil {
		return e
	}
	if r.GroupID != "" {
		if e = s.disableGroupMember(tx, p, r, revision); e != nil {
			return e
		}
		return tx.Commit()
	}
	if _, e = tx.Exec("UPDATE card_relations SET enabled=0 WHERE id=?", id); e != nil {
		return e
	}
	return tx.Commit()
}
