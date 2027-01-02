package wall

import (
	"database/sql"
	"strings"
)

// Rapid completion is deliberately narrower than the general comment
// resolution editor: only one public, still-open, explicitly owner-addressed
// action is eligible. It uses the same resolution writer/history and change
// feed as the normal editor inside the guarded Options transaction.
func (s *Store) completeSelectedOwnerAction(tx *sql.Tx, card Card, postID int64) error {
	if terminalStatus(card.Status) || card.Status == "hold" {
		return ErrConflict
	}
	var eligible bool
	e := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM posts p LEFT JOIN post_done d ON d.post_id=p.id WHERE p.id=? AND p.card_id=? AND p.kind='action' AND p.intended_actor='owner' AND p.private=0 AND d.post_id IS NULL)`, postID, card.ID).Scan(&eligible)
	if e != nil {
		return e
	}
	if !eligible {
		return ErrConflict
	}
	changed, e := writePostResolutionOutcome(tx, owner, postID, true, s.stamp(), "", "completed", 0)
	if e != nil {
		return e
	}
	if !changed {
		return ErrConflict
	}
	if e = recordChange(tx, card.ID, "post_resolved", postID, "", ""); e != nil {
		return e
	}
	return s.applyCommentRouting(tx, owner, card.ID)
}

type rapidOwnerAction struct {
	ID      int64
	Excerpt string
}

// Render only actions on the actual discussion page. Do not present hidden
// earlier/later-page actions or infer ownership from arbitrary prose.
func (d pageData) RapidOwnerActions() []rapidOwnerAction {
	if d.CardTab != "discussion" || terminalStatus(d.Card.Status) || d.Card.Status == "hold" {
		return nil
	}
	var out []rapidOwnerAction
	for _, post := range d.Posts {
		if post.Private || post.Done || post.Kind != CommentAction || post.IntendedActor != NextOwner {
			continue
		}
		excerpt := []rune(strings.Join(strings.Fields(post.Body), " "))
		if len(excerpt) > 120 {
			excerpt = append(excerpt[:117], '…')
		}
		if len(excerpt) == 0 {
			excerpt = []rune("(Attachment-only action)")
		}
		out = append(out, rapidOwnerAction{post.ID, string(excerpt)})
	}
	return out
}
func (d pageData) RapidNoticeCount() int {
	if d.AttentionPostIDs == "" || d.CardTab != "discussion" {
		return 0
	}
	return len(strings.Split(d.AttentionPostIDs, ","))
}
