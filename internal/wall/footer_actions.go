package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

const (
	footerNext          = "next"
	footerPrevious      = "previous"
	footerClosePrevious = "close-previous"
	footerAgentPrevious = "agent-previous"
	footerCloseNext     = "close-next"
	footerCloseBack     = "close-back"
	footerAgentNext     = "agent-next"
	footerAgentBack     = "agent-back"
)

type footerActionChoice struct{ Value, Label, Reason string }

func footerLabel(v string) string {
	switch v {
	case footerCloseNext:
		return "Close card & next"
	case footerClosePrevious:
		return "Close card & previous"
	case footerCloseBack:
		return "Close card & back"
	case footerAgentNext:
		return "Send to agent & next"
	case footerAgentPrevious:
		return "Send to agent & previous"
	case footerAgentBack:
		return "Send to agent & back"
	case footerNext:
		return "Next"
	case footerPrevious:
		return "Previous"
	}
	return ""
}
func footerCloseReason(c Card) string {
	switch {
	case c.OpenActions > 0:
		return "Resolve remaining actionable comments first."
	case c.SkippedActions > 0:
		return "Record verified overall completion with a reason in card status first."
	case c.OpenLegacyComments > 0:
		return "Review unresolved unclassified comments before quick closure."
	case c.Status == "blocked" || c.Status == "scheduled" || c.Status == "hold":
		return "Return the card to an active queue explicitly first."
	case terminalStatus(c.Status):
		return "This card is already closed or terminal."
	}
	return ""
}
func (d pageData) footerReason(v string) string {
	if v == footerNext || v == footerPrevious {
		return ""
	}
	o, e := parseQueueOrigin(d.OriginToken)
	if e != nil || o.ID != d.Card.ID {
		return "Open the card from a queue first."
	}
	switch v {
	case footerCloseNext, footerCloseBack, footerClosePrevious:
		return footerCloseReason(d.Card)
	case footerAgentNext, footerAgentBack, footerAgentPrevious:
		if d.Card.NextActor == NextAssignedAgent {
			return "Already queued for the assigned agent."
		}
		return d.ReplyQueueReason()
	}
	return "Unknown action."
}
func (d pageData) FooterChoices() []footerActionChoice {
	out := []footerActionChoice{}
	for _, v := range []string{footerCloseNext, footerCloseBack, footerAgentNext, footerAgentBack} {
		out = append(out, footerActionChoice{v, footerLabel(v), d.footerReason(v)})
	}
	return out
}

// Previous and Next share a successful disposition preference, while
// direction remains explicit. Existing "back" preferences keep their
// Next-menu behavior; Previous maps that disposition to the prior card.
func (d pageData) FooterPreviousChoices() []footerActionChoice {
	out := []footerActionChoice{}
	for _, v := range []string{footerClosePrevious, footerAgentPrevious} {
		out = append(out, footerActionChoice{v, footerLabel(v), d.footerReason(v)})
	}
	return out
}
func (d pageData) footerPrimary(previous bool) footerActionChoice {
	v := d.FooterPreference
	safe := footerNext
	if previous {
		safe = footerPrevious
		switch v {
		case footerCloseNext, footerCloseBack, footerClosePrevious:
			v = footerClosePrevious
		case footerAgentNext, footerAgentBack, footerAgentPrevious:
			v = footerAgentPrevious
		default:
			v = safe
		}
	} else {
		switch v {
		case footerClosePrevious:
			v = footerCloseNext
		case footerAgentPrevious:
			v = footerAgentNext
		case footerPrevious:
			v = safe
		}
	}
	if footerLabel(v) == "" {
		v = safe
	}
	if reason := d.footerReason(v); reason != "" {
		return footerActionChoice{safe, footerLabel(safe), footerLabel(v) + " unavailable: " + reason}
	}
	return footerActionChoice{v, footerLabel(v), ""}
}
func (d pageData) FooterPrimary() footerActionChoice         { return d.footerPrimary(false) }
func (d pageData) FooterPreviousPrimary() footerActionChoice { return d.footerPrimary(true) }
func (d pageData) FooterNextURL() string {
	if d.OriginNext != "" {
		return d.OriginNext
	}
	return d.OriginBack
}
func (d pageData) FooterPreviousURL() string {
	if d.OriginPrev != "" {
		return d.OriginPrev
	}
	return d.OriginBack
}
func (s *Store) footerPreference(p Principal) (string, error) {
	if !p.Owner {
		return footerNext, ErrScope
	}
	var v string
	e := s.db.QueryRow("SELECT value FROM user_preferences WHERE principal=? AND name='footer_action'", p.ID).Scan(&v)
	if errors.Is(e, sql.ErrNoRows) {
		return footerNext, nil
	}
	if e != nil {
		return footerNext, e
	}
	if footerLabel(v) == "" {
		return footerNext, ErrInvalid
	}
	return v, nil
}

// Reuse updateTx's existing workflow transitions, authorization, comment
// aggregation and change feed. Remember the deliberate choice only in the
// same committed transaction as its card action. Next explicitly changes only
// the preference, never the card; ordinary navigation links remain read-only.
func (s *Store) applyFooterAction(p Principal, id string, revision int64, choice string) (Card, error) {
	var c Card
	if !p.Owner {
		return c, ErrScope
	}
	if revision < 1 || footerLabel(choice) == "" {
		return c, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return c, e
	}
	defer tx.Rollback()
	c, e = getCard(tx, p, id)
	if e != nil {
		return c, e
	}
	if c.Revision != revision {
		return c, ErrConflict
	}
	if e = enrichCard(tx, p, &c); e != nil {
		return c, e
	}
	if e = requireWrite(tx, p); e != nil {
		return c, e
	}
	v := Update{ID: id, ExpectedRevision: &revision}
	switch choice {
	case footerCloseNext, footerCloseBack, footerClosePrevious:
		if reason := footerCloseReason(c); reason != "" {
			return c, fmt.Errorf("%w: %s", ErrConflict, reason)
		}
		done := "done"
		v.Status = &done
	case footerAgentNext, footerAgentBack, footerAgentPrevious:
		if c.Status != "inbox" || c.NextActor == NextAssignedAgent {
			return c, ErrConflict
		}
		if e = validateNextActor(tx, p, c, NextAssignedAgent); e != nil {
			return c, e
		}
		actor := NextAssignedAgent
		v.NextActor = &actor
	}
	if choice != footerNext && choice != footerPrevious {
		c, e = s.updateTx(tx, p, v)
		if e != nil {
			return c, e
		}
		if c.Revision <= revision {
			return c, ErrConflict
		}
	}
	if _, e = tx.Exec("INSERT INTO user_preferences(principal,name,value) VALUES(?,'footer_action',?) ON CONFLICT(principal,name) DO UPDATE SET value=excluded.value", p.ID, choice); e != nil {
		return c, e
	}
	return c, tx.Commit()
}
func (a *App) footerDestination(o queueOrigin, choice string) string {
	dest := o.BackURL()
	if choice == footerCloseBack || choice == footerAgentBack {
		return dest
	}
	if next, e := a.store.adjacentQueueCard(owner, o, choice == footerPrevious || choice == footerClosePrevious || choice == footerAgentPrevious); e == nil && next.ID != "" {
		return originCardURL(next, o)
	}
	return dest
}
func (a *App) footerAction(w http.ResponseWriter, r *http.Request, s Session) {
	for _, key := range []string{"expected_revision", "origin", "footer_action"} {
		if len(r.PostForm[key]) != 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	rev, e := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
	if e != nil || rev < 1 {
		a.browserFail(w, r, ErrConflict)
		return
	}
	id := r.PathValue("id")
	o, e := parseQueueOrigin(r.PostForm.Get("origin"))
	if e != nil || o.ID != id {
		a.browserFail(w, r, ErrConflict)
		return
	}
	choice := r.PostForm.Get("footer_action")
	if _, e = a.store.applyFooterAction(owner, id, rev, choice); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	http.Redirect(w, r, a.footerDestination(o, choice), http.StatusSeeOther)
}
