package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
)

// ParentContext is a read-only, bounded window of the original parent thread.
// It uses the original post IDs and attachment references, never copies rows.
type ParentContext struct {
	ChildID    string
	ChildTitle string
	Parent     ForkLink
	Posts      []Post
	Before     int64
}

const parentContextLimit = 20

func (s *Store) ParentContext(p Principal, childID string, before int64, limit int) (ParentContext, error) {
	if before < 0 || limit < 1 || limit > 100 {
		return ParentContext{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	child, e := s.get(p, childID)
	if e != nil {
		return ParentContext{}, e
	}
	var parentID string
	var sourcePost int64
	e = s.db.QueryRow("SELECT parent_id,COALESCE(post_id,0) FROM card_forks WHERE child_id=?", childID).Scan(&parentID, &sourcePost)
	if errors.Is(e, sql.ErrNoRows) {
		return ParentContext{}, ErrNotFound
	}
	if e != nil {
		return ParentContext{}, e
	}
	parent, e := s.get(p, parentID)
	if e != nil {
		return ParentContext{}, e
	}
	if sourcePost != 0 {
		if _, e = s.visiblePost(p, parentID, sourcePost); e != nil {
			return ParentContext{}, e
		}
	}
	out := ParentContext{ChildID: child.ID, ChildTitle: child.Title, Parent: ForkLink{ID: parent.ID, Title: parent.Title, Status: parent.Status, URL: postURL(parent.ID, sourcePost), PostID: sourcePost}}
	// At a specific comment fork, the source ID is the exact upper bound.
	// Whole-card forks have no stored source ID; use the child's creation
	// timestamp, without guessing a later parent boundary.
	q := "SELECT " + visiblePostColumns + " FROM posts WHERE card_id=? AND (? OR private=0 OR actor=?)"
	args := []any{parentID, p.Owner, p.ID}
	if sourcePost != 0 {
		q += " AND id<=?"
		args = append(args, sourcePost)
	} else {
		q += " AND created<=?"
		args = append(args, child.Created)
	}
	if before != 0 {
		q += " AND id<?"
		args = append(args, before)
	}
	rows, e := s.db.Query(q+" ORDER BY id DESC LIMIT ?", append(args, limit+1)...)
	if e != nil {
		return ParentContext{}, e
	}
	out.Posts, e = scanVisiblePosts(rows)
	if e != nil {
		return ParentContext{}, e
	}
	if len(out.Posts) > limit {
		out.Posts = out.Posts[:limit]
		out.Before = out.Posts[len(out.Posts)-1].ID
	}
	slices.Reverse(out.Posts)
	if e = s.decorateVisiblePosts(parentID, out.Posts, 0); e != nil {
		return ParentContext{}, e
	}
	return out, nil
}

func (a *App) parentContext(w http.ResponseWriter, r *http.Request, s Session) {
	var before int64
	if raw := r.URL.Query().Get("before"); raw != "" {
		var e error
		before, e = strconv.ParseInt(raw, 10, 64)
		if e != nil || before < 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	ctx, e := a.store.ParentContext(owner, r.PathValue("id"), before, parentContextLimit)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	d := pageData{Title: fmt.Sprintf("Parent context: %s", ctx.Parent.Title), View: "parent-context", CSRF: s.CSRF, ParentContext: &ctx}
	if o, e := parseQueueOrigin(r.URL.Query().Get("origin")); e == nil {
		d.OriginToken = o.token()
	}
	// No Card or ReadThrough is supplied; this read-only route never invokes
	// the normal card-opening read-watermark behavior.
	a.draw(w, r, d)
}
