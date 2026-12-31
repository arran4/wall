package wall

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

type sharingOption struct{ Label, Value, Tag, Snapshot, Agents string }
type sharingRow struct {
	Tag, Snapshot string
	Agents        []sharingAgent
	Assigned      bool
}
type sharingAgent struct {
	Name, ID       string
	Write, Retains bool
}

func sharingChoicesForTag(choices []assignmentChoice, tag string) []assignmentChoice {
	out := []assignmentChoice{}
	for _, c := range choices {
		if c.Tag == tag {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AgentID < out[j].AgentID })
	return out
}

// Include the names and ability to write so any intervening change to the
// user-reviewed list of affected connections requires a fresh preview.
func sharingSnapshot(choices []assignmentChoice, tag string) string {
	b, _ := json.Marshal(sharingChoicesForTag(choices, tag))
	return hash(tag + "\x00" + string(b))
}
func sharingAgentText(c assignmentChoice) string {
	ability := "read-only"
	if c.Write {
		ability = "read/write"
	}
	return fmt.Sprintf("%s · %s (%s)", c.Name, c.AgentID, ability)
}
func (p pageData) SharingOptions() []sharingOption {
	out := make([]sharingOption, 0, len(p.AssignmentChoices))
	for _, c := range p.AssignmentChoices {
		var names []string
		for _, peer := range sharingChoicesForTag(p.AssignmentChoices, c.Tag) {
			names = append(names, sharingAgentText(peer))
		}
		out = append(out, sharingOption{Label: c.Name + " — " + c.Tag + " — " + c.AgentID, Value: c.Value(), Tag: c.Tag, Snapshot: sharingSnapshot(p.AssignmentChoices, c.Tag), Agents: strings.Join(names, "; ")})
	}
	return out
}
func (p pageData) SharingRows() []sharingRow {
	var out []sharingRow
	for _, tag := range p.Card.Tags {
		if strings.HasPrefix(tag, "defer:") {
			continue
		}
		row := sharingRow{Tag: tag, Snapshot: sharingSnapshot(p.AssignmentChoices, tag), Assigned: p.Card.Assignment != nil && p.Card.Assignment.Tag == tag}
		for _, c := range sharingChoicesForTag(p.AssignmentChoices, tag) {
			agent := sharingAgent{Name: c.Name, ID: c.AgentID, Write: c.Write}
			for _, other := range p.AssignmentChoices {
				if other.AgentID == c.AgentID && other.Tag != tag && contains(p.Card.Tags, other.Tag) {
					agent.Retains = true
					break
				}
			}
			row.Agents = append(row.Agents, agent)
		}
		out = append(out, row)
	}
	return out
}

func (s *Store) editSharing(p Principal, id string, revision int64, action, selection, tag, snapshot string, ackAssignment bool) (Card, error) {
	if !p.Owner {
		return Card{}, ErrScope
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(p, id)
	if err != nil {
		return c, err
	}
	if revision < 1 || c.Revision != revision {
		return c, ErrConflict
	}
	if err = s.enrich(p, &c); err != nil {
		return c, err
	}
	choices, err := s.assignmentChoices()
	if err != nil {
		return c, err
	}
	switch action {
	case "add", "reassign":
		choice, err := parseAssignment(selection)
		if err != nil || choice == nil || tag != "" || ackAssignment {
			return c, ErrInvalid
		}
		tag = choice.Tag
		found := false
		for _, candidate := range choices {
			if candidate.AgentID == choice.AgentID && candidate.Tag == choice.Tag {
				found = true
				break
			}
		}
		if !found || snapshot != sharingSnapshot(choices, tag) {
			return c, fmt.Errorf("%w: connection or exact tag membership changed; refresh and review affected agents", ErrConflict)
		}
		if action == "reassign" {
			if c.Assignment != nil && c.Assignment.AgentID == choice.AgentID && c.Assignment.Tag == choice.Tag {
				return c, nil
			}
			// Existing assignment is a separate responsibility record. This explicit
			// non-nil reassignment preserves all existing grants, status and next actor.
			return s.setAssignmentLocked(p, id, revision, choice, false)
		}
	case "remove":
		if selection != "" || !contains(c.Tags, tag) {
			return c, ErrInvalid
		}
		if snapshot != sharingSnapshot(choices, tag) {
			return c, fmt.Errorf("%w: grant membership changed; refresh and review affected agents", ErrConflict)
		}
		if c.Assignment != nil && c.Assignment.Tag == tag && !ackAssignment {
			return c, fmt.Errorf("%w: acknowledge that the assigned exact scope becomes unavailable", ErrInvalid)
		}
	case "custom":
		if selection != "" || snapshot != "" || ackAssignment {
			return c, ErrInvalid
		}
		// The advanced path must never bypass named-principal review.
		if len(sharingChoicesForTag(choices, tag)) != 0 {
			return c, fmt.Errorf("%w: use the named agent selector for an associated tag", ErrInvalid)
		}
	default:
		return c, ErrInvalid
	}
	if _, err = tagsValid([]string{tag}); err != nil {
		return c, err
	}
	var tags []string
	for _, existing := range c.Tags {
		if strings.HasPrefix(existing, "defer:") || action == "remove" && existing == tag {
			continue
		}
		tags = append(tags, existing)
	}
	if action != "remove" && !contains(tags, tag) {
		tags = append(tags, tag)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return c, err
	}
	defer tx.Rollback()
	// Retain namespace/alias validation, scope invalidation and event receipts
	// using the established access-tag update path.
	out, err := s.updateTx(tx, p, Update{ID: id, ExpectedRevision: &revision, Tags: &tags})
	if err != nil {
		return c, err
	}
	return out, tx.Commit()
}

func (a *App) editSharing(w http.ResponseWriter, r *http.Request, s Session) {
	for _, key := range []string{"expected_revision", "action", "selection", "tag", "snapshot", "ack_assignment"} {
		if len(r.PostForm[key]) > 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	rev, err := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
	if err != nil || r.PostForm.Has("ack_assignment") && r.PostForm.Get("ack_assignment") != "1" {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	id := r.PathValue("id")
	_, err = a.store.editSharing(owner, id, rev, r.PostForm.Get("action"), r.PostForm.Get("selection"), strings.TrimSpace(r.PostForm.Get("tag")), r.PostForm.Get("snapshot"), r.PostForm.Get("ack_assignment") == "1")
	if err != nil {
		a.browserFail(w, r, err)
		return
	}
	a.changed(id)
	http.Redirect(w, r, cardActionDestination(r, id), http.StatusSeeOther)
}
