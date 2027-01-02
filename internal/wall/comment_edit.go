package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

var errCommentSeen = fmt.Errorf("%w: agent already saw comment", ErrConflict)

// Exposing an actual body is stronger than a mutable read cursor. Record the
// exact returned page within its SQL snapshot before giving it to an agent.
func lockExposedComments(tx *sql.Tx, p Principal, posts []Post, stamp int64) (bool, error) {
	changed := false
	for _, post := range posts {
		if post.Actor != "owner" || post.Private {
			continue
		}
		res, e := tx.Exec("UPDATE owner_comment_edits SET agent_seen_ms=?,agent_seen_by=? WHERE post_id=? AND agent_seen_ms IS NULL", stamp, p.ID, post.ID)
		if e != nil {
			return false, e
		}
		n, e := res.RowsAffected()
		if e != nil {
			return false, e
		}
		changed = changed || n != 0
	}
	return changed, nil
}

func (s *Store) editOwnerComment(p Principal, id string, postID, revision int64, body string) error {
	if !p.Owner {
		return ErrScope
	}
	if postID < 1 || revision < 1 {
		return ErrInvalid
	}
	body = strings.TrimSpace(body)
	if e := s.validatePostText(body); e != nil {
		return e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = getCard(tx, p, id); e != nil {
		return e
	}
	var old string
	var current int64
	var seen sql.NullInt64
	// Do not rewrite CLI receipts or externally submitted evidence.
	e = tx.QueryRow(`SELECT p.body,e.body_revision,e.agent_seen_ms FROM posts p JOIN owner_comment_edits e ON e.post_id=p.id
         WHERE p.id=? AND p.card_id=? AND p.actor='owner' AND p.private=0 AND p.kind<>'summary'
         AND NOT EXISTS(SELECT 1 FROM owner_cli_posts WHERE post_id=p.id)
         AND NOT EXISTS(SELECT 1 FROM post_response_events WHERE response_post_id=p.id)
         AND NOT EXISTS(SELECT 1 FROM job_upload_grants WHERE post_id=p.id)`, postID, id).Scan(&old, &current, &seen)
	if errors.Is(e, sql.ErrNoRows) {
		return ErrConflict
	}
	if e != nil {
		return e
	}
	// A lost successful response can be retried without a second mutation.
	if current == revision+1 && old == body {
		return nil
	}
	if seen.Valid {
		return errCommentSeen
	}
	if current != revision {
		return ErrConflict
	}
	if old == body {
		return nil
	}
	if body == "" {
		var attached bool
		if e = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM attachments WHERE post_id=?)", postID).Scan(&attached); e != nil {
			return e
		}
		if !attached {
			return ErrInvalid
		}
	}
	r, e := tx.Exec("UPDATE owner_comment_edits SET body_revision=body_revision+1,edited_ms=? WHERE post_id=? AND body_revision=? AND agent_seen_ms IS NULL", s.stamp(), postID, revision)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrConflict
	}
	if _, e = tx.Exec("UPDATE posts SET body=? WHERE id=?", body, postID); e != nil {
		return e
	}
	if e = recordChange(tx, id, "card_updated", postID, "", ""); e != nil {
		return e
	}
	return tx.Commit()
}
func (a *App) postEdit(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	postID, e := strconv.ParseInt(r.PathValue("post"), 10, 64)
	rev, er := strconv.ParseInt(r.FormValue("body_revision"), 10, 64)
	after, ae := discussionAfter(r)
	if e != nil || er != nil || ae != nil || postID < 1 || after >= postID {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	e = a.store.editOwnerComment(owner, id, postID, rev, r.FormValue("body"))
	if errors.Is(e, errCommentSeen) {
		a.browserError(w, r, http.StatusConflict, "An agent has already seen this comment. Your edit was not saved; post a new correction reply instead.")
		return
	}
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(id)
	http.Redirect(w, r, discussionPageURL(id, after, fmt.Sprintf("post-%d", postID)), http.StatusSeeOther)
}

// Called with the store lock held. For agent views, process the body snapshot
// and durable exposure markers together; a competing external writer causes
// SQLite to reject the snapshot upgrade instead of returning stale text.
func (s *Store) scanExposedPosts(p Principal, id string, limit int, query string, args ...any) ([]Post, int64, bool, error) {
	if p.Owner {
		rows, e := s.db.Query(query, args...)
		if e != nil {
			return nil, 0, false, e
		}
		posts, cursor, e := scanVisiblePosts(rows, p, limit)
		return posts, cursor, false, e
	}
	tx, e := s.db.Begin()
	if e != nil {
		return nil, 0, false, e
	}
	defer tx.Rollback()
	if _, e = getCard(tx, p, id); e != nil {
		return nil, 0, false, e
	}
	rows, e := tx.Query(query, args...)
	if e != nil {
		return nil, 0, false, e
	}
	posts, cursor, e := scanVisiblePosts(rows, p, limit)
	if e != nil {
		return nil, 0, false, e
	}
	changed, e := lockExposedComments(tx, p, posts, s.stamp())
	if e != nil {
		return nil, 0, false, e
	}
	if e = tx.Commit(); e != nil {
		return nil, 0, false, e
	}
	return posts, cursor, changed, nil
}
