package wall

import (
	"fmt"
	"net/http"
	"strconv"
)

type discussionPostView struct {
	Post                      Post
	CardID, CSRF, OriginToken string
	DiscussionAfter           int64
}

func newDiscussionPostView(post Post, cardID, csrf, origin string, after int64) discussionPostView {
	return discussionPostView{post, cardID, csrf, origin, after}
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
	return PostMetadata{Kind: r.FormValue("post_kind"), Labels: splitTags(r.FormValue("post_labels")), Done: &done, ResolutionEvidence: r.FormValue("post_evidence")}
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
