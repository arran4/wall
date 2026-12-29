package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// SetPostDone changes the shared resolution state of a visible post without
// rewriting its text, author, timestamps, or attachments. An agent has the
// same scope restrictions as for reading the post.
func (s *Store) SetPostDone(p Principal, cardID string, postID int64, done bool) error {
	return s.SetPostDoneWithEvidence(p, cardID, postID, done, "")
}

func (s *Store) SetPostDoneWithEvidence(p Principal, cardID string, postID int64, done bool, evidence string) error {
	_, e := s.SetPostResolution(p, cardID, postID, ResolutionInput{Done: done, Evidence: evidence})
	return e
}

type ResolutionInput struct {
	Done              bool
	Outcome, Evidence string
	FollowUpPostID    int64
}
type PostResolution struct {
	CardURL         string `json:"card_url,omitempty"`
	PostURL         string `json:"post_url,omitempty"`
	Done            bool   `json:"done"`
	Outcome         string `json:"resolution_outcome,omitempty"`
	Evidence        string `json:"resolved_evidence,omitempty"`
	FollowUpPostID  int64  `json:"follow_up_post_id,omitempty"`
	FollowUpPostURL string `json:"follow_up_post_url,omitempty"`
	ResolvedAt      int64  `json:"resolved_ms,omitempty"`
	ResolvedBy      string `json:"resolved_by,omitempty"`
	ResolvedAuthor  string `json:"resolved_author,omitempty"`
}

// SetPostResolution records completed or superseded work without rewriting
// history. A supersession explicitly points to a newer, public actionable
// replacement on this discussion, which must still be unresolved.
func (s *Store) SetPostResolution(p Principal, cardID string, postID int64, in ResolutionInput) (PostResolution, error) {
	var out PostResolution
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.requireWrite(p); e != nil {
		return out, e
	}
	card, e := s.get(p, cardID)
	if e != nil {
		return out, e
	}
	private, e := s.visiblePost(p, cardID, postID)
	if e != nil {
		return out, e
	}
	actor := ""
	if private {
		if e = s.db.QueryRow("SELECT actor FROM posts WHERE id=?", postID).Scan(&actor); e != nil {
			return out, e
		}
	}
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	var kind, intended string
	if e = tx.QueryRow("SELECT kind,COALESCE(intended_actor,'') FROM posts WHERE id=?", postID).Scan(&kind, &intended); e != nil {
		return out, e
	}
	if kind == CommentInformation || kind == CommentSummary {
		return out, fmt.Errorf("%w: informational comments are not completed tasks", ErrInvalid)
	}
	in.Evidence = strings.TrimSpace(in.Evidence)
	if len(in.Evidence) > 2000 || in.FollowUpPostID < 0 || (!in.Done && (in.Outcome != "" || in.FollowUpPostID != 0)) || in.Outcome != "" && in.Outcome != "completed" && in.Outcome != "superseded" && in.Outcome != "skipped" {
		return out, ErrInvalid
	}
	var existing PostResolution
	e = tx.QueryRow("SELECT resolved_ms,resolved_by,resolved_author,evidence,outcome,COALESCE(follow_up_post_id,0) FROM post_done WHERE post_id=?", postID).Scan(&existing.ResolvedAt, &existing.ResolvedBy, &existing.ResolvedAuthor, &existing.Evidence, &existing.Outcome, &existing.FollowUpPostID)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return out, e
	}
	existing.Done = e == nil
	if (in.Outcome == "skipped" || existing.Outcome == "skipped") && !p.Owner {
		return out, ErrScope
	}
	if in.Done && in.Outcome == "skipped" && (private || in.Evidence == "" || in.FollowUpPostID != 0) {
		return out, fmt.Errorf("%w: skipping needs an owner reason on a public actionable or legacy comment", ErrInvalid)
	}
	if !existing.Done && in.Done && in.Outcome == "skipped" && card.Status == "done" {
		return out, fmt.Errorf("%w: reopen completed discussion before recording a new waiver", ErrConflict)
	}
	if existing.Done && in.Done {
		// Repeating a resolution is idempotent, even after its successor is
		// completed. Changing the historical outcome needs an explicit reopen.
		if in.Outcome != "" && in.Outcome != existing.Outcome || in.FollowUpPostID != 0 && in.FollowUpPostID != existing.FollowUpPostID || in.Evidence != "" && in.Evidence != existing.Evidence {
			return out, fmt.Errorf("%w: reopen before changing the recorded resolution", ErrConflict)
		}
		if existing.FollowUpPostID != 0 {
			existing.FollowUpPostURL = postURL(cardID, existing.FollowUpPostID)
		}
		return existing, nil
	}
	if !existing.Done && !in.Done {
		return out, nil
	}
	if in.Done && in.Outcome == "" {
		in.Outcome = initialResolutionOutcome(kind)
	}
	if in.Done && in.Outcome == "superseded" {
		if private || in.FollowUpPostID <= postID || in.Evidence == "" {
			return out, fmt.Errorf("%w: supersession needs a newer public actionable replacement and reason", ErrInvalid)
		}
		var valid bool
		if e = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM posts p LEFT JOIN post_done d ON d.post_id=p.id WHERE p.id=? AND p.card_id=? AND p.private=0 AND p.kind='action' AND d.post_id IS NULL)", in.FollowUpPostID, cardID).Scan(&valid); e != nil {
			return out, e
		}
		if !valid {
			return out, fmt.Errorf("%w: follow-up must be an unresolved actionable comment on this discussion", ErrInvalid)
		}
	} else if in.FollowUpPostID != 0 {
		return out, ErrInvalid
	}
	if in.Done && in.Outcome == "completed" && !p.Owner && in.Evidence == "" {
		return out, fmt.Errorf("%w: verified completion evidence is required", ErrInvalid)
	}
	now := s.stamp()
	changed, e := writePostResolutionOutcome(tx, p, postID, in.Done, now, in.Evidence, in.Outcome, in.FollowUpPostID)
	if e != nil {
		return out, e
	}
	if changed {
		if e = recordChange(tx, cardID, "post_resolved", postID, actor, ""); e != nil {
			return out, e
		}
		if !private && (kind == CommentAction || (kind == CommentLegacy && in.Done)) {
			route := ""
			if p.Owner && in.Done && in.Outcome == "completed" && kind == CommentAction && intended == NextOwner {
				c, err := getCard(tx, p, cardID)
				if err != nil {
					return out, err
				}
				if c.Status == "inbox" && c.NextActor == NextOwner {
					n, err := pendingOwnerActions(tx, cardID)
					if err != nil {
						return out, err
					}
					_, ok, err := actionAssignee(tx, cardID)
					if err != nil {
						return out, err
					}
					if n == 0 && ok {
						route = NextAssignedAgent
					}
				}
			}
			if e = s.applyCommentAggregateWithNextActor(tx, p, cardID, route); e != nil {
				return out, e
			}
		}
	}
	if e = tx.Commit(); e != nil {
		return out, e
	}
	if in.Done {
		out = PostResolution{Done: true, Outcome: in.Outcome, Evidence: in.Evidence, FollowUpPostID: in.FollowUpPostID, ResolvedAt: now, ResolvedBy: p.ID, ResolvedAuthor: p.Name}
		if in.FollowUpPostID != 0 {
			out.FollowUpPostURL = postURL(cardID, in.FollowUpPostID)
		}
	}
	return out, nil
}

// visiblePost checks the post belongs to the supplied card and is visible.
// Caller has already checked card access and holds the store lock.
func (s *Store) visiblePost(p Principal, id string, postID int64) (bool, error) {
	return visiblePost(s.db, p, id, postID)
}
func visiblePost(q cardQueryer, p Principal, id string, postID int64) (bool, error) {
	var private bool
	e := q.QueryRow("SELECT private FROM posts WHERE id=? AND card_id=? AND (? OR private=0 OR actor=?)", postID, id, p.Owner, p.ID).Scan(&private)
	if errors.Is(e, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return private, e
}

type Fork struct {
	NextActor string `json:"-"`
	ID        string `json:"id"`
	PostID    int64  `json:"post_id,omitempty"`
	Title     string `json:"title"`
	RequestID string `json:"request_id"`
}

// ForkLink points at a visible relative card. PostID identifies the source
// comment, on the parent card, when this fork was created from a comment.
type ForkLink struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	URL    string `json:"url"`
	PostID int64  `json:"post_id,omitempty"`
}

func postURL(id string, postID int64) string {
	if postID == 0 {
		return "/cards/" + id
	}
	return fmt.Sprintf("/cards/%s?after=%d#post-%d", id, postID-1, postID)
}

// Fork creates an independent, empty inbox discussion. A normal fork inherits
// all source tags, not any newly supplied tags, and never copies source
// content or external links. Private-note forks are owner-only and untagged.
func (s *Store) Fork(p Principal, v Fork) (Card, error) {
	return s.fork(p, v, "", PostMetadata{})
}
func (s *Store) fork(p Principal, v Fork, body string, meta PostMetadata) (Card, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out Card
	if e := s.requireWrite(p); e != nil {
		return out, e
	}
	v.Title = strings.TrimSpace(v.Title)
	if len(v.Title) == 0 || len(v.Title) > 200 || v.PostID < 0 || strings.TrimSpace(v.RequestID) == "" || len(v.RequestID) > 160 {
		return out, ErrInvalid
	}
	src, e := s.get(p, v.ID)
	if e != nil {
		return out, e
	}
	var private bool
	if v.PostID != 0 {
		private, e = s.visiblePost(p, v.ID, v.PostID)
		if e != nil {
			return out, e
		}
		if private && !p.Owner {
			return out, ErrScope
		}
	}
	var id string
	e = s.db.QueryRow("SELECT child_id FROM card_forks WHERE parent_id=? AND COALESCE(post_id,0)=? AND actor=? AND request_id=?", v.ID, v.PostID, p.ID, v.RequestID).Scan(&id)
	if e == nil {
		out, e = s.get(p, id)
		if e == nil {
			e = s.enrich(p, &out)
		}
		return out, e
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return out, e
	}
	if e = s.enrich(p, &src); e != nil {
		return out, e
	}
	id, e = randomID(16)
	if e != nil {
		return out, e
	}
	now := s.stamp()
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	next := v.NextActor
	if next == "" {
		next = NextOwner
	}
	if !nextActorValid(next) {
		return out, ErrInvalid
	}
	if p.Owner && next == NextAssignedAgent {
		return out, ErrConflict
	}
	if _, e = tx.Exec("INSERT INTO cards(id,title,status,namespace,external_id,created,updated,next_actor) VALUES(?,?,?,?,?,?,?,?)", id, v.Title, "inbox", "", "", now, now, next); e != nil {
		return out, e
	}
	if !private {
		for _, t := range src.Tags {
			if strings.HasPrefix(t, "defer:") {
				continue
			}
			if _, e = tx.Exec("INSERT INTO tags VALUES(?,?)", id, t); e != nil {
				return out, e
			}
		}
	}
	if v.NextActor != "" && !p.Owner {
		assignment, e := creationAssignment(tx, p, src.Tags, src.Namespace)
		if e != nil {
			return out, e
		}
		if _, e = tx.Exec("INSERT INTO card_assignments(card_id,agent_id,tag,pending) VALUES(?,?,?,0)", id, assignment.AgentID, assignment.Tag); e != nil {
			return out, e
		}
	}
	if _, e = tx.Exec("INSERT INTO card_forks(child_id,parent_id,post_id,actor,request_id) VALUES(?,?,NULLIF(?,0),?,?)", id, v.ID, v.PostID, p.ID, v.RequestID); e != nil {
		return out, e
	}
	if e = recordChange(tx, id, "card_created", 0, "", ""); e != nil {
		return out, e
	}
	if body != "" {
		meta, refs, _, e := normalizePostMetadata(p, false, "", meta)
		if e != nil {
			return out, e
		}
		intent := ""
		if meta.Kind == CommentAction && v.NextActor != "" && next != NextNone {
			intent = next
		}
		res, e := tx.Exec("INSERT INTO posts(card_id,actor,author,body,private,created,kind,summary_refs,intended_actor,owner_attention) VALUES(?,?,?,?,0,?,?,?,NULLIF(?,''),?)", id, p.ID, p.Name, body, now, meta.Kind, refs, intent, meta.OwnerAttention)
		if e != nil {
			return out, e
		}
		post, e := res.LastInsertId()
		if e != nil {
			return out, e
		}
		if e = putPostLabels(s.queries.WithTx(tx), post, meta.Labels); e != nil {
			return out, e
		}
		if e = recordChange(tx, id, "post_appended", post, "", ""); e != nil {
			return out, e
		}
	}
	actor := ""
	if private {
		actor = owner.ID
	}
	if e = recordChange(tx, v.ID, "fork_linked", v.PostID, actor, id); e != nil {
		return out, e
	}
	if e = tx.Commit(); e != nil {
		return out, e
	}
	out, e = s.get(p, id)
	if e == nil {
		e = s.enrich(p, &out)
	}
	return out, e
}

// Relationships are independently checked against current scopes on both
// ends. The parent comment must also remain visible. No inaccessible titles,
// IDs, or post metadata are returned.
func (s *Store) forkLinks(p Principal, id string) (*ForkLink, []ForkLink, error) {
	var parent *ForkLink
	children := []ForkLink{}
	var parentID string
	var postID int64
	e := s.db.QueryRow("SELECT parent_id,COALESCE(post_id,0) FROM card_forks WHERE child_id=?", id).Scan(&parentID, &postID)
	if e == nil {
		c, err := s.get(p, parentID)
		if err == nil && postID != 0 {
			_, err = s.visiblePost(p, parentID, postID)
		}
		if err == nil {
			parent = &ForkLink{ID: c.ID, Title: c.Title, Status: c.Status, URL: postURL(c.ID, postID), PostID: postID}
		} else if !errors.Is(err, ErrNotFound) {
			return nil, nil, err
		}
	} else if !errors.Is(e, sql.ErrNoRows) {
		return nil, nil, e
	}
	rows, e := s.db.Query("SELECT child_id,COALESCE(post_id,0) FROM card_forks WHERE parent_id=? ORDER BY child_id", id)
	if e != nil {
		return nil, nil, e
	}
	var candidates []ForkLink
	for rows.Next() {
		var l ForkLink
		if e = rows.Scan(&l.ID, &l.PostID); e != nil {
			rows.Close()
			return nil, nil, e
		}
		candidates = append(candidates, l)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, nil, e
	}
	for _, l := range candidates {
		c, err := s.get(p, l.ID)
		if err == nil && l.PostID != 0 {
			_, err = s.visiblePost(p, id, l.PostID)
		}
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		l.Title = c.Title
		l.Status = c.Status
		l.URL = "/cards/" + l.ID
		children = append(children, l)
	}
	return parent, children, nil
}
