package wall

import (
	"context"
	"github.com/arran4/wall/internal/db/sqlc"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

func putPostLabels(q *sqlc.Queries, pid int64, labels []string) error {
	for _, name := range labels {
		if e := q.InsertPostLabel(context.Background(), sqlc.InsertPostLabelParams{PostID: pid, Label: name}); e != nil {
			return e
		}
	}
	return nil
}

type PostLabelUpdate struct {
	ID             string   `json:"id"`
	PostID         int64    `json:"post_id"`
	Labels         []string `json:"labels"`
	ExpectedLabels []string `json:"expected_labels"`
	EventID        string   `json:"event_id"`
}
type PostLabelReceipt struct {
	Labels       []string `json:"labels"`
	PostID       int64    `json:"post_id"`
	CardRevision int64    `json:"card_revision"`
	CardURL      string   `json:"card_url,omitempty"`
	PostURL      string   `json:"post_url,omitempty"`
}

func (s *Store) SetPostLabels(p Principal, v PostLabelUpdate) (PostLabelReceipt, error) {
	var out PostLabelReceipt
	if v.PostID <= 0 || (!p.Owner && v.EventID == "") || v.Labels == nil || v.ExpectedLabels == nil {
		return out, ErrInvalid
	}
	labels, e := tagsValid(v.Labels)
	if e != nil {
		return out, e
	}
	expected, e := tagsValid(v.ExpectedLabels)
	if e != nil {
		return out, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	card, e := getCard(tx, p, v.ID)
	if e != nil {
		return out, e
	}
	if e = requireWrite(tx, p); e != nil {
		return out, e
	}
	private, e := visiblePost(tx, p, v.ID, v.PostID)
	if e != nil {
		return out, e
	}
	var author string
	if e = tx.QueryRow("SELECT actor FROM posts WHERE id=? AND card_id=?", v.PostID, v.ID).Scan(&author); e != nil {
		return out, e
	}
	if !p.Owner && author != p.ID {
		return out, ErrScope
	}
	digest, e := mutationDigest(v.EventID, struct {
		PostID           int64
		Labels, Expected []string
	}{v.PostID, labels, expected})
	if e != nil {
		return out, e
	}
	if found, e := lookupMutation(tx, p, v.ID, "post_labels", v.EventID, digest, &out); found || e != nil {
		return out, e
	}
	q := s.queries.WithTx(tx)
	current, e := q.ListPostLabels(context.Background(), v.PostID)
	if e != nil {
		return out, e
	}
	if !slices.Equal(current, expected) {
		return out, ErrConflict
	}
	if !slices.Equal(current, labels) {
		if e = q.DeletePostLabels(context.Background(), v.PostID); e != nil {
			return out, e
		}
		if e = putPostLabels(q, v.PostID, labels); e != nil {
			return out, e
		}
		visibleActor := ""
		if private {
			visibleActor = author
		} else {
			if _, e = tx.Exec("UPDATE cards SET revision=revision+1,updated=? WHERE id=?", s.stamp(), v.ID); e != nil {
				return out, e
			}
			card.Revision++
		}
		if e = recordChange(tx, v.ID, "card_updated", v.PostID, visibleActor, ""); e != nil {
			return out, e
		}
	}
	out = PostLabelReceipt{Labels: labels, PostID: v.PostID, CardRevision: card.Revision}
	if e = recordMutation(tx, p, v.ID, "post_labels", v.EventID, digest, out); e != nil {
		return out, e
	}
	return out, tx.Commit()
}
func (a *App) postLabels(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	pid, e := strconv.ParseInt(r.PathValue("post"), 10, 64)
	if e != nil || pid <= 0 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	after, e := discussionAfter(r)
	if e != nil || after >= pid {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	labels := splitTags(r.FormValue("post_labels"))
	if labels == nil {
		labels = []string{}
	}
	expected := splitTags(r.FormValue("expected_post_labels"))
	if expected == nil {
		expected = []string{}
	}
	if !r.PostForm.Has("expected_post_labels") {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if _, e = a.store.SetPostLabels(owner, PostLabelUpdate{ID: id, PostID: pid, Labels: labels, ExpectedLabels: expected}); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(id)
	http.Redirect(w, r, discussionPageURL(id, after, "post-"+strconv.FormatInt(pid, 10)), http.StatusSeeOther)
}

// The compound expression matches labels on one visible comment. Negating
// Post.Label(x) instead tests that no visible comment has that label.
func compilePostLabelQuery(p Principal, value string, compound bool) (string, []any, error) {
	var tokens []queryToken
	var e error
	if compound {
		tokens, e = tokenizeTagQuery(value)
	} else {
		tokens = []queryToken{{text: value, quoted: true}}
	}
	if e != nil || len(tokens) == 0 {
		return "", nil, ErrInvalid
	}
	parser := newSQLQueryParser(tokens, func(parser *tagQueryParser, t queryToken) (string, error) {
		if !tagRE.MatchString(t.text) || strings.HasPrefix(t.text, "defer:") {
			return "", ErrInvalid
		}
		parser.args = append(parser.args, t.text)
		return "EXISTS(SELECT 1 FROM post_labels l WHERE l.post_id=comment.id AND l.label=?)", nil
	})
	expr, e := parser.or(0)
	if e != nil || parser.i != len(tokens) {
		return "", nil, ErrInvalid
	}
	return "EXISTS(SELECT 1 FROM posts comment WHERE comment.card_id=c.id AND (? OR comment.private=0 OR comment.actor=?) AND " + expr + ")", append([]any{p.Owner, p.ID}, parser.args...), nil
}
func (s *Store) postLabelCatalog() ([]string, error) {
	return s.queries.GetPostLabelCatalog(context.Background())
}
