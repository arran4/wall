package wall

import "net/http"

const navStay = "stay"
const navPrev = "previous"
const navNext = "next"
const navBack = "back"
const navTop = "top"
const navBottom = "bottom"

func validPostCommitNavigation(raw string) bool {
	switch raw {
	case "", navStay, navPrev, navNext, navBack, navTop, navBottom:
		return true
	default:
		return false
	}
}

func (d pageData) SelectedReplyNavigation() string {
	if d.ReplyNavigation != "" && validPostCommitNavigation(d.ReplyNavigation) {
		return d.ReplyNavigation
	}
	return navStay
}

// Resolve only after the mutation returned a committed or idempotent replay
// receipt. It is a read-only query using the captured exact card context.
// Missing, malformed, foreign-card or unavailable previous contexts stay put.
// Next with a valid context and no next candidate returns to that same search.
func (a *App) postCommitDestination(id, token, direction, stay string) (string, string) {
	o, e := parseQueueOrigin(token)
	if e != nil || o.ID != id {
		return stay, navStay
	}
	stay = originURL(stay, token)
	switch direction {
	case navBack:
		return o.BackURL(), navBack
	case navTop, navBottom:
		card, err := a.store.extremeQueueCard(owner, o, direction == navBottom)
		if err == nil {
			if card.ID == "" {
				return o.BackURL(), navBack
			}
			if card.ID == id {
				return originURL(stay, o.forCard(card).token()), navStay
			}
			return originCardURL(card, o), direction
		}
	case navPrev, navNext:
		card, e := a.store.adjacentQueueCard(owner, o, direction == navPrev)
		if e == nil && card.ID != "" && card.ID != id {
			return originCardURL(card, o), direction
		}
		if e == nil && direction == navNext {
			return o.BackURL(), navBack
		}
	}
	return stay, navStay
}

func validReplyNavigation(r *http.Request) bool {
	return len(r.PostForm["reply_navigation"]) <= 1 && validPostCommitNavigation(r.PostForm.Get("reply_navigation"))
}
