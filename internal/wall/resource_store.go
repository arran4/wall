package wall

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const resourceColumns = "r.id,r.card_id,r.provider,r.origin,r.repository,r.kind,r.identifier,r.parent_id,r.expected_commit,r.expected_branch,r.check_minutes,r.revision,r.paused,r.schedule_mode,r.schedule_cron,r.schedule_zone,r.next_due_ms"

func scanResource(row scanner) (Resource, error) {
	var v Resource
	e := row.Scan(&v.ID, &v.CardID, &v.Provider, &v.Origin, &v.Repository, &v.Kind, &v.Identifier, &v.ParentID, &v.ExpectedCommit, &v.ExpectedBranch, &v.CheckMinutes, &v.Revision, &v.Paused, &v.ScheduleMode, &v.ScheduleCron, &v.ScheduleZone, &v.nextDueMS)
	if e == nil {
		v.URL = v.canonicalURL()
	}
	return v, e
}
func getResource(q cardQueryer, p Principal, id string) (Resource, error) {
	predicate, args := scope(p)
	args = append([]any{id}, args...)
	v, e := scanResource(q.QueryRow("SELECT "+resourceColumns+" FROM resource_links r JOIN cards c ON c.id=r.card_id WHERE r.id=? AND "+predicate, args...))
	if errors.Is(e, sql.ErrNoRows) {
		return v, ErrNotFound
	}
	return v, e
}
func (s *Store) CreateResource(p Principal, v Resource) (Resource, error) {
	if !p.Owner {
		return Resource{}, ErrScope
	}
	if e := v.validate(); e != nil {
		return Resource{}, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e := v.nextCheckAfter(s.stamp()); e != nil {
		return Resource{}, e
	}
	if _, e := relationCard(s.db, p, v.CardID); e != nil {
		return Resource{}, e
	}
	// Idempotent owner retry on the same exact resource. Configuration changes
	// use the existing reference rather than duplicate its observations.
	var existing string
	e := s.db.QueryRow("SELECT id FROM resource_links WHERE card_id=? AND provider=? AND origin=? AND repository=? AND kind=? AND identifier=? AND parent_id=?", v.CardID, v.Provider, v.Origin, v.Repository, v.Kind, v.Identifier, v.ParentID).Scan(&existing)
	if e == nil {
		old, e := getResource(s.db, p, existing)
		if e != nil {
			return Resource{}, e
		}
		if old.ExpectedCommit != v.ExpectedCommit || old.ExpectedBranch != v.ExpectedBranch || !old.sameCheckSchedule(v) {
			return Resource{}, ErrConflict
		}
		return old, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return Resource{}, e
	}
	var count int
	if e = s.db.QueryRow("SELECT count(*) FROM resource_links WHERE card_id=?", v.CardID).Scan(&count); e != nil {
		return Resource{}, e
	}
	if count >= 50 {
		return Resource{}, ErrInvalid
	}
	id, e := randomID(16)
	if e != nil {
		return Resource{}, e
	}
	v.ID = id
	v.Revision = 1
	_, e = s.db.Exec("INSERT INTO resource_links(id,card_id,provider,origin,repository,kind,identifier,parent_id,expected_commit,expected_branch,check_minutes,schedule_mode,schedule_cron,schedule_zone,next_due_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)", v.ID, v.CardID, v.Provider, v.Origin, v.Repository, v.Kind, v.Identifier, v.ParentID, v.ExpectedCommit, v.ExpectedBranch, v.CheckMinutes, v.ScheduleMode, v.ScheduleCron, v.ScheduleZone, int64(0))
	return v, e
}

const observationColumns = "o.id,o.resource_id,o.revision,o.actor,o.state,o.blocker,o.evidence_url,o.checked_ms,o.provider_updated_ms,o.commit_sha,o.branch"

func scanObservation(row scanner) (*ResourceObservation, error) {
	var v ResourceObservation
	e := row.Scan(&v.ID, &v.ResourceID, &v.Revision, &v.Actor, &v.State, &v.Blocker, &v.EvidenceURL, &v.CheckedMS, &v.ProviderUpdatedMS, &v.CommitSHA, &v.Branch)
	if errors.Is(e, sql.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	v.Classification = "agent_reported"
	if v.Actor == owner.ID {
		v.Classification = "owner_reported"
	}
	return &v, nil
}
func latestObservation(q cardQueryer, id string) (*ResourceObservation, error) {
	return scanObservation(q.QueryRow("SELECT "+observationColumns+" FROM resource_observations o WHERE o.resource_id=? ORDER BY o.revision DESC LIMIT 1", id))
}
func latestVerified(q cardQueryer, id string) (*ResourceObservation, *ResourceConfirmation, error) {
	v, e := scanObservation(q.QueryRow("SELECT "+observationColumns+" FROM resource_observations o JOIN resource_confirmations c ON c.observation_id=o.id WHERE o.resource_id=? ORDER BY c.resource_revision DESC LIMIT 1", id))
	if e != nil || v == nil {
		return v, nil, e
	}
	v.Classification = "owner_confirmed"
	var c ResourceConfirmation
	e = q.QueryRow("SELECT observation_id,confirmed_ms,resource_revision,card_revision,outcome FROM resource_confirmations WHERE observation_id=?", v.ID).Scan(&c.ObservationID, &c.ConfirmedMS, &c.ResourceRevision, &c.CardRevision, &c.Outcome)
	return v, &c, e
}
func mappingList(q cardQueryer, id string) ([]ResourceMapping, error) {
	rows, e := q.Query("SELECT state,condition_json,action_json FROM resource_mappings WHERE resource_id=? ORDER BY state", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []ResourceMapping{}
	for rows.Next() {
		var v ResourceMapping
		var c, a string
		if e = rows.Scan(&v.State, &c, &a); e != nil {
			return nil, e
		}
		if e = json.Unmarshal([]byte(c), &v.Condition); e != nil {
			return nil, e
		}
		if e = json.Unmarshal([]byte(a), &v.Action); e != nil {
			return nil, e
		}
		v.RuleText = formatResourceRule(id, v)
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) ListResources(p Principal, f ResourceFilter) (ResourcesPage, error) {
	out := ResourcesPage{Resources: []ResourceView{}}
	if f.Limit == 0 {
		f.Limit = 50
	}
	if f.Limit < 1 || f.Limit > 100 || f.Offset < 0 || f.Offset > 100000 {
		return out, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if f.CardID != "" {
		if _, e := relationCard(s.db, p, f.CardID); e != nil {
			return out, e
		}
	}
	predicate, args := scope(p)
	if f.CardID != "" {
		predicate += " AND r.card_id=?"
		args = append(args, f.CardID)
	}
	dueExpr := "r.next_due_ms"
	if f.DueOnly {
		predicate += " AND r.paused=0 AND " + dueExpr + "<=?"
		args = append(args, s.stamp())
	}
	args = append(args, f.Limit+1, f.Offset)
	rows, e := s.db.Query("SELECT "+resourceColumns+" FROM resource_links r JOIN cards c ON c.id=r.card_id WHERE "+predicate+" ORDER BY "+dueExpr+",r.id LIMIT ? OFFSET ?", args...)
	if e != nil {
		return out, e
	}
	resources := []Resource{}
	for rows.Next() {
		v, e := scanResource(rows)
		if e != nil {
			rows.Close()
			return out, e
		}
		resources = append(resources, v)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(resources) > f.Limit {
		next := f.Offset + f.Limit
		out.NextOffset = &next
		resources = resources[:f.Limit]
	}
	for _, v := range resources {
		card, e := relationCard(s.db, p, v.CardID)
		if e != nil {
			return out, e
		}
		item := ResourceView{Resource: v, CardTitle: card.Title, States: resourceStates(v.Provider, v.Kind), DueMS: v.nextDueMS}
		item.Latest, e = latestObservation(s.db, v.ID)
		if e != nil {
			return out, e
		}
		item.Verified, item.Confirmation, e = latestVerified(s.db, v.ID)
		if e != nil {
			return out, e
		}
		item.Due = !v.Paused && item.DueMS <= s.stamp()
		item.Pending = item.Latest == nil || item.Verified == nil || item.Latest.ID != item.Verified.ID
		if item.Latest != nil && item.Verified != nil && item.Latest.ID == item.Verified.ID {
			item.Latest.Classification = "owner_confirmed"
		}
		item.Mappings, e = mappingList(s.db, v.ID)
		if e != nil {
			return out, e
		}
		out.Resources = append(out.Resources, item)
	}
	return out, nil
}

func (s *Store) ObserveResource(p Principal, in ObserveResourceInput) (ResourceObservation, error) {
	return s.observeResource(p, in, nil)
}

// The MCP transport obtains the exact resource's authorized owning card from
// the same locked lookup, including the receipt replay path. URL fields are
// intentionally not persisted in the observation or idempotency receipt.
func (s *Store) observeResource(p Principal, in ObserveResourceInput, cardID *string) (ResourceObservation, error) {
	var out ResourceObservation
	if in.ExpectedRevision < 1 || in.EventID == "" && !p.Owner {
		return out, ErrInvalid
	}
	digest, e := mutationDigest(in.EventID, in)
	if e != nil {
		return out, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.requireWrite(p); e != nil {
		return out, e
	}
	link, e := getResource(s.db, p, in.ResourceID)
	if e != nil {
		return out, e
	}
	if cardID != nil {
		*cardID = link.CardID
	}
	if in.EventID != "" {
		var oldDigest string
		var response []byte
		e = s.db.QueryRow("SELECT digest,response FROM resource_receipts WHERE resource_id=? AND actor=? AND event_id=?", link.ID, p.ID, in.EventID).Scan(&oldDigest, &response)
		if e == nil {
			if oldDigest != digest {
				return out, fmt.Errorf("%w: event ID already used with different input", ErrConflict)
			}
			e = json.Unmarshal(response, &out)
			return out, e
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return out, e
		}
	}
	if link.Revision != in.ExpectedRevision {
		return out, fmt.Errorf("%w: resource revision changed", ErrConflict)
	}
	if e = link.validateObservation(in); e != nil {
		return out, e
	}
	now := s.stamp()
	if in.CheckedMS == 0 {
		in.CheckedMS = now
	}
	if in.CheckedMS > now+300000 || in.ProviderUpdatedMS > now+300000 || in.ProviderUpdatedMS > in.CheckedMS+300000 {
		return out, ErrInvalid
	}
	prior, e := latestObservation(s.db, link.ID)
	if e != nil {
		return out, e
	}
	if prior != nil && in.CheckedMS < prior.CheckedMS {
		return out, fmt.Errorf("%w: older check", ErrConflict)
	}
	// Compare the provider's last known revision time against both current and
	// last verified evidence; a blocker never resets that ordering baseline.
	verified, _, e := latestVerified(s.db, link.ID)
	if e != nil {
		return out, e
	}
	for _, v := range []*ResourceObservation{prior, verified} {
		if v != nil && in.ProviderUpdatedMS > 0 && v.ProviderUpdatedMS > 0 && in.ProviderUpdatedMS < v.ProviderUpdatedMS {
			return out, fmt.Errorf("%w: older provider revision", ErrConflict)
		}
	}
	id, e := randomID(16)
	if e != nil {
		return out, e
	}
	nextDue, e := link.nextCheckAfter(in.CheckedMS)
	if e != nil {
		return out, e
	}
	out = ResourceObservation{ID: id, ResourceID: link.ID, Revision: link.Revision + 1, Actor: p.ID, State: in.State, Blocker: in.Blocker, EvidenceURL: in.EvidenceURL, CheckedMS: in.CheckedMS, ProviderUpdatedMS: in.ProviderUpdatedMS, CommitSHA: strings.ToLower(in.CommitSHA), Branch: in.Branch, Classification: "agent_reported"}
	if p.Owner {
		out.Classification = "owner_reported"
	}
	tx, e := s.db.Begin()
	if e != nil {
		return ResourceObservation{}, e
	}
	defer tx.Rollback()
	if e = incrementResource(tx, link); e != nil {
		return ResourceObservation{}, e
	}
	if _, e = tx.Exec("UPDATE resource_links SET next_due_ms=? WHERE id=?", nextDue, link.ID); e != nil {
		return ResourceObservation{}, e
	}
	if _, e = tx.Exec("INSERT INTO resource_observations("+strings.ReplaceAll(observationColumns, "o.", "")+") VALUES(?,?,?,?,?,?,?,?,?,?,?)", out.ID, out.ResourceID, out.Revision, out.Actor, out.State, out.Blocker, out.EvidenceURL, out.CheckedMS, out.ProviderUpdatedMS, out.CommitSHA, out.Branch); e != nil {
		return ResourceObservation{}, e
	}
	if in.EventID != "" {
		response, e := json.Marshal(out)
		if e != nil {
			return ResourceObservation{}, e
		}
		if _, e = tx.Exec("INSERT INTO resource_receipts VALUES(?,?,?,?,?)", link.ID, p.ID, in.EventID, digest, response); e != nil {
			return ResourceObservation{}, e
		}
	}
	return out, tx.Commit()
}
func incrementResource(tx *sql.Tx, link Resource) error {
	res, e := tx.Exec("UPDATE resource_links SET revision=revision+1 WHERE id=? AND revision=?", link.ID, link.Revision)
	if e != nil {
		return e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}
func (s *Store) SetResourceMapping(p Principal, id string, expected int64, v ResourceMapping) error {
	return s.setResourceMapping(p, id, expected, 0, v)
}
func (s *Store) setResourceMapping(p Principal, id string, expected, expectedCard int64, v ResourceMapping) error {
	if !p.Owner {
		return ErrScope
	}
	if e := v.Condition.validate(); e != nil {
		return e
	}
	if e := v.Action.validate(); e != nil {
		return e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	link, e := getResource(tx, p, id)
	if e != nil {
		return e
	}
	if link.Revision != expected {
		return ErrConflict
	}
	if expectedCard > 0 {
		card, e := relationCard(tx, p, link.CardID)
		if e != nil {
			return e
		}
		if card.Revision != expectedCard {
			return ErrConflict
		}
	}
	if !contains(resourceStates(link.Provider, link.Kind), v.State) {
		return ErrInvalid
	}
	c, _ := json.Marshal(v.Condition)
	a, _ := json.Marshal(v.Action)
	if _, e = tx.Exec("INSERT INTO resource_mappings(resource_id,state,condition_json,action_json) VALUES(?,?,?,?) ON CONFLICT(resource_id,state) DO UPDATE SET condition_json=excluded.condition_json,action_json=excluded.action_json", id, v.State, string(c), string(a)); e != nil {
		return e
	}
	if e = incrementResource(tx, link); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) RemoveResourceMapping(p Principal, id string, expected int64, state string) error {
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
	link, e := getResource(tx, p, id)
	if e != nil {
		return e
	}
	if link.Revision != expected {
		return ErrConflict
	}
	res, e := tx.Exec("DELETE FROM resource_mappings WHERE resource_id=? AND state=?", id, state)
	if e != nil {
		return e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrNotFound
	}
	if e = incrementResource(tx, link); e != nil {
		return e
	}
	return tx.Commit()
}

// ConfirmResource is explicitly owner-authorized after independent provider
// checking. Agent reports cannot apply an action, including those with a
// plausible evidence URL. Only the latest observation can be confirmed.
func (s *Store) ConfirmResource(p Principal, resourceID, observationID string, expectedResource, expectedCard int64) (ResourceConfirmation, error) {
	var out ResourceConfirmation
	if !p.Owner {
		return out, ErrScope
	}
	if expectedResource < 1 || expectedCard < 1 {
		return out, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	link, e := getResource(tx, p, resourceID)
	if e != nil {
		return out, e
	}
	e = tx.QueryRow("SELECT c.observation_id,c.confirmed_ms,c.resource_revision,c.card_revision,c.outcome FROM resource_confirmations c JOIN resource_observations o ON o.id=c.observation_id WHERE c.observation_id=? AND o.resource_id=?", observationID, resourceID).Scan(&out.ObservationID, &out.ConfirmedMS, &out.ResourceRevision, &out.CardRevision, &out.Outcome)
	if e == nil {
		return out, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return out, e
	}
	if link.Revision != expectedResource {
		return out, ErrConflict
	}
	card, e := relationCard(tx, p, link.CardID)
	if e != nil {
		return out, e
	}
	if card.Revision != expectedCard {
		return out, ErrConflict
	}
	obs, e := latestObservation(tx, link.ID)
	if e != nil {
		return out, e
	}
	if obs == nil || obs.ID != observationID {
		return out, ErrConflict
	}
	if obs.CheckedMS+int64(link.CheckMinutes)*60000 < s.stamp() {
		return out, fmt.Errorf("%w: check is stale; record a fresh observation", ErrConflict)
	}
	if obs.Blocker != "" || obs.State == "" {
		return out, ErrInvalid
	}
	prior, _, e := latestVerified(tx, link.ID)
	if e != nil {
		return out, e
	}
	outcome := "no_mapping"
	if prior != nil && prior.State == obs.State {
		outcome = "unchanged_state"
	} else {
		mappings, e := mappingList(tx, link.ID)
		if e != nil {
			return out, e
		}
		for _, m := range mappings {
			if m.State != obs.State {
				continue
			}
			if !m.Condition.matches(card) {
				outcome = "target_condition_not_met"
				break
			}
			next, changed, e := s.applyWorkflowAction(tx, card, m.Action, workflowStatusAuthority{Actor: p, Source: "resource", OwnerAuthorized: true})
			if errors.Is(e, ErrWorkflowTransition) || errors.Is(e, ErrScope) {
				outcome = "status_transition_denied"
				break
			} else if errors.Is(e, ErrOpenActions) {
				outcome = "open_actions"
				break
			}
			if errors.Is(e, ErrInvalid) {
				outcome = "invalid_target_labels"
				break
			}
			if e != nil {
				return out, e
			}
			outcome = "unchanged"
			if changed {
				if e = s.applyRelations(tx, p, card, next); e != nil {
					return out, e
				}
				card = next
				outcome = "applied"
			}
			break
		}
	}
	if e = incrementResource(tx, link); e != nil {
		return out, e
	}
	out = ResourceConfirmation{ObservationID: obs.ID, ConfirmedMS: s.stamp(), ResourceRevision: link.Revision + 1, CardRevision: card.Revision, Outcome: outcome}
	if _, e = tx.Exec("INSERT INTO resource_confirmations VALUES(?,?,?,?,?)", out.ObservationID, out.ConfirmedMS, out.ResourceRevision, out.CardRevision, out.Outcome); e != nil {
		return ResourceConfirmation{}, e
	}
	return out, tx.Commit()
}

func (s *Store) PauseResource(p Principal, id string, expected int64, paused bool) error {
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
	link, e := getResource(tx, p, id)
	if e != nil {
		return e
	}
	if link.Revision != expected {
		return ErrConflict
	}
	if link.Paused == paused {
		return nil
	}
	if _, e = tx.Exec("UPDATE resource_links SET paused=? WHERE id=?", paused, id); e != nil {
		return e
	}
	if e = incrementResource(tx, link); e != nil {
		return e
	}
	return tx.Commit()
}

// SetResourceSchedule changes only the owner's monitoring preferences. It
// preserves observations, confirmation, mappings, pause and resource identity.
func (s *Store) SetResourceSchedule(p Principal, id string, expected int64, v Resource) error {
	if !p.Owner {
		return ErrScope
	}
	if e := v.validateCheckSchedule(); e != nil {
		return e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	link, e := getResource(tx, p, id)
	if e != nil {
		return e
	}
	if link.Revision != expected {
		return ErrConflict
	}
	if link.sameCheckSchedule(v) {
		return nil
	}
	now := s.stamp()
	due, e := v.nextCheckAfter(now)
	if e != nil {
		return e
	}
	latest, e := latestObservation(tx, id)
	if e != nil {
		return e
	}
	if latest == nil {
		due = 0
	} else if v.ScheduleMode == resourceInterval {
		due, e = v.nextCheckAfter(latest.CheckedMS)
		if e != nil {
			return e
		}
	}
	// Cron edits apply prospectively: do not replay dates from the old schedule.
	if _, e = tx.Exec("UPDATE resource_links SET check_minutes=?,schedule_mode=?,schedule_cron=?,schedule_zone=?,next_due_ms=? WHERE id=?", v.CheckMinutes, v.ScheduleMode, v.ScheduleCron, v.ScheduleZone, due, id); e != nil {
		return e
	}
	if e = incrementResource(tx, link); e != nil {
		return e
	}
	return tx.Commit()
}
