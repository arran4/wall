package wall

import (
	"context"
	"database/sql"
	"errors"

	"github.com/arran4/wall/internal/db/sqlc"
)

// foldScope is the same authorized, bounded thread used to render a page.
// Parent previews must not consider comments after the fork source.
type foldScope struct {
	principal      Principal
	cardID         string
	throughID      int64
	throughCreated *int64
}

func (f foldScope) where() (string, []any) {
	q := "card_id=? AND (? OR private=0 OR actor=?)"
	args := []any{f.cardID, f.principal.Owner, f.principal.ID}
	if f.throughID != 0 {
		q += " AND id<=?"
		args = append(args, f.throughID)
	}
	if f.throughCreated != nil {
		q += " AND created<=?"
		args = append(args, *f.throughCreated)
	}
	return q, args
}

func userComment(p Post) bool {
	return !p.AttentionPending && (p.Actor == owner.ID || p.Kind == CommentSummary)
}

// Agent information becomes historical when another visible comment follows.
// Unresolved actions and legacy agent comments retain their explicit state.
func agentFolded(p Post, hasLater bool) bool {
	return p.Presented && !p.AttentionPending && (p.Done || p.Kind == CommentInformation && hasLater)
}

// foldBoundary finds the nearest *visible agent* outside this page. A user
// run may straddle the page boundary; no content or attachment rows from
// outside the page are loaded. The right boundary needs its own recency test.
func (s *Store) foldBoundary(scope foldScope, id int64, before bool) (bool, error) {
	q, args := scope.where()
	operator, order := ">", "ASC"
	if before {
		operator, order = "<", "DESC"
	}
	var post Post
	var pending bool
	e := s.db.QueryRow("SELECT id,kind,EXISTS(SELECT 1 FROM post_done d WHERE d.post_id=posts.id),owner_attention=1 AND owner_attention_ack=0, EXISTS(SELECT 1 FROM post_presentations pp WHERE pp.post_id=posts.id AND pp.actor=?) FROM posts WHERE "+q+" AND id"+operator+"? AND ((actor<>? AND kind<>?) OR (? AND owner_attention=1 AND owner_attention_ack=0)) ORDER BY id "+order+" LIMIT 1", append([]any{scope.principal.ID}, append(args, id, owner.ID, CommentSummary, scope.principal.Owner)...)...).Scan(&post.ID, &post.Kind, &post.Done, &pending, &post.Presented)
	if errors.Is(e, sql.ErrNoRows) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	post.AttentionPending = scope.principal.Owner && pending
	if before {
		return agentFolded(post, true), nil
	}
	later, e := s.foldHasLater(scope, post.ID)
	return agentFolded(post, later), e
}

func (s *Store) foldHasLater(scope foldScope, id int64) (bool, error) {
	q, args := scope.where()
	var later bool
	e := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM posts WHERE "+q+" AND id>?)", append(args, id)...).Scan(&later)
	return later, e
}

// projectPostFolds changes presentation only. Compute final agent folds first,
// then apply those immutable boundary decisions to each maximal user run.
func (s *Store) projectPostFolds(scope foldScope, posts []Post) error {
	if len(posts) == 0 {
		return nil
	}
	later, e := s.foldHasLater(scope, posts[len(posts)-1].ID)
	if e != nil {
		return e
	}
	presentedIDs, e := s.queries.ListPostPresentationsInRange(context.Background(), sqlc.ListPostPresentationsInRangeParams{
		CardID: scope.cardID, Actor: scope.principal.ID, FirstID: posts[0].ID, LastID: posts[len(posts)-1].ID,
	})
	if e != nil {
		return e
	}
	presented := make(map[int64]bool, len(presentedIDs))
	for _, id := range presentedIDs {
		presented[id] = true
	}
	for i := range posts {
		posts[i].Presented = presented[posts[i].ID]
		if userComment(posts[i]) {
			posts[i].Folded = posts[i].Presented && posts[i].Done
			continue
		}
		posts[i].Folded = agentFolded(posts[i], i < len(posts)-1 || later)
	}
	for start := 0; start < len(posts); {
		if !userComment(posts[start]) {
			start++
			continue
		}
		end := start + 1
		for end < len(posts) && userComment(posts[end]) {
			end++
		}
		left, right := false, false
		if start > 0 {
			left = posts[start-1].Folded
		} else {
			left, e = s.foldBoundary(scope, posts[start].ID, true)
			if e != nil {
				return e
			}
		}
		if end < len(posts) {
			right = posts[end].Folded
		} else if later {
			right, e = s.foldBoundary(scope, posts[end-1].ID, false)
			if e != nil {
				return e
			}
		}
		if left && right {
			for i := start; i < end; i++ {
				// A real outstanding action remains visible regardless of its neighbors.
				if posts[i].Presented && !posts[i].Done && posts[i].Kind != CommentAction {
					posts[i].Folded = true
					posts[i].HistoryFold = true
				}
			}
		}
		start = end
	}
	return nil
}
