package wall

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type discussionPostView struct {
	Post                      Post
	CardID, CSRF, OriginToken string
	DiscussionAfter           int64
	Timezone                  *time.Location
	ExternalLinkMode          string
}

func newDiscussionPostView(post Post, cardID, csrf, origin string, after int64, zone *time.Location, mode string) discussionPostView {
	return discussionPostView{post, cardID, csrf, origin, after, zone, mode}
}
func (v discussionPostView) OriginURL(raw string) string { return originURL(raw, v.OriginToken) }

// A mutation returns to the view from which it was submitted. Its cursor is
// independent of the per-post permalink, which intentionally starts at a post.
func discussionAfter(r *http.Request) (int64, error) {
	values := r.PostForm["discussion_after"]
	if len(values) == 0 {
		return 0, nil
	}
	if len(values) != 1 {
		return 0, ErrInvalid
	}
	after, e := strconv.ParseInt(values[0], 10, 64)
	if e != nil || after < 0 {
		return 0, ErrInvalid
	}
	return after, nil
}
func discussionPageURL(id string, after int64, anchor string) string {
	url := "/cards/" + id
	if after > 0 {
		url += "?after=" + strconv.FormatInt(after, 10)
	}
	if anchor != "" {
		url += "#" + anchor
	}
	return url
}

func formPostMetadata(r *http.Request) PostMetadata {
	done := r.FormValue("post_done") == "1"
	meta := PostMetadata{Kind: r.FormValue("post_kind"), Labels: splitTags(r.FormValue("post_labels")), Done: &done, ResolutionEvidence: r.FormValue("post_evidence"), SupersedeReason: r.FormValue("supersede_reason")}
	if raw := strings.TrimSpace(r.FormValue("supersedes_post_ids")); raw != "" {
		// Choosing a replacement explicitly means this reply is a new action,
		// including when JavaScript is disabled and the role editor is hidden.
		meta.Kind = CommentAction
		for _, token := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
			n, e := strconv.ParseInt(token, 10, 64)
			if e != nil {
				n = -1
			}
			meta.SupersedesPostIDs = append(meta.SupersedesPostIDs, n)
		}
		if len(meta.SupersedesPostIDs) == 0 {
			meta.SupersedesPostIDs = []int64{-1}
		}
	}
	return meta
}
func (a *App) postKind(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	postID, e := strconv.ParseInt(r.PathValue("post"), 10, 64)
	if e != nil || postID <= 0 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	after, e := discussionAfter(r)
	if e != nil || after >= postID {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if e = a.store.ClassifyComment(owner, id, postID, r.FormValue("expected_kind"), r.FormValue("kind")); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(id)
	http.Redirect(w, r, discussionPageURL(id, after, fmt.Sprintf("post-%d", postID)), http.StatusSeeOther)
}

// Replacement choices are read-only and bounded; the existing resolution
// transaction revalidates the selected newer unresolved action on submit.
type replacementChoice struct {
	ID, Created     int64
	Author, Excerpt string
}
type replacementView struct {
	CardID                                      string
	PostID, DiscussionAfter, Before, NextBefore int64
	Choices                                     []replacementChoice
	OriginToken                                 string
}

func (v replacementView) OriginURL(raw string) string { return originURL(raw, v.OriginToken) }
func (v replacementView) PageURL(before int64) string {
	return v.OriginURL(fmt.Sprintf("/cards/%s/posts/%d/replacement?discussion_after=%d&before=%d", v.CardID, v.PostID, v.DiscussionAfter, before))
}

func (s *Store) replacementChoices(p Principal, id string, postID, before int64) ([]replacementChoice, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !p.Owner {
		return nil, 0, ErrScope
	}
	if _, e := getCard(s.db, p, id); e != nil {
		return nil, 0, e
	}
	var valid bool
	if e := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM posts p LEFT JOIN post_done d ON d.post_id=p.id WHERE p.card_id=? AND p.id=? AND p.private=0 AND p.kind IN ('legacy','action') AND d.post_id IS NULL)", id, postID).Scan(&valid); e != nil {
		return nil, 0, e
	}
	if !valid {
		return nil, 0, ErrConflict
	}
	const limit = 50
	rows, e := s.db.Query("SELECT p.id,p.created,p.actor,p.author,substr(p.body,1,180) FROM posts p LEFT JOIN post_done d ON d.post_id=p.id WHERE p.card_id=? AND p.id>? AND (?=0 OR p.id<?) AND p.private=0 AND p.kind='action' AND d.post_id IS NULL ORDER BY p.id DESC LIMIT ?", id, postID, before, before, limit+1)
	if e != nil {
		return nil, 0, e
	}
	type candidate struct {
		replacementChoice
		actor string
	}
	var out []candidate
	for rows.Next() {
		var c candidate
		if e = rows.Scan(&c.ID, &c.Created, &c.actor, &c.Author, &c.Excerpt); e != nil {
			rows.Close()
			return nil, 0, e
		}
		out = append(out, c)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, 0, e
	}
	var next int64
	if len(out) > limit {
		out = out[:limit]
		next = out[len(out)-1].ID
	}
	choices := make([]replacementChoice, 0, len(out))
	for _, c := range out {
		c.Author, e = canonicalAgentLabel(s.db, c.actor, c.Author)
		if e != nil {
			return nil, 0, e
		}
		c.Excerpt = strings.Join(strings.Fields(c.Excerpt), " ")
		if c.Excerpt == "" {
			c.Excerpt = "(Attachment-only action)"
		}
		choices = append(choices, c.replacementChoice)
	}
	return choices, next, nil
}

func (a *App) replacementPage(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	postID, e := strconv.ParseInt(r.PathValue("post"), 10, 64)
	if e != nil || postID <= 0 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	parse := func(k string) (int64, error) {
		raw := r.URL.Query().Get(k)
		if raw == "" {
			return 0, nil
		}
		v, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || v < 0 {
			return 0, ErrInvalid
		}
		return v, nil
	}
	after, e := parse("discussion_after")
	if e != nil || after >= postID {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	before, e := parse("before")
	if e != nil || before > 0 && before <= postID {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	choices, next, e := a.store.replacementChoices(owner, id, postID, before)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	origin := r.URL.Query().Get("origin")
	if origin != "" {
		if _, e := parseQueueOrigin(origin); e != nil {
			origin = ""
		}
	}
	v := replacementView{CardID: id, PostID: postID, DiscussionAfter: after, Before: before, NextBefore: next, Choices: choices, OriginToken: origin}
	a.draw(w, r, pageData{View: "replacement", Title: "Supersede comment", CSRF: s.CSRF, Replacement: &v})
}

// List bounded suggestions for the reply editor independently of the current
// discussion page. Older IDs can be entered manually and are revalidated in
// the transaction. Do not expose private or resolved comments.
func (s *Store) supersedeReplyChoices(p Principal, id string) ([]replacementChoice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !p.Owner {
		return nil, ErrScope
	}
	if _, e := s.get(p, id); e != nil {
		return nil, e
	}
	rows, e := s.db.Query("SELECT p.id,p.created,p.author,substr(p.body,1,140) FROM posts p LEFT JOIN post_done d ON d.post_id=p.id WHERE p.card_id=? AND p.private=0 AND p.kind='action' AND d.post_id IS NULL ORDER BY p.id DESC LIMIT 50", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var choices []replacementChoice
	for rows.Next() {
		var c replacementChoice
		if e = rows.Scan(&c.ID, &c.Created, &c.Author, &c.Excerpt); e != nil {
			return nil, e
		}
		c.Excerpt = strings.Join(strings.Fields(c.Excerpt), " ")
		if c.Excerpt == "" {
			c.Excerpt = "(Attachment-only action)"
		}
		choices = append(choices, c)
	}
	return choices, rows.Err()
}
