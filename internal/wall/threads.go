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
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.requireWrite(p); e != nil {
		return e
	}
	if _, e := s.get(p, cardID); e != nil {
		return e
	}
	private, e := s.visiblePost(p, cardID, postID)
	if e != nil {
		return e
	}
	actor := ""
	if private {
		if e = s.db.QueryRow("SELECT actor FROM posts WHERE id=?", postID).Scan(&actor); e != nil {
			return e
		}
	}
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var kind string
	if e = tx.QueryRow("SELECT kind FROM posts WHERE id=?", postID).Scan(&kind); e != nil {
		return e
	}
	if kind == CommentInformation || kind == CommentSummary {
		return fmt.Errorf("%w: informational comments are not completed tasks", ErrInvalid)
	}
	evidence = strings.TrimSpace(evidence)
	if len(evidence) > 2000 || (kind == CommentAction && done && !p.Owner && evidence == "") {
		return fmt.Errorf("%w: verified completion evidence is required", ErrInvalid)
	}
	changed, e := writePostResolution(tx, p, postID, done, s.stamp(), evidence)
	if e != nil {
		return e
	}
	if changed {
		if e = recordChange(tx, cardID, "post_resolved", postID, actor, ""); e != nil {
			return e
		}
		if !private {
			if kind == CommentAction || (kind == CommentLegacy && done) {
				if e = s.applyCommentAggregate(tx, p, cardID); e != nil {
					return e
				}
			}
		}
	}
	return tx.Commit()
}

// visiblePost checks the post belongs to the supplied card and is visible.
// Caller has already checked card access and holds the store lock.
func (s *Store) visiblePost(p Principal, id string, postID int64) (bool, error) {
	var private bool
	e := s.db.QueryRow("SELECT private FROM posts WHERE id=? AND card_id=? AND (? OR private=0 OR actor=?)", postID, id, p.Owner, p.ID).Scan(&private)
	if errors.Is(e, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return private, e
}

type Fork struct {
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
	if _, e = tx.Exec("INSERT INTO cards(id,title,status,link,namespace,external_id,created,updated,defer_until) VALUES(?,?,?,?,?,?,?,?,?)", id, v.Title, "inbox", "", "", "", now, now, 0); e != nil {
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
	if _, e = tx.Exec("INSERT INTO card_forks(child_id,parent_id,post_id,actor,request_id) VALUES(?,?,NULLIF(?,0),?,?)", id, v.ID, v.PostID, p.ID, v.RequestID); e != nil {
		return out, e
	}
	if e = recordChange(tx, id, "card_created", 0, "", ""); e != nil {
		return out, e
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
			parent = &ForkLink{ID: c.ID, Title: c.Title, URL: postURL(c.ID, postID), PostID: postID}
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
		l.URL = "/cards/" + l.ID
		children = append(children, l)
	}
	return parent, children, nil
}
