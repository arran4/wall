package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
)

type CardAssignment struct {
	AgentID   string `json:"agent_id"`
	AgentName string `json:"agent_name"`
	Tag       string `json:"tag"`
	Pending   bool   `json:"triage_pending"`
	Reachable bool   `json:"reachable"`
}

type assignmentChoice struct {
	AgentID, Name, Tag string
	OtherAgents        int
	Write              bool
}

func (a CardAssignment) Value() string   { return a.AgentID + "|" + a.Tag }
func (c assignmentChoice) Value() string { return c.AgentID + "|" + c.Tag }
func (c assignmentChoice) Matches(a *CardAssignment) bool {
	return a != nil && c.AgentID == a.AgentID && c.Tag == a.Tag
}
func parseAssignment(v string) (*CardAssignment, error) {
	if v == "" {
		return nil, nil
	}
	id, tag, ok := strings.Cut(v, "|")
	if !ok || len(id) != 32 || !tagRE.MatchString(tag) || strings.HasPrefix(tag, "defer:") {
		return nil, ErrInvalid
	}
	return &CardAssignment{AgentID: id, Tag: tag, Pending: true}, nil
}

func (s *Store) assignmentChoices() ([]assignmentChoice, error) {
	rows, e := s.db.Query(`SELECT a.id,a.name,t.tag,
	(SELECT COUNT(*) FROM agent_tags x JOIN agents g ON g.id=x.agent_id WHERE x.tag=t.tag AND g.revoked=0 AND g.id<>a.id),
	COALESCE(o.scope=?,a.can_write),o.id IS NOT NULL
	FROM agent_tags t JOIN agents a ON a.id=t.agent_id LEFT JOIN oauth_grants o ON o.id=a.id
	WHERE a.revoked=0 ORDER BY a.name,a.id,t.tag`, oauthScope)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var choices []assignmentChoice
	for rows.Next() {
		var c assignmentChoice
		var oauth bool
		if e = rows.Scan(&c.AgentID, &c.Name, &c.Tag, &c.OtherAgents, &c.Write, &oauth); e != nil {
			return nil, e
		}
		c.Name = (Agent{ID: c.AgentID, Name: c.Name, OAuth: oauth}).HumanName()
		choices = append(choices, c)
	}
	return choices, rows.Err()
}
func validateAssignment(q cardQueryer, a *CardAssignment) error {
	if a == nil {
		return nil
	}
	var ok bool
	e := q.QueryRow("SELECT EXISTS(SELECT 1 FROM agent_tags t JOIN agents g ON g.id=t.agent_id WHERE t.agent_id=? AND t.tag=? AND g.revoked=0)", a.AgentID, a.Tag).Scan(&ok)
	if e != nil {
		return e
	}
	if !ok {
		return fmt.Errorf("%w: assignee or access tag changed", ErrConflict)
	}
	return nil
}
func enrichAssignment(q cardQueryer, p Principal, c *Card) error {
	c.Assignment = nil
	var a CardAssignment
	var oauth bool
	e := q.QueryRow(`SELECT x.agent_id,g.name,x.tag,x.pending,EXISTS(SELECT 1 FROM oauth_grants o WHERE o.id=g.id),
	(g.revoked=0 AND EXISTS(SELECT 1 FROM agent_tags t JOIN tags ct ON ct.tag=t.tag WHERE t.agent_id=x.agent_id AND t.tag=x.tag AND ct.card_id=x.card_id))
	FROM card_assignments x JOIN agents g ON g.id=x.agent_id WHERE x.card_id=? AND (? OR x.agent_id=?)`, c.ID, p.Owner, p.ID).Scan(&a.AgentID, &a.AgentName, &a.Tag, &a.Pending, &oauth, &a.Reachable)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	// The owner can inspect stale assignments. Other agents cannot learn
	// assignee identity, even when sharing a different tag on the same card.
	if p.Owner || a.Reachable {
		a.AgentName = (Agent{ID: a.AgentID, Name: a.AgentName, OAuth: oauth}).HumanName()
		c.Assignment = &a
	}
	return nil
}

// Capture uses one card/post transaction so an invalid assignment never
// leaves an orphaned or accidentally exposed initial post.
func (s *Store) Capture(v Put, body string, assignment *CardAssignment) (Card, error) {
	return s.CaptureWithDone(v, body, assignment, false)
}
func (s *Store) CaptureWithDone(v Put, body string, assignment *CardAssignment, done bool) (Card, error) {
	return s.CaptureWithMetadata(v, body, assignment, PostMetadata{Done: &done})
}
func (s *Store) CaptureWithMetadata(v Put, body string, assignment *CardAssignment, meta PostMetadata) (Card, error) {
	return s.CaptureAttachmentsWithMetadata(v, body, assignment, meta, nil, DefaultAttachmentLimits())
}
func (s *Store) CaptureAttachments(v Put, body string, assignment *CardAssignment, done bool, files []*multipart.FileHeader, limits AttachmentLimits) (Card, error) {
	return s.CaptureAttachmentsWithMetadata(v, body, assignment, PostMetadata{Done: &done}, files, limits)
}
func (s *Store) CaptureAttachmentsWithMetadata(v Put, body string, assignment *CardAssignment, meta PostMetadata, files []*multipart.FileHeader, limits AttachmentLimits) (Card, error) {
	if e := validateAttachmentFiles(files, limits); e != nil {
		return Card{}, e
	}
	first := ""
	if len(files) > 0 {
		first = files[0].Filename
	}
	v, body, e := s.prepareCapture(v, body, assignment, first)
	if e != nil {
		return Card{}, e
	}
	return s.put(owner, v, body, assignment, meta, files, false)
}

func (s *Store) prepareCapture(v Put, body string, assignment *CardAssignment, firstFilename string) (Put, string, error) {
	body = strings.TrimSpace(body)
	if body == "" && firstFilename != "" && strings.TrimSpace(v.Title) == "" {
		v.Title = "Attachment: " + firstFilename
		if len(v.Title) > 200 {
			v.Title = "New attachment"
		}
	}
	if e := s.validatePostText(body); e != nil {
		return Put{}, "", e
	}
	if strings.TrimSpace(v.Title) == "" {
		for _, line := range strings.Split(body, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			r := []rune(line)
			if len(r) > 80 || len(line) > 200 {
				r = r[:min(len(r), 79)]
				for len(string(r)) > 197 {
					r = r[:len(r)-1]
				}
				line = string(r) + "…"
			}
			v.Title = line
			break
		}
	}
	if assignment != nil && !contains(v.Tags, assignment.Tag) {
		v.Tags = append(v.Tags, assignment.Tag)
	}
	return v, body, nil
}

func (s *Store) SetAssignment(p Principal, id string, revision int64, assignment *CardAssignment, complete bool) (Card, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setAssignmentLocked(p, id, revision, assignment, complete)
}

func (s *Store) setAssignmentLocked(p Principal, id string, revision int64, assignment *CardAssignment, complete bool) (Card, error) {
	c, e := s.get(p, id)
	if e != nil {
		return c, e
	}
	if revision < 1 || revision != c.Revision {
		return c, ErrConflict
	}
	if e = s.requireWrite(p); e != nil {
		return c, e
	}
	if !p.Owner && !complete {
		return c, ErrScope
	}
	if e = s.enrich(p, &c); e != nil {
		return c, e
	}
	if complete {
		if c.Assignment == nil || !c.Assignment.Reachable || !p.Owner && c.Assignment.AgentID != p.ID {
			return c, ErrScope
		}
		if !c.Assignment.Pending {
			return c, nil
		}
	}
	tx, e := s.db.Begin()
	if e != nil {
		return c, e
	}
	defer tx.Rollback()
	if complete {
		if _, e = tx.Exec("UPDATE card_assignments SET pending=0 WHERE card_id=?", id); e != nil {
			return c, e
		}
	} else if assignment == nil {
		if c.Assignment == nil {
			return c, nil
		}
		if _, e = tx.Exec("DELETE FROM card_assignments WHERE card_id=?", id); e != nil {
			return c, e
		}
		if c.NextActor == NextAssignedAgent {
			if _, e = tx.Exec("UPDATE cards SET next_actor=? WHERE id=?", NextNone, id); e != nil {
				return c, e
			}
		}
	} else {
		if e = validateAssignment(tx, assignment); e != nil {
			return c, e
		}
		if !contains(c.Tags, assignment.Tag) {
			var count int
			if e = tx.QueryRow("SELECT count(*) FROM tags WHERE card_id=?", id).Scan(&count); e != nil {
				return c, e
			}
			if count >= 40 {
				return c, ErrInvalid
			}
		}
		oldScope, e := scopedAgents(tx, id)
		if e != nil {
			return c, e
		}
		if _, e = tx.Exec("INSERT OR IGNORE INTO tags(card_id,tag) VALUES(?,?)", id, assignment.Tag); e != nil {
			return c, e
		}
		after, e := scopedAgents(tx, id)
		if e != nil {
			return c, e
		}
		if e = invalidateChangedScopes(tx, oldScope, after); e != nil {
			return c, e
		}
		if e = clearClaimOffer(tx, id); e != nil {
			return c, e
		}
		if _, e = tx.Exec("INSERT INTO card_assignments(card_id,agent_id,tag,pending) VALUES(?,?,?,1) ON CONFLICT(card_id) DO UPDATE SET agent_id=excluded.agent_id,tag=excluded.tag,pending=1", id, assignment.AgentID, assignment.Tag); e != nil {
			return c, e
		}
	}
	res, e := tx.Exec("UPDATE cards SET revision=revision+1,updated=? WHERE id=? AND revision=?", s.stamp(), id, revision)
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
	if !complete {
		if _, e = tx.Exec("UPDATE relation_groups SET overridden_revision=? WHERE target_id=? AND active=1 AND released_revision IS NULL AND overridden_revision IS NULL", revision+1, id); e != nil {
			return c, e
		}
	}
	if !complete && assignment != nil && !contains(c.Tags, assignment.Tag) {
		if e = recordCardMetadata(tx, p, id, revision+1, 0, s.stamp(), "assignment", nil, []string{assignment.Tag}, nil, nil); e != nil {
			return c, e
		}
	}
	if e = recordChange(tx, id, "card_updated", 0, "", ""); e != nil {
		return c, e
	}
	if e = tx.Commit(); e != nil {
		return c, e
	}
	c, e = s.get(p, id)
	if e == nil {
		e = s.enrich(p, &c)
	}
	return c, e
}

func (a *App) editAssignment(w http.ResponseWriter, r *http.Request, s Session) {
	revision, e := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
	if e != nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	choice, e := parseAssignment(r.PostForm.Get("assignment"))
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	id := r.PathValue("id")
	if _, e = a.store.SetAssignment(owner, id, revision, choice, r.PostForm.Get("action") == "complete"); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(id)
	http.Redirect(w, r, cardActionDestination(r, id), 303)
}
