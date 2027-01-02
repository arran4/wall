package wall

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Condition matches exact workflow labels, not prefixes: all must be present, none may
// be present, and if any is populated then at least one must be present.
type Condition struct {
	Queries []string `json:"queries,omitempty"`
	Status  string   `json:"status,omitempty"`
	All     []string `json:"all,omitempty"`
	None    []string `json:"none,omitempty"`
	Any     []string `json:"any,omitempty"`
}

type RelationAction struct {
	EmitEvent    string   `json:"emit_event,omitempty"`
	StatusReason string   `json:"status_reason,omitempty"`
	NextActor    string   `json:"next_actor,omitempty"`
	Status       string   `json:"status,omitempty"`
	Add          []string `json:"add,omitempty"`
	Remove       []string `json:"remove,omitempty"`
}

type Relation struct {
	SourceCardURL       string                `json:"source_card_url,omitempty"`
	TargetCardURL       string                `json:"target_card_url,omitempty"`
	Grouped             bool                  `json:"grouped,omitempty"`
	GroupID             string                `json:"group_id,omitempty"`
	ID                  int64                 `json:"id,omitempty"`
	CreatorID           string                `json:"creator_id,omitempty"`
	SourceID            string                `json:"source_id"`
	TargetID            string                `json:"target_id"`
	Condition           Condition             `json:"condition"`
	TargetCondition     Condition             `json:"target_condition"`
	Action              RelationAction        `json:"action"`
	Enabled             bool                  `json:"enabled"`
	Invalidation        *RelationInvalidation `json:"invalidation,omitempty"`
	InvalidatedAt       int64                 `json:"invalidated_at_ms,omitempty"`
	InvalidatedReason   string                `json:"invalidated_reason,omitempty"`
	InvalidatedCardID   string                `json:"invalidated_card_id,omitempty"`
	InvalidatedRevision int64                 `json:"invalidated_revision,omitempty"`
}

type ConditionChip struct {
	Text    string `json:"text"`
	Matched bool   `json:"matched"`
}
type RelationView struct {
	Relation
	TargetRevision int64           `json:"target_revision"`
	SourceTitle    string          `json:"source_title"`
	CreatorName    string          `json:"creator_name,omitempty"`
	SourceStatus   string          `json:"source_status"`
	TargetStatus   string          `json:"target_status"`
	TargetTitle    string          `json:"target_title"`
	SourceMatches  bool            `json:"source_matches"`
	TargetMatches  bool            `json:"target_matches"`
	SourceChips    []ConditionChip `json:"source_chips"`
	TargetChips    []ConditionChip `json:"target_chips"`
	AppliedCount   *int64          `json:"applied_count,omitempty"`
	LastOutcome    string          `json:"last_outcome,omitempty"`
	RuleText       string          `json:"rule_text"`
	When           string          `json:"when"`
}
type RelationList struct {
	Relations []RelationView `json:"relations"`
}

func (c Condition) empty() bool {
	return len(c.Queries) == 0 && c.Status == "" && len(c.All) == 0 && len(c.None) == 0 && len(c.Any) == 0
}
func (c Condition) matches(card Card) bool {
	if len(c.Queries) > 0 {
		for _, q := range c.Queries {
			p, e := compileConditionQuery(q)
			if e != nil || !p(card) {
				return false
			}
		}
		return true
	}
	if c.Status != "" && canonicalStatus(c.Status) != card.Status {
		return false
	}
	for _, t := range c.All {
		if !contains(card.Labels, t) {
			return false
		}
	}
	for _, t := range c.None {
		if contains(card.Labels, t) {
			return false
		}
	}
	if len(c.Any) > 0 {
		for _, t := range c.Any {
			if contains(card.Labels, t) {
				return true
			}
		}
		return false
	}
	return true
}
func (c Condition) chips(card Card) []ConditionChip {
	if len(c.Queries) > 0 {
		out := []ConditionChip{}
		for _, q := range c.Queries {
			p, e := compileConditionQuery(q)
			out = append(out, ConditionChip{q, e == nil && p(card)})
		}
		return out
	}
	out := []ConditionChip{}
	if c.Status != "" {
		out = append(out, ConditionChip{"Status: " + c.Status, canonicalStatus(c.Status) == card.Status})
	}
	for _, t := range c.All {
		out = append(out, ConditionChip{"Has " + t, contains(card.Labels, t)})
	}
	for _, t := range c.None {
		out = append(out, ConditionChip{"Not " + t, !contains(card.Labels, t)})
	}
	if len(c.Any) > 0 {
		match := false
		for _, t := range c.Any {
			match = match || contains(card.Labels, t)
		}
		out = append(out, ConditionChip{"Any: " + strings.Join(c.Any, ", "), match})
	}
	return out
}
func (c *Condition) validate() error {
	if len(c.Queries) > 0 {
		if c.Status != "" || len(c.All)+len(c.None)+len(c.Any) > 0 || len(c.Queries) > 122 {
			return ErrInvalid
		}
		total := 0
		for _, q := range c.Queries {
			total += len(q)
			if _, e := compileConditionQuery(q); e != nil {
				return e
			}
		}
		if total > maxRuleLength {
			return ErrInvalid
		}
		return nil
	}
	c.Status = canonicalStatus(c.Status)
	if c.Status != "" && !statusValid(c.Status) {
		return ErrInvalid
	}
	var e error
	for _, tags := range []*[]string{&c.All, &c.None, &c.Any} {
		*tags, e = tagsValid(*tags)
		if e != nil {
			return e
		}
	}
	for _, t := range c.All {
		if contains(c.None, t) {
			return ErrInvalid
		}
	}
	if len(c.Any) > 0 {
		possible := false
		for _, t := range c.Any {
			possible = possible || !contains(c.None, t)
		}
		if !possible {
			return ErrInvalid
		}
	}
	return nil
}
func (a *RelationAction) validate() error {
	a.Status = canonicalStatus(a.Status)
	if a.NextActor != "" && !nextActorValid(a.NextActor) || len(a.StatusReason) > 2000 || a.Status == "" && a.StatusReason != "" || ownerTerminalStatus(a.Status) && strings.TrimSpace(a.StatusReason) == "" {
		return ErrInvalid
	}
	if a.Status != "" && !statusValid(a.Status) {
		return ErrInvalid
	}
	var e error
	if a.Add, e = tagsValid(a.Add); e != nil {
		return e
	}
	if a.Remove, e = tagsValid(a.Remove); e != nil {
		return e
	}
	if a.EmitEvent != "" && a.EmitEvent != eventCardActionable {
		return ErrInvalid
	}
	if a.Status == "" && a.NextActor == "" && len(a.Add) == 0 && len(a.Remove) == 0 && a.EmitEvent == "" {
		return ErrInvalid
	}
	for _, t := range a.Add {
		if contains(a.Remove, t) {
			return ErrInvalid
		}
	}
	return nil
}
func relationCard(q cardQueryer, p Principal, id string) (Card, error) {
	predicate, args := scope(p)
	args = append([]any{id}, args...)
	c, e := scanCard(q.QueryRow("SELECT "+cols+" FROM cards c WHERE c.id=? AND "+predicate, args...))
	if errors.Is(e, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if e != nil {
		return c, e
	}
	e = enrichCard(q, p, &c)
	return c, e
}

const relationCols = "id,source_id,target_id,condition_json,CASE WHEN enabled=1 AND group_id IS NOT NULL THEN '{\"status\":\"blocked\"}' ELSE target_condition_json END,CASE WHEN enabled=1 AND group_id IS NOT NULL THEN (SELECT action_json FROM relation_groups WHERE relation_groups.id=card_relations.group_id) ELSE action_json END,enabled,COALESCE(creator,''),COALESCE(group_id,''),invalidation_json,COALESCE(invalidated_at,0),COALESCE(invalidated_reason,''),COALESCE(invalidated_card_id,''),COALESCE(invalidated_revision,0)"

func scanRelation(r scanner) (Relation, error) {
	var v Relation
	var c, t, a, i string
	if e := r.Scan(&v.ID, &v.SourceID, &v.TargetID, &c, &t, &a, &v.Enabled, &v.CreatorID, &v.GroupID, &i, &v.InvalidatedAt, &v.InvalidatedReason, &v.InvalidatedCardID, &v.InvalidatedRevision); e != nil {
		return v, e
	}
	v.Grouped = v.GroupID != ""
	var invalidation RelationInvalidation
	if e := json.Unmarshal([]byte(i), &invalidation); e != nil {
		return v, e
	}
	if !invalidation.empty() {
		v.Invalidation = &invalidation
	}
	for _, x := range []struct {
		raw string
		dst any
	}{{c, &v.Condition}, {t, &v.TargetCondition}, {a, &v.Action}} {
		if e := json.Unmarshal([]byte(x.raw), x.dst); e != nil {
			return v, e
		}
	}
	return v, nil
}
func readRelations(q cardQueryer, where string, args ...any) ([]Relation, error) {
	rows, e := q.Query("SELECT "+relationCols+" FROM card_relations WHERE "+where+" ORDER BY id", args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Relation{}
	for rows.Next() {
		v, e := scanRelation(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// CreateRelation is an explicit owner action. Existing eligibility does not
// replay historical events: only a future false->true transition can fire.
func (s *Store) CreateRelation(p Principal, v Relation) (Relation, error) {
	return s.createOwnerRelation(p, v.SourceID, "", v)
}

// createRelationWithReceipt is the browser mutation service, independent of
// transport. A committed request can be replayed without inserting a second
// enabled rule. The event key is bound to the contextual card and operation.
func (s *Store) createRelationWithReceipt(p Principal, cardID, eventID string, v Relation) (Relation, error) {
	if eventID == "" {
		return Relation{}, ErrInvalid
	}
	return s.createOwnerRelation(p, cardID, eventID, v)
}

func (s *Store) createOwnerRelation(p Principal, cardID, eventID string, v Relation) (Relation, error) {
	if !p.Owner {
		return Relation{}, ErrScope
	}
	if cardID != v.SourceID && cardID != v.TargetID {
		return Relation{}, ErrInvalid
	}
	// A plain legacy rule had no invalidation field in its durable receipt.
	// Canonicalize an empty optional clause before hashing to preserve retries.
	if v.Invalidation.empty() {
		v.Invalidation = nil
	}
	digest, e := mutationDigest(eventID, v)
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
	if eventID != "" {
		// A receipt is not authorization. Check both endpoints in the
		// current tenant before lookup, including on an exact retry.
		if _, e = relationCard(tx, p, v.SourceID); e != nil {
			return Relation{}, e
		}
		if _, e = relationCard(tx, p, v.TargetID); e != nil {
			return Relation{}, e
		}
		var prior Relation
		if found, err := lookupMutation(tx, p, cardID, "relation_create", eventID, digest, &prior); found || err != nil {
			return prior, err
		}
	}
	v, e = insertRelation(tx, p, v)
	if e != nil {
		return Relation{}, e
	}
	if e = recordMutation(tx, p, cardID, "relation_create", eventID, digest, v); e != nil {
		return Relation{}, e
	}
	return v, tx.Commit()
}

// Replace a rule atomically, retaining the old rule and its audit history.
// A new rule still waits for a future transition and cannot replay old state.
func (s *Store) ReplaceRelation(p Principal, id int64, cardID, text string, revision ...int64) (Relation, error) {
	if !p.Owner {
		return Relation{}, ErrScope
	}
	var invalidation RelationInvalidation
	c, t, a, e := parseRuleDSL(text, &invalidation)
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
	previous, e := scanRelation(tx.QueryRow("SELECT "+relationCols+" FROM card_relations WHERE id=? AND enabled=1 AND (source_id=? OR target_id=?)", id, cardID, cardID))
	if errors.Is(e, sql.ErrNoRows) {
		return Relation{}, ErrNotFound
	}
	if e != nil {
		return Relation{}, e
	}
	if previous.GroupID != "" {
		if !invalidation.empty() {
			return Relation{}, fmt.Errorf("%w: individual prerequisite group members cannot invalidate", ErrInvalid)
		}
		return s.replaceGroupMember(tx, p, previous, c, t, a, revision)
	}
	if _, e = tx.Exec("UPDATE card_relations SET enabled=0 WHERE id=?", id); e != nil {
		return Relation{}, e
	}
	v, e := insertRelation(tx, p, Relation{SourceID: previous.SourceID, TargetID: previous.TargetID, Condition: c, TargetCondition: t, Action: a, Invalidation: &invalidation})
	if e != nil {
		return Relation{}, e
	}
	return v, tx.Commit()
}

func insertRelation(tx *sql.Tx, p Principal, v Relation) (Relation, error) {
	if v.SourceID == "" || v.TargetID == "" || v.SourceID == v.TargetID || v.Condition.empty() {
		return Relation{}, ErrInvalid
	}
	if e := v.Condition.validate(); e != nil {
		return Relation{}, e
	}
	if e := v.TargetCondition.validate(); e != nil {
		return Relation{}, e
	}
	if e := v.Invalidation.validate(v.Condition, v.TargetCondition); e != nil {
		return Relation{}, e
	}
	if v.Invalidation.empty() {
		v.Invalidation = nil
	}
	if v.GroupID != "" && v.Invalidation != nil {
		return Relation{}, ErrInvalid
	}
	if e := v.Action.validate(); e != nil {
		return Relation{}, e
	}
	if !p.Owner && ownerStatus(v.Action.Status) {
		return Relation{}, ErrScope
	}
	if v.Action.NextActor != "" {
		target, e := relationCard(tx, p, v.TargetID)
		if e != nil {
			return Relation{}, e
		}
		if e = validateNextActor(tx, p, target, v.Action.NextActor); e != nil {
			return Relation{}, e
		}
	}
	var e error
	if e = checkRelationGrant(tx, p, v.SourceID, v.TargetID); e != nil {
		return Relation{}, e
	}
	if _, e = relationCard(tx, p, v.SourceID); e != nil {
		return Relation{}, e
	}
	_, e = relationCard(tx, p, v.TargetID)
	if e != nil {
		return Relation{}, e
	}
	var n int
	if e = tx.QueryRow("SELECT count(*) FROM card_relations WHERE enabled=1").Scan(&n); e != nil {
		return Relation{}, e
	}
	if n >= 128 {
		return Relation{}, fmt.Errorf("%w: active relation limit reached", ErrInvalid)
	}
	var cycle bool
	if e = tx.QueryRow("WITH RECURSIVE reachable(id) AS (SELECT target_id FROM card_relations WHERE enabled=1 AND source_id=? UNION SELECT r.target_id FROM card_relations r JOIN reachable x ON r.source_id=x.id WHERE r.enabled=1) SELECT EXISTS(SELECT 1 FROM reachable WHERE id=?)", v.TargetID, v.SourceID).Scan(&cycle); e != nil {
		return Relation{}, e
	}
	if cycle {
		return Relation{}, fmt.Errorf("%w: a relation cycle is not allowed", ErrConflict)
	}
	c, _ := json.Marshal(v.Condition)
	t, _ := json.Marshal(v.TargetCondition)
	a, _ := json.Marshal(v.Action)
	invalidation := "{}"
	if v.Invalidation != nil {
		b, _ := json.Marshal(v.Invalidation)
		invalidation = string(b)
	}
	v.CreatorID = ""
	if !p.Owner {
		v.CreatorID = p.ID
	}
	res, e := tx.Exec("INSERT INTO card_relations(source_id,target_id,condition_json,target_condition_json,action_json,creator,invalidation_json) VALUES(?,?,?,?,?,NULLIF(?,''),?)", v.SourceID, v.TargetID, string(c), string(t), string(a), v.CreatorID, invalidation)
	if e != nil {
		return Relation{}, e
	}
	v.ID, e = res.LastInsertId()
	if e != nil {
		return Relation{}, e
	}
	v.Enabled = true
	return v, nil
}
func (s *Store) DisableRelation(p Principal, id int64, cardID string, revision ...int64) error {
	if !p.Owner {
		return ErrScope
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	r, e := scanRelation(tx.QueryRow("SELECT "+relationCols+" FROM card_relations WHERE id=? AND (source_id=? OR target_id=?)", id, cardID, cardID))
	if errors.Is(e, sql.ErrNoRows) {
		return ErrNotFound
	}
	if e != nil {
		return e
	}
	if r.GroupID != "" {
		if e = s.disableGroupMember(tx, p, r, revision); e != nil {
			return e
		}
	} else if _, e = tx.Exec("UPDATE card_relations SET enabled=0 WHERE id=?", id); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) ListRelations(p Principal, cardID string) (RelationList, error) {
	out := RelationList{Relations: []RelationView{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e := relationCard(s.db, p, cardID); e != nil {
		return out, e
	}
	rules, e := readRelations(s.db, "(source_id=? OR target_id=?)", cardID, cardID)
	if e != nil {
		return out, e
	}
	var visibleGroups []PrerequisiteGroup
	if !p.Owner {
		visibleGroups, e = prerequisiteGroups(s.db, p, cardID)
		if e != nil {
			return out, e
		}
	}
	for _, r := range rules {
		source, e := relationCard(s.db, p, r.SourceID)
		if errors.Is(e, ErrNotFound) {
			continue
		}
		if e != nil {
			return out, e
		}
		target, e := relationCard(s.db, p, r.TargetID)
		if errors.Is(e, ErrNotFound) {
			continue
		}
		if e != nil {
			return out, e
		}
		if !p.Owner && !r.Enabled && (r.CreatorID != p.ID || r.InvalidatedAt == 0) {
			continue
		}
		v := RelationView{Relation: r, TargetRevision: target.Revision, SourceTitle: source.Title, TargetTitle: target.Title, SourceStatus: source.Status, TargetStatus: target.Status, SourceMatches: r.Condition.matches(source), TargetMatches: r.TargetCondition.matches(target), SourceChips: r.Condition.chips(source), TargetChips: r.TargetCondition.chips(target), RuleText: formatRuleDSL(r.Condition, r.TargetCondition, r.Action, r.Invalidation), When: "Source.BecomesMatching()"}
		if !p.Owner && r.GroupID != "" {
			if !slices.ContainsFunc(visibleGroups, func(g PrerequisiteGroup) bool { return g.ID == r.GroupID }) {
				v.GroupID = ""
			}
		}
		if !p.Owner && r.CreatorID != p.ID {
			v.ID = 0
			v.CreatorID = ""
		}
		if p.Owner {
			if r.CreatorID != "" {
				if e = s.db.QueryRow("SELECT name FROM agents WHERE id=?", r.CreatorID).Scan(&v.CreatorName); e != nil {
					return out, e
				}
			}
		}
		// A creator who still sees both endpoints can inspect its own rule's
		// outcome without exposing other creators' audit records to peers.
		if p.Owner || r.CreatorID == p.ID {
			if r.GroupID == "" {
				count, err := relationAppliedCount(s.db, r.ID)
				if err != nil {
					return out, err
				}
				v.AppliedCount = &count
			}
			e = s.db.QueryRow("SELECT outcome FROM relation_runs WHERE rule_id=? ORDER BY source_revision DESC LIMIT 1", r.ID).Scan(&v.LastOutcome)
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				return out, e
			}
		}
		out.Relations = append(out.Relations, v)
	}
	return out, nil
}
func actionLabels(c Card, a RelationAction) ([]string, error) {
	labels := slices.Clone(c.Labels)
	labels = slices.DeleteFunc(labels, func(t string) bool { return contains(a.Remove, t) })
	labels = append(labels, a.Add...)
	slices.Sort(labels)
	labels = slices.Compact(labels)
	return tagsValid(labels)
}

type cardTransition struct{ before, after Card }

// Only committed changed actions count. Within the initiating transaction
// the newly inserted run is visible, and rollback removes that run as well.
func relationAppliedCount(q cardQueryer, id int64) (int64, error) {
	var count int64
	e := q.QueryRow("SELECT count(*) FROM relation_runs WHERE rule_id=? AND outcome='applied'", id).Scan(&count)
	return count, e
}

// applyRelations runs in the initiating card update transaction. Each actual
// false-to-true transition is considered once per rule/source revision. A
// status guard protects a target that was moved manually. No private posts,
// network calls or new privileges enter the predicate.
func (s *Store) applyRelations(tx *sql.Tx, p Principal, before, after Card) error {
	attempts := 0
	var visit func(cardTransition, []Principal) error
	visit = func(event cardTransition, restrictions []Principal) error {
		if e := s.invalidateWebhooksOnTransition(tx, event, restrictions); e != nil {
			return e
		}
		if e := s.invalidateOnTransition(tx, event, restrictions); e != nil {
			return e
		}
		rules, e := readRelations(tx, "source_id=? AND enabled=1 AND EXISTS(SELECT 1 FROM rule_triggers WHERE relation_id=card_relations.id AND kind='source_becomes_matching')", event.after.ID)
		if e != nil {
			return e
		}
		for _, r := range rules {
			// A preceding cascade may have invalidated a rule from this snapshot.
			if r.Invalidation != nil {
				var active bool
				if e = tx.QueryRow("SELECT enabled FROM card_relations WHERE id=?", r.ID).Scan(&active); e != nil {
					return e
				}
				if !active {
					continue
				}
			}
			if r.Condition.matches(event.before) == r.Condition.matches(event.after) || r.GroupID == "" && !r.Condition.matches(event.after) {
				continue
			}
			attempts++
			if attempts > 256 {
				return fmt.Errorf("%w: relation cascade limit reached", ErrConflict)
			}
			target, e := relationCard(tx, owner, r.TargetID)
			if e != nil {
				return e
			}
			outcome := "target_condition_not_met"
			var cascade *cardTransition
			// A rule creator and every agent earlier in the cascade constrain
			// later actions. An owner-triggered transition cannot launder the
			// creator's scope into an owner-authored downstream rule.
			nextRestrictions := slices.Clone(restrictions)
			if r.CreatorID != "" {
				nextRestrictions = append(nextRestrictions, Principal{ID: r.CreatorID})
			}
			for _, actor := range nextRestrictions {
				e = checkRelationGrant(tx, actor, r.SourceID, r.TargetID)
				if errors.Is(e, ErrNotFound) || errors.Is(e, ErrScope) {
					outcome = "scope_denied"
					break
				}
				if e != nil {
					return e
				}
			}
			if outcome != "scope_denied" && r.GroupID != "" {
				next, changed, result, e := s.evaluateGroup(tx, p, r, target, nextRestrictions)
				if e != nil {
					return e
				}
				outcome = result
				if changed {
					cascade = &cardTransition{target, next}
					target = next
				}
			} else if outcome != "scope_denied" && r.TargetCondition.matches(target) {
				next, changed, e := s.applyWorkflowAction(tx, target, r.Action, workflowStatusAuthority{Actor: p, Source: "rule", OwnerAuthorized: r.CreatorID == "", TimerEditorID: r.CreatorID, Restrictions: nextRestrictions})
				if errors.Is(e, ErrWorkflowTransition) || errors.Is(e, ErrScope) {
					outcome = "status_transition_denied"
				} else if errors.Is(e, ErrOpenActions) {
					outcome = "open_actions"
				} else if errors.Is(e, ErrInvalid) {
					outcome = "invalid_target_labels"
				} else if e != nil {
					return e
				} else if changed {
					cascade = &cardTransition{target, next}
					target = next
					outcome = "applied"
				} else {
					outcome = "unchanged"
				}
			}
			if _, e = tx.Exec("INSERT INTO relation_runs(rule_id,source_revision,target_revision,outcome,created) VALUES(?,?,?,?,?)", r.ID, event.after.Revision, target.Revision, outcome, s.stamp()); e != nil {
				return e
			}
			if outcome == "applied" && r.Invalidation != nil {
				reason := ""
				if r.Invalidation.AfterApplied {
					reason = "after_applied"
				} else if r.Invalidation.AppliedLimit > 0 {
					count, err := relationAppliedCount(tx, r.ID)
					if err != nil {
						return err
					}
					if count >= r.Invalidation.AppliedLimit {
						reason = "applied_count_reached"
					}
				}
				if reason != "" {
					if e = s.invalidateRelation(tx, r, target, reason); e != nil {
						return e
					}
				}
			}
			if cascade != nil {
				if e = visit(*cascade, nextRestrictions); e != nil {
					return e
				}
			}
		}
		return nil
	}
	return visit(cardTransition{before, after}, []Principal{p})
}

// applyWorkflowAction is the common transactional status/label mutation for
// linked-card and explicitly verified external-resource rules. Access tags,
// deferral and unrelated metadata are never written by this action.
func (s *Store) applyWorkflowAction(tx *sql.Tx, target Card, action RelationAction, auth workflowStatusAuthority) (Card, bool, error) {
	labels, e := actionLabels(target, action)
	if e != nil {
		return target, false, e
	}
	next := target
	action.Status = canonicalStatus(action.Status)
	if action.Status != "" {
		if e = validateWorkflowStatus(target.Status, action.Status, action.StatusReason, auth); e != nil {
			return target, false, e
		}
		if action.Status == "done" && target.Status != "done" {
			_, n, _, skipped, e := countComments(tx, target.ID)
			if e != nil {
				return target, false, e
			}
			if n > 0 || skipped > 0 {
				return target, false, ErrOpenActions
			}
		}
		next.Status = action.Status
	}
	if action.NextActor != "" {
		editor := auth.Actor
		if auth.Source == "rule" {
			if auth.OwnerAuthorized {
				editor = owner
			} else if auth.TimerEditorID != "" {
				editor = Principal{ID: auth.TimerEditorID}
			}
		}
		if auth.Source == "schedule" {
			if e = validateTimerReturnActor(tx, editor, target, action.NextActor); e != nil {
				return target, false, e
			}
		} else if auth.Source != "comment" {
			if e = validateNextActor(tx, editor, target, action.NextActor); e != nil {
				return target, false, e
			}
		}
		next.NextActor = action.NextActor
	}
	if terminalStatus(next.Status) {
		if action.NextActor != "" && action.NextActor != NextNone {
			return target, false, ErrInvalid
		}
		next.NextActor = NextNone
	} else if terminalStatus(target.Status) && action.NextActor == "" {
		next.NextActor = NextOwner
	}
	prospective := next
	prospective.Labels = labels
	if e = s.validateWaitingReason(tx, target, prospective, action.StatusReason, auth); e != nil {
		return target, false, e
	}
	labelsChanged := !slices.Equal(labels, target.Labels)
	if next.Status == target.Status && next.NextActor == target.NextActor && !labelsChanged {
		if action.EmitEvent == "" {
			return target, false, nil
		}
		agent, _, _, err := eligibleWakeAgent(tx, target.ID)
		if err != nil {
			return target, false, err
		}
		if agent == "" {
			return target, false, nil
		}
	}
	next.Revision++
	next.Updated = s.stamp()
	res, e := tx.Exec("UPDATE cards SET status=?,next_actor=?,updated=?,revision=revision+1 WHERE id=? AND revision=?", next.Status, next.NextActor, next.Updated, next.ID, target.Revision)
	if e != nil {
		return target, false, e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return target, false, e
	}
	if n != 1 {
		return target, false, ErrConflict
	}
	if labelsChanged {
		if _, e = tx.Exec("DELETE FROM card_labels WHERE card_id=?", next.ID); e != nil {
			return target, false, e
		}
		for _, l := range labels {
			if _, e = tx.Exec("INSERT INTO card_labels VALUES(?,?)", next.ID, l); e != nil {
				return target, false, e
			}
		}
	}
	if labelsChanged {
		if e = recordCardMetadata(tx, auth.Actor, next.ID, next.Revision, 0, next.Updated, auth.Source, nil, nil, target.Labels, labels); e != nil {
			return target, false, e
		}
	}
	if e = recordStatusTransition(tx, target, next, action.StatusReason, auth, s.stamp()); e != nil {
		return target, false, e
	}
	if e = recordChange(tx, next.ID, "card_updated", 0, "", ""); e != nil {
		return target, false, e
	}
	if _, e = emitContextualEvent(tx, next, action.EmitEvent); e != nil {
		return target, false, e
	}
	if e = enrichCard(tx, owner, &next); e != nil {
		return target, false, e
	}
	return next, true, nil
}
