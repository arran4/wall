package wall

import (
	"net/http"
	"strconv"
)

type discussionPostView struct {
	Post                      Post
	CardID, CSRF, OriginToken string
}

func newDiscussionPostView(post Post, cardID, csrf, origin string) discussionPostView {
	return discussionPostView{post, cardID, csrf, origin}
}
func (v discussionPostView) OriginURL(raw string) string { return originURL(raw, v.OriginToken) }

func formPostMetadata(r *http.Request) PostMetadata {
	done := r.FormValue("post_done") == "1"
	return PostMetadata{Kind: r.FormValue("post_kind"), Done: &done, ResolutionEvidence: r.FormValue("post_evidence")}
}
func (a *App) postKind(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	postID, e := strconv.ParseInt(r.PathValue("post"), 10, 64)
	if e != nil || postID <= 0 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if e = a.store.ClassifyComment(owner, id, postID, r.FormValue("expected_kind"), r.FormValue("kind")); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(id)
	http.Redirect(w, r, postURL(id, postID), http.StatusSeeOther)
}
