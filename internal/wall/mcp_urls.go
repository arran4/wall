package wall

import "net/url"

// Only call with IDs returned by an authorized store lookup or successful
// operation. Construct navigation links from Wall's validated configured
// origin, never from arbitrary URLs supplied in a mutation.
func (a *App) cardCanonicalURL(id string) string {
	if id == "" {
		return ""
	}
	return a.cfg.BaseURL + "/cards/" + url.PathEscape(id)
}

// postURL is the application's exact comment navigation helper. It may need
// a pagination parameter; only the card URL identifies the workstream.
func (a *App) postCanonicalURL(cardID string, postID int64) string {
	if cardID == "" || postID <= 0 {
		return ""
	}
	return a.cfg.BaseURL + postURL(url.PathEscape(cardID), postID)
}
func (a *App) postURLs(cardID string, post *Post) {
	post.CardURL = a.cardCanonicalURL(cardID)
	post.PostURL = a.postCanonicalURL(cardID, post.ID)
}
func (a *App) resourceURLs(page *ResourcesPage) {
	for i := range page.Resources {
		r := &page.Resources[i]
		r.CardURL = a.cardCanonicalURL(r.CardID)
		for _, o := range []*ResourceObservation{r.Latest, r.Verified} {
			if o != nil {
				o.CardID = r.CardID
				o.CardURL = r.CardURL
			}
		}
	}
}
