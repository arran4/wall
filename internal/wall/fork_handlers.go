package wall

import (
	"errors"
	"net/http"
	"strconv"
)

// A native form page is the same fork action without JavaScript. It validates
// the source just like the POST handler.
func (a *App) forkPage(w http.ResponseWriter, r *http.Request, s Session) {
	var postID int64
	if v := r.URL.Query().Get("post_id"); v != "" {
		var e error
		postID, e = strconv.ParseInt(v, 10, 64)
		if e != nil || postID < 0 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	a.drawForkForm(w, r, s, r.PathValue("id"), postID, "", nil)
}

func (s *Store) forkSource(p Principal, id string, postID int64) (Card, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, e := s.get(p, id)
	if e != nil || postID == 0 {
		return c, false, e
	}
	private, e := s.visiblePost(p, id, postID)
	return c, private, e
}

func (a *App) drawForkForm(w http.ResponseWriter, r *http.Request, s Session, id string, postID int64, title string, failure error) {
	c, private, e := a.store.forkSource(owner, id, postID)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	d := pageData{Title: "Fork discussion", View: "fork", CSRF: s.CSRF, Card: c, ForkPostID: postID, ForkPrivate: private, ForkCancelURL: postURL(id, postID), ForkTitle: title}
	token := r.URL.Query().Get("origin")
	if token == "" {
		token = r.PostForm.Get("origin")
	}
	if o, e := parseQueueOrigin(token); e == nil {
		d.OriginToken = o.token()
		d.ForkCancelURL = originURL(d.ForkCancelURL, d.OriginToken)
	}
	if failure != nil {
		if !errors.Is(failure, ErrInvalid) {
			a.browserFail(w, r, failure)
			return
		}
		d.Error = "Enter a discussion title between 1 and 200 characters."
		a.drawStatus(w, r, d, http.StatusBadRequest)
		return
	}
	a.draw(w, r, d)
}
