package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// RelationInvalidation is an optional terminal policy, not another action.
// Each explicit clause is an alternative; Boolean operators within a query
// retain their usual meaning. No historical state is replayed on creation.
type RelationInvalidation struct {
	AfterApplied     bool     `json:"after_applied,omitempty"`
	SourceLosesGuard bool     `json:"source_loses_guard,omitempty"`
	TargetLosesGuard bool     `json:"target_loses_guard,omitempty"`
	SourceWhen       []string `json:"source_when,omitempty"`
	TargetWhen       []string `json:"target_when,omitempty"`
}

func (v *RelationInvalidation) empty() bool {
	return v == nil || !v.AfterApplied && !v.SourceLosesGuard && !v.TargetLosesGuard && len(v.SourceWhen)+len(v.TargetWhen) == 0
}
func (v *RelationInvalidation) validate(source, target Condition) error {
	if v.empty() {
		return nil
	}
	if v.SourceLosesGuard && source.empty() || v.TargetLosesGuard && target.empty() {
		return fmt.Errorf("%w: guard-loss invalidation needs a nonempty endpoint condition", ErrInvalid)
	}
	if len(v.SourceWhen)+len(v.TargetWhen) > 122 {
		return ErrInvalid
	}
	total := 0
	for _, group := range [][]string{v.SourceWhen, v.TargetWhen} {
		for _, q := range group {
			total += len(q)
			if _, e := compileConditionQuery(q); e != nil {
				return e
			}
		}
	}
	if total > maxRuleLength {
		return ErrInvalid
	}
	return nil
}
func (v *RelationInvalidation) parseBullet(b string) error {
	switch strings.ToLower(b) {
	case "afterapplied()":
		if v.AfterApplied {
			return ErrInvalid
		}
		v.AfterApplied = true
		return nil
	case "source.nolongermatches()":
		if v.SourceLosesGuard {
			return ErrInvalid
		}
		v.SourceLosesGuard = true
		return nil
	case "target.nolongermatches()":
		if v.TargetLosesGuard {
			return ErrInvalid
		}
		v.TargetLosesGuard = true
		return nil
	}
	endpoint, q, ok := strings.Cut(b, ":")
	if !ok {
		return ErrInvalid
	}
	q = strings.TrimSpace(q)
	if _, e := compileConditionQuery(q); e != nil {
		return e
	}
	switch strings.ToLower(strings.TrimSpace(endpoint)) {
	case "source":
		v.SourceWhen = append(v.SourceWhen, q)
	case "target":
		v.TargetWhen = append(v.TargetWhen, q)
	default:
		return ErrInvalid
	}
	return nil
}
func (v *RelationInvalidation) bullets() []string {
	if v.empty() {
		return nil
	}
	var out []string
	if v.AfterApplied {
		out = append(out, "AfterApplied()")
	}
	if v.SourceLosesGuard {
		out = append(out, "Source.NoLongerMatches()")
	}
	if v.TargetLosesGuard {
		out = append(out, "Target.NoLongerMatches()")
	}
	for _, q := range v.SourceWhen {
		out = append(out, "Source: "+q)
	}
	for _, q := range v.TargetWhen {
		out = append(out, "Target: "+q)
	}
	return out
}
func (v *RelationInvalidation) Summary() string {
	if v.empty() {
		return "Never automatically"
	}
	var out []string
	if v.AfterApplied {
		out = append(out, "After successful action")
	}
	if v.SourceLosesGuard {
		out = append(out, "Source condition no longer met")
	}
	if v.TargetLosesGuard {
		out = append(out, "Target condition no longer met")
	}
	for _, q := range v.SourceWhen {
		out = append(out, "Source newly matches "+q)
	}
	for _, q := range v.TargetWhen {
		out = append(out, "Target newly matches "+q)
	}
	return strings.Join(out, " or ")
}
func invalidationTransition(r Relation, event cardTransition) string {
	v := r.Invalidation
	if v.empty() {
		return ""
	}
	var loss bool
	var guard Condition
	var queries []string
	var endpoint string
	switch event.after.ID {
	case r.SourceID:
		loss, guard, queries, endpoint = v.SourceLosesGuard, r.Condition, v.SourceWhen, "source"
	case r.TargetID:
		loss, guard, queries, endpoint = v.TargetLosesGuard, r.TargetCondition, v.TargetWhen, "target"
	default:
		return ""
	}
	if loss && guard.matches(event.before) && !guard.matches(event.after) {
		return endpoint + "_condition_lost"
	}
	for _, q := range queries {
		pred, e := compileConditionQuery(q)
		if e == nil && !pred(event.before) && pred(event.after) {
			return endpoint + "_invalidation_condition_met"
		}
	}
	return ""
}
func (r Relation) InvalidationReasonLabel() string {
	switch r.InvalidatedReason {
	case "after_applied":
		return "Successful action applied"
	case "source_condition_lost":
		return "Source condition no longer met"
	case "target_condition_lost":
		return "Target condition no longer met"
	case "source_invalidation_condition_met":
		return "Source invalidation condition newly met"
	case "target_invalidation_condition_met":
		return "Target invalidation condition newly met"
	}
	return r.InvalidatedReason
}
func (s *Store) invalidateRelation(tx *sql.Tx, r Relation, event Card, reason string) error {
	result, e := tx.Exec("UPDATE card_relations SET enabled=0,invalidated_at=?,invalidated_reason=?,invalidated_card_id=?,invalidated_revision=? WHERE id=? AND enabled=1 AND group_id IS NULL", s.stamp(), reason, event.ID, event.Revision, r.ID)
	if e != nil {
		return e
	}
	n, e := result.RowsAffected()
	if e != nil {
		return e
	}
	if n == 0 {
		return nil
	}
	// Both endpoints can refresh; existing scoped change queries require current
	// access to related cards and do not expose a hidden endpoint.
	if e = recordChange(tx, r.SourceID, "card_updated", 0, "", r.TargetID); e != nil {
		return e
	}
	return recordChange(tx, r.TargetID, "card_updated", 0, "", r.SourceID)
}
func (s *Store) invalidateOnTransition(tx *sql.Tx, event cardTransition, restrictions []Principal) error {
	rules, e := readRelations(tx, "enabled=1 AND group_id IS NULL AND invalidation_json<>'{}' AND (source_id=? OR target_id=?)", event.after.ID, event.after.ID)
	if e != nil {
		return e
	}
	for _, r := range rules {
		reason := invalidationTransition(r, event)
		if reason == "" {
			continue
		}
		allowed := true
		for _, actor := range restrictions {
			e = checkRelationGrant(tx, actor, r.SourceID, r.TargetID)
			if errors.Is(e, ErrNotFound) || errors.Is(e, ErrScope) {
				allowed = false
				break
			}
			if e != nil {
				return e
			}
		}
		if allowed && r.CreatorID != "" {
			e = checkRelationGrant(tx, Principal{ID: r.CreatorID}, r.SourceID, r.TargetID)
			if errors.Is(e, ErrNotFound) || errors.Is(e, ErrScope) {
				allowed = false
			} else if e != nil {
				return e
			}
		}
		if allowed {
			if e = s.invalidateRelation(tx, r, event.after, reason); e != nil {
				return e
			}
		}
	}
	return nil
}
