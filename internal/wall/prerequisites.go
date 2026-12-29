package wall

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/arran4/wall/internal/db/sqlc"
)

type PrerequisiteSource struct {
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expected_revision"`
	AcceptSkipped    bool   `json:"accept_skipped,omitempty"`
}

// PrerequisiteDeclaration is a write representation of canonical relationship
// edges. Omission preserves existing rules; replace and clear select one group.
type PrerequisiteDeclaration struct {
	Operation string               `json:"operation"`
	GroupID   string               `json:"group_id,omitempty"`
	All       []PrerequisiteSource `json:"all,omitempty"`
	OnSuccess RelationAction       `json:"on_success,omitempty"`
}

type PrerequisiteMember struct {
	Relation
	Title         string `json:"title"`
	Status        string `json:"status"`
	Revision      int64  `json:"revision"`
	LastOutcome   string `json:"last_outcome,omitempty"`
	Satisfied     bool   `json:"satisfied"`
	AcceptSkipped bool   `json:"accept_skipped,omitempty"`
}
type PrerequisiteGroup struct {
	ID             string               `json:"id"`
	TargetTitle    string               `json:"target_title"`
	TargetID       string               `json:"target_id"`
	TargetURL      string               `json:"target_url,omitempty"`
	TargetRevision int64                `json:"target_revision"`
	OnSuccess      RelationAction       `json:"on_success"`
	Members        []PrerequisiteMember `json:"members"`
	Satisfied      int                  `json:"satisfied"`
	Customized     bool                 `json:"customized"`
	Released       bool                 `json:"released"`
	Overridden     bool                 `json:"overridden"`
	ReviewRequired bool                 `json:"review_required"`
}

func prerequisiteCondition(skipped bool) Condition {
	if skipped {
		return Condition{Queries: []string{`Status("done") OR Status("skipped")`}}
	}
	return Condition{Status: "done"}
}
func groupActor(g sqlc.RelationGroup) Principal {
	if !g.Creator.Valid {
		return owner
	}
	return Principal{ID: g.Creator.String}
}
func groupMemberEdges(q cardQueryer, id string) ([]Relation, error) {
	return readRelations(q, "group_id=? AND enabled=1", id)
}
func checkGroupGrant(q cardQueryer, p Principal, g sqlc.RelationGroup, edges []Relation) error {
	for _, edge := range edges {
		if e := checkRelationGrant(q, p, edge.SourceID, g.TargetID); e != nil {
			return e
		}
	}
	return nil
}
func groupAction(g sqlc.RelationGroup) (RelationAction, error) {
	var a RelationAction
	e := json.Unmarshal([]byte(g.ActionJson), &a)
	return a, e
}
func archiveGroupEdges(tx *sql.Tx, id string) error {
	// Freeze prior shared action on disabled member rows for historical inspection.
	_, e := tx.Exec("UPDATE card_relations SET enabled=0, action_json=(SELECT action_json FROM relation_groups WHERE id=?), target_condition_json=? WHERE group_id=? AND enabled=1", id, `{"status":"blocked"}`, id)
	return e
}
func (s *Store) bumpGroupTarget(tx *sql.Tx, c Card) (Card, error) {
	res, e := tx.Exec("UPDATE cards SET revision=revision+1,updated=? WHERE id=? AND revision=?", s.stamp(), c.ID, c.Revision)
	if e != nil {
		return c, e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return c, e
	}
	if n != 1 {
		return c, ErrConflict
	}
	if e = recordChange(tx, c.ID, "card_updated", 0, "", ""); e != nil {
		return c, e
	}
	c.Revision++
	c.Updated = s.stamp()
	return c, nil
}

func (s *Store) groupSatisfied(q cardQueryer, g sqlc.RelationGroup, edges []Relation, restrictions []Principal) (bool, error) {
	if len(edges) == 0 {
		return false, nil
	}
	for _, p := range append(slices.Clone(restrictions), groupActor(g)) {
		if e := checkGroupGrant(q, p, g, edges); e != nil {
			return false, e
		}
	}
	met := true
	for _, edge := range edges {
		c, e := relationCard(q, owner, edge.SourceID)
		if e != nil {
			return false, e
		}
		met = met && edge.Condition.matches(c)
	}
	return met, nil
}

// compilePrerequisites is called inside the same transaction as card and batch
// writes, using only the settled card's current scope and assignment.
func (s *Store) compilePrerequisites(tx *sql.Tx, p Principal, c Card, d *PrerequisiteDeclaration) (Card, error) {
	if d == nil {
		return c, nil
	}
	q := sqlc.New(tx)
	ctx := context.Background()
	var id string
	e := tx.QueryRow("SELECT id FROM relation_groups WHERE target_id=? AND active=1", c.ID).Scan(&id)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return c, e
	}
	switch d.Operation {
	case "create":
		if id != "" || d.GroupID != "" {
			return c, ErrConflict
		}
		id, e = randomID(16)
		if e != nil {
			return c, e
		}
	case "replace", "clear":
		if id == "" || id != d.GroupID {
			return c, ErrConflict
		}
		g, e := q.GetRelationGroup(ctx, id)
		if e != nil {
			return c, e
		}
		if !p.Owner && g.Creator.String != p.ID {
			return c, ErrScope
		}
		edges, e := groupMemberEdges(tx, id)
		if e != nil {
			return c, e
		}
		if e = checkGroupGrant(tx, p, g, edges); e != nil {
			return c, e
		}
		if e = archiveGroupEdges(tx, id); e != nil {
			return c, e
		}
		if d.Operation == "clear" {
			if len(d.All) > 0 || d.OnSuccess.Status != "" || d.OnSuccess.NextActor != "" || len(d.OnSuccess.Add)+len(d.OnSuccess.Remove) > 0 || d.OnSuccess.StatusReason != "" {
				return c, ErrInvalid
			}
			if e = q.ClearRelationGroup(ctx, id); e != nil {
				return c, e
			}
			return s.bumpGroupTarget(tx, c)
		}
	default:
		return c, ErrInvalid
	}
	if c.Status == "scheduled" || c.Status == "hold" || terminalStatus(c.Status) {
		return c, ErrWorkflowTransition
	}
	if len(d.All) < 1 || len(d.All) > 128 || d.OnSuccess.Status != "inbox" || (d.OnSuccess.NextActor != NextOwner && d.OnSuccess.NextActor != NextAssignedAgent) {
		return c, ErrInvalid
	}
	if e = d.OnSuccess.validate(); e != nil {
		return c, e
	}
	if e = validateNextActor(tx, p, c, d.OnSuccess.NextActor); e != nil {
		return c, e
	}
	actionJSON, e := json.Marshal(d.OnSuccess)
	if e != nil {
		return c, e
	}
	if d.Operation == "create" {
		if e = q.CreateRelationGroup(ctx, sqlc.CreateRelationGroupParams{ID: id, TargetID: c.ID, Creator: sql.NullString{String: p.ID, Valid: !p.Owner}, ActionJson: string(actionJSON)}); e != nil {
			return c, e
		}
	} else {
		// Replacing an agent-authored group as owner does not silently transfer
		// authority: its original creator must remain authorized on all endpoints.
		if e = q.ResetRelationGroup(ctx, sqlc.ResetRelationGroupParams{ID: id, ActionJson: string(actionJSON)}); e != nil {
			return c, e
		}
	}
	g, e := q.GetRelationGroup(ctx, id)
	if e != nil {
		return c, e
	}
	seen := map[string]bool{}
	for _, src := range d.All {
		if src.ID == c.ID || seen[src.ID] || src.ExpectedRevision < 1 {
			return c, ErrInvalid
		}
		seen[src.ID] = true
		if e = checkRelationGrant(tx, p, src.ID, c.ID); e != nil {
			return c, e
		}
		sc, e := relationCard(tx, p, src.ID)
		if e != nil {
			return c, e
		}
		if sc.Revision != src.ExpectedRevision {
			return c, ErrConflict
		}
		r, e := insertRelation(tx, groupActor(g), Relation{SourceID: src.ID, TargetID: c.ID, Condition: prerequisiteCondition(src.AcceptSkipped), TargetCondition: Condition{Status: "blocked"}, Action: d.OnSuccess})
		if e != nil {
			return c, e
		}
		// Member stores its own condition only. The shared action is projected
		// from the group on reads; disabled members retain a historical snapshot.
		if _, e = tx.Exec("UPDATE card_relations SET group_id=?, action_json='{}', target_condition_json='{}' WHERE id=?", id, r.ID); e != nil {
			return c, e
		}
	}
	edges, e := groupMemberEdges(tx, id)
	if e != nil {
		return c, e
	}
	satisfied, e := s.groupSatisfied(tx, g, edges, []Principal{p})
	if e != nil {
		return c, e
	}
	action := RelationAction{Status: "blocked", NextActor: d.OnSuccess.NextActor}
	if satisfied {
		action = d.OnSuccess
	}
	next, changed, e := s.applyWorkflowAction(tx, c, action, workflowStatusAuthority{Actor: p, Source: "rule", OwnerAuthorized: !g.Creator.Valid, TimerEditorID: g.Creator.String, ManagedGroupID: id})
	if e != nil {
		return c, e
	}
	if !changed {
		next, e = s.bumpGroupTarget(tx, c)
		if e != nil {
			return c, e
		}
	}
	if satisfied {
		if e = q.ReleaseRelationGroup(ctx, sqlc.ReleaseRelationGroupParams{ID: id, ReleasedRevision: sql.NullInt64{Int64: next.Revision, Valid: true}}); e != nil {
			return c, e
		}
	}
	if changed {
		if e = s.applyRelations(tx, p, c, next); e != nil {
			return c, e
		}
	}
	return relationCard(tx, p, next.ID)
}

func (s *Store) evaluateGroup(tx *sql.Tx, p Principal, r Relation, target Card, restrictions []Principal) (Card, bool, string, error) {
	q := sqlc.New(tx)
	ctx := context.Background()
	g, e := q.GetRelationGroup(ctx, r.GroupID)
	if e != nil {
		return target, false, "", e
	}
	if g.Active == 0 || g.OverriddenRevision.Valid {
		return target, false, "group_overridden", nil
	}
	edges, e := groupMemberEdges(tx, g.ID)
	if e != nil {
		return target, false, "", e
	}
	satisfied, e := s.groupSatisfied(tx, g, edges, restrictions)
	if errors.Is(e, ErrNotFound) || errors.Is(e, ErrScope) {
		return target, false, "scope_denied", nil
	}
	if e != nil {
		return target, false, "", e
	}
	if g.ReleasedRevision.Valid {
		if !satisfied {
			return target, false, "prerequisite_reopened", nil
		}
		return target, false, "group_already_released", nil
	}
	if !satisfied {
		return target, false, "group_waiting", nil
	}
	if target.Status != "blocked" {
		return target, false, "target_condition_not_met", nil
	}
	action, e := groupAction(g)
	if e != nil {
		return target, false, "", e
	}
	next, changed, e := s.applyWorkflowAction(tx, target, action, workflowStatusAuthority{Actor: p, Source: "rule", OwnerAuthorized: !g.Creator.Valid, TimerEditorID: g.Creator.String, ManagedGroupID: g.ID})
	if errors.Is(e, ErrScope) || errors.Is(e, ErrWorkflowTransition) || errors.Is(e, ErrConflict) {
		return target, false, "status_transition_denied", nil
	}
	if errors.Is(e, ErrInvalid) {
		return target, false, "invalid_target_action", nil
	}
	if errors.Is(e, ErrOpenActions) {
		return target, false, "open_actions", nil
	}
	if e != nil {
		return target, false, "", e
	}
	if e = q.ReleaseRelationGroup(ctx, sqlc.ReleaseRelationGroupParams{ID: g.ID, ReleasedRevision: sql.NullInt64{Int64: next.Revision, Valid: true}}); e != nil {
		return target, false, "", e
	}
	return next, changed, "applied", nil
}

func prerequisiteGroups(q cardQueryer, p Principal, id string) ([]PrerequisiteGroup, error) {
	rows, e := q.Query("SELECT DISTINCT g.id FROM relation_groups g JOIN card_relations r ON r.group_id=g.id WHERE g.active=1 AND r.enabled=1 AND (g.target_id=? OR r.source_id=?) ORDER BY g.id", id, id)
	if e != nil {
		return nil, e
	}
	ids := []string{}
	for rows.Next() {
		var v string
		if e = rows.Scan(&v); e != nil {
			rows.Close()
			return nil, e
		}
		ids = append(ids, v)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	out := []PrerequisiteGroup{}
	for _, gid := range ids {
		g, e := sqlc.New(q).GetRelationGroup(context.Background(), gid)
		if e != nil {
			return nil, e
		}
		edges, e := groupMemberEdges(q, gid)
		if e != nil {
			return nil, e
		}
		target, e := relationCard(q, p, g.TargetID)
		if errors.Is(e, ErrNotFound) {
			continue
		}
		if e != nil {
			return nil, e
		}
		action, e := groupAction(g)
		if e != nil {
			return nil, e
		}
		view := PrerequisiteGroup{ID: g.ID, TargetID: g.TargetID, TargetTitle: target.Title, TargetRevision: target.Revision, OnSuccess: action, Members: []PrerequisiteMember{}, Released: g.ReleasedRevision.Valid, Overridden: g.OverriddenRevision.Valid}
		visible := true
		for _, edge := range edges {
			src, e := relationCard(q, p, edge.SourceID)
			if errors.Is(e, ErrNotFound) {
				visible = false
				break
			}
			if e != nil {
				return nil, e
			}
			if !p.Owner && edge.CreatorID != p.ID {
				edge.ID = 0
				edge.CreatorID = ""
			}
			m := PrerequisiteMember{Relation: edge, Title: src.Title, Status: src.Status, Revision: src.Revision, Satisfied: edge.Condition.matches(src)}
			if p.Owner || edge.CreatorID == p.ID {
				e = q.QueryRow("SELECT outcome FROM relation_runs WHERE rule_id=? ORDER BY source_revision DESC LIMIT 1", edge.ID).Scan(&m.LastOutcome)
				if e != nil && !errors.Is(e, sql.ErrNoRows) {
					return nil, e
				}
			}

			normalized := edge.Condition.expressions()
			done := prerequisiteCondition(false).expressions()
			skipped := prerequisiteCondition(true).expressions()
			m.AcceptSkipped = slices.Equal(normalized, skipped)
			if !m.AcceptSkipped && !slices.Equal(normalized, done) {
				view.Customized = true
			}
			if m.Satisfied {
				view.Satisfied++
			}
			view.Members = append(view.Members, m)
		}
		if visible {
			view.ReviewRequired = view.Released && view.Satisfied < len(view.Members)
			out = append(out, view)
		}
	}
	return out, nil
}

// Group mutation never expands privilege or exposes inaccessible endpoints.
func requireGroupEdit(tx *sql.Tx, p Principal, r Relation, revision []int64) (sqlc.RelationGroup, Card, error) {
	g, e := sqlc.New(tx).GetRelationGroup(context.Background(), r.GroupID)
	if e != nil {
		return g, Card{}, e
	}
	if !p.Owner && g.Creator.String != p.ID {
		return g, Card{}, ErrScope
	}
	edges, e := groupMemberEdges(tx, g.ID)
	if e != nil {
		return g, Card{}, e
	}
	if e = checkGroupGrant(tx, p, g, edges); e != nil {
		return g, Card{}, e
	}
	c, e := relationCard(tx, p, g.TargetID)
	if e != nil {
		return g, c, e
	}
	if len(revision) != 1 || revision[0] != c.Revision {
		return g, c, fmt.Errorf("%w: refresh target revision", ErrConflict)
	}
	return g, c, nil
}

func archiveGroupMember(tx *sql.Tx, r Relation) error {
	_, e := tx.Exec("UPDATE card_relations SET enabled=0,action_json=(SELECT action_json FROM relation_groups WHERE id=?),target_condition_json=? WHERE id=?", r.GroupID, `{"status":"blocked"}`, r.ID)
	return e
}

func (s *Store) replaceGroupMember(tx *sql.Tx, p Principal, r Relation, c, t Condition, a RelationAction, revision []int64) (Relation, error) {
	g, target, e := requireGroupEdit(tx, p, r, revision)
	if e != nil {
		return Relation{}, e
	}
	// The shared action belongs to the group, not each member. A low-level
	// condition edit is a customization; replacement of the shared action
	// is an explicit group declaration, never divergent per-edge actions.
	if !slices.Equal(t.expressions(), r.TargetCondition.expressions()) || !slices.Equal(formatTargetActions(a), formatTargetActions(r.Action)) {
		return Relation{}, fmt.Errorf("%w: edit shared target action through group replace", ErrInvalid)
	}
	if e = archiveGroupMember(tx, r); e != nil {
		return Relation{}, e
	}
	next, e := insertRelation(tx, groupActor(g), Relation{SourceID: r.SourceID, TargetID: r.TargetID, Condition: c, TargetCondition: t, Action: a})
	if e != nil {
		return Relation{}, e
	}
	if _, e = tx.Exec("UPDATE card_relations SET group_id=?,action_json='{}',target_condition_json='{}' WHERE id=?", g.ID, next.ID); e != nil {
		return Relation{}, e
	}
	next.GroupID = g.ID
	next.Grouped = true
	if e = s.reconcileEditedMembers(tx, p, next, target); e != nil {
		return Relation{}, e
	}
	return next, tx.Commit()
}
func (s *Store) disableGroupMember(tx *sql.Tx, p Principal, r Relation, revision []int64) error {
	g, target, e := requireGroupEdit(tx, p, r, revision)
	if e != nil {
		return e
	}
	if !r.Enabled {
		return nil
	}
	if e = archiveGroupMember(tx, r); e != nil {
		return e
	}
	edges, e := groupMemberEdges(tx, g.ID)
	if e != nil {
		return e
	}
	if len(edges) == 0 {
		if e = sqlc.New(tx).ClearRelationGroup(context.Background(), g.ID); e != nil {
			return e
		}
		_, e = s.bumpGroupTarget(tx, target)
		return e
	}
	return s.reconcileEditedMembers(tx, p, edges[0], target)
}
func (s *Store) reconcileEditedMembers(tx *sql.Tx, p Principal, r Relation, target Card) error {
	next, changed, _, e := s.evaluateGroup(tx, p, r, target, []Principal{p})
	if e != nil {
		return e
	}
	if changed {
		return s.applyRelations(tx, p, target, next)
	}
	_, e = s.bumpGroupTarget(tx, target)
	return e
}
