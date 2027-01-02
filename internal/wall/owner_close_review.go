package wall

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Only explicit owner browser review may resolve optional work and close in
// the same transaction. This is not an MCP or delegated waiver capability.
type closeReviewPost struct {
	ID, BodyRevision, ResolvedAt                             int64
	Actor, Author, Kind, Body, Outcome, Evidence, ResolvedBy string
}

type closeReviewSnapshot struct {
	Revision int64
	Posts    []closeReviewPost
}

type closeReviewChoice struct {
	ID                int64
	Outcome, Evidence string
}

type closeReviewInput struct {
	Revision                             int64
	Snapshot, Reason, Origin, Navigation string
	Choices                              []closeReviewChoice
}

type closeReviewReceipt struct{ Revision int64 }

func closeReviewAllowed(c Card) bool {
	return !terminalStatus(c.Status) && c.Status != "blocked" && c.Status != "scheduled" && c.Status != "hold" &&
		(c.OpenActions > 0 || c.OpenLegacyComments > 0 || c.SkippedActions > 0)
}

func (d pageData) CanCloseReview() bool { return closeReviewAllowed(d.Card) }

func (d pageData) CloseReviewURL() string {
	path := "/cards/" + d.Card.ID + "/close-review"
	origin := d.OriginToken
	q := url.Values{}
	if d.QueueView() {
		origin = d.queueContext().forCard(d.Card).token()
		q.Set("navigation", navBack)
	}
	if origin != "" {
		q.Set("origin", origin)
	}
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

func readCloseReview(q cardQueryer, c Card) (closeReviewSnapshot, error) {
	out := closeReviewSnapshot{Revision: c.Revision}
	// Include existing waivers as well as all unresolved public actions and
	// legacy comments across pages. Never disclose private agent notes here.
	r, e := q.Query(`SELECT p.id, COALESCE(e.body_revision,0), p.actor,p.author,p.kind,p.body,
COALESCE(d.outcome,''), COALESCE(d.evidence,''), COALESCE(d.resolved_ms,0), COALESCE(d.resolved_by,'')
FROM posts p LEFT JOIN post_done d ON d.post_id=p.id LEFT JOIN owner_comment_edits e ON e.post_id=p.id
WHERE p.card_id=? AND p.private=0 AND p.kind IN ('action','legacy') AND (d.post_id IS NULL OR d.outcome='skipped')
ORDER BY p.id`, c.ID)
	if e != nil {
		return out, e
	}
	defer r.Close()
	for r.Next() {
		var p closeReviewPost
		if e = r.Scan(&p.ID, &p.BodyRevision, &p.Actor, &p.Author, &p.Kind, &p.Body, &p.Outcome, &p.Evidence, &p.ResolvedAt, &p.ResolvedBy); e != nil {
			return out, e
		}
		out.Posts = append(out.Posts, p)
	}
	return out, r.Err()
}

func (s closeReviewSnapshot) Digest() string {
	b, _ := json.Marshal(s)
	return hash(string(b))
}

func (s *Store) closeReview(p Principal, id string) (Card, closeReviewSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !p.Owner {
		return Card{}, closeReviewSnapshot{}, ErrScope
	}
	c, e := getCard(s.db, p, id)
	if e != nil {
		return c, closeReviewSnapshot{}, e
	}
	if e = enrichCard(s.db, p, &c); e != nil {
		return c, closeReviewSnapshot{}, e
	}
	if !closeReviewAllowed(c) {
		return c, closeReviewSnapshot{}, ErrConflict
	}
	snap, e := readCloseReview(s.db, c)
	return c, snap, e
}

func (s *Store) applyCloseReview(p Principal, id, event string, in closeReviewInput) (out closeReviewReceipt, err error) {
	if !p.Owner {
		return out, ErrScope
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if event == "" || in.Revision < 1 || in.Snapshot == "" || in.Reason == "" || len(in.Reason) > 2000 || !validPostCommitNavigation(in.Navigation) {
		return out, ErrInvalid
	}
	if in.Origin != "" {
		o, e := parseQueueOrigin(in.Origin)
		if e != nil || o.ID != id {
			return out, ErrConflict
		}
	}
	receiptEvent := "owner-close-review:" + event
	for i := range in.Choices {
		in.Choices[i].Evidence = strings.TrimSpace(in.Choices[i].Evidence)
	}
	digest, e := mutationDigest(receiptEvent, in)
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
	c, e := getCard(tx, p, id)
	if e != nil {
		return out, e
	}
	if e = requireWrite(tx, p); e != nil {
		return out, e
	}
	if found, e := lookupMutation(tx, p, id, "update", receiptEvent, digest, &out); found || e != nil {
		return out, e
	}
	if c.Revision != in.Revision {
		return out, ErrConflict
	}
	if e = enrichCard(tx, p, &c); e != nil {
		return out, e
	}
	if !closeReviewAllowed(c) {
		return out, ErrConflict
	}
	snap, e := readCloseReview(tx, c)
	if e != nil {
		return out, e
	}
	if snap.Digest() != in.Snapshot {
		return out, fmt.Errorf("%w: reviewed comments changed; reopen review", ErrConflict)
	}
	selected := map[int64]closeReviewChoice{}
	for _, choice := range in.Choices {
		if choice.ID <= 0 || choice.Evidence == "" || len(choice.Evidence) > 2000 || (choice.Outcome != "completed" && choice.Outcome != "skipped") {
			return out, ErrInvalid
		}
		if _, ok := selected[choice.ID]; ok {
			return out, ErrInvalid
		}
		selected[choice.ID] = choice
	}
	for _, post := range snap.Posts {
		if post.Outcome == "skipped" {
			continue
		}
		choice, ok := selected[post.ID]
		if !ok {
			return out, ErrOpenActions
		}
		changed, e := writePostResolutionOutcome(tx, p, post.ID, true, s.stamp(), choice.Evidence, choice.Outcome, 0)
		if e != nil {
			return out, e
		}
		if !changed {
			return out, ErrConflict
		}
		if e = recordChange(tx, id, "post_resolved", post.ID, "", ""); e != nil {
			return out, e
		}
		delete(selected, post.ID)
	}
	if len(selected) != 0 {
		return out, ErrInvalid
	}
	_, open, legacy, _, e := countComments(tx, id)
	if e != nil {
		return out, e
	}
	if open != 0 || legacy != 0 {
		return out, ErrOpenActions
	}
	done := "done"
	after, e := s.updateTx(tx, p, Update{ID: id, Status: &done, StatusReason: in.Reason, ExpectedRevision: &in.Revision})
	if e != nil {
		return out, e
	}
	out.Revision = after.Revision
	if e = recordMutation(tx, p, id, "update", receiptEvent, digest, out); e != nil {
		return out, e
	}
	return out, tx.Commit()
}

func (a *App) getCloseReview(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	c, snap, e := a.store.closeReview(owner, id)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	event, e := randomID(16)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	origin, nav := r.URL.Query().Get("origin"), r.URL.Query().Get("navigation")
	if origin != "" {
		o, e := parseQueueOrigin(origin)
		if e != nil || o.ID != id {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	if !validPostCommitNavigation(nav) {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	a.draw(w, r, pageData{View: "close-review", Title: "Review and close " + c.Title, CSRF: s.CSRF, Card: c, CloseReview: snap, CloseReviewEvent: event, OriginToken: origin, ReplyNavigation: nav})
}

func (a *App) postCloseReview(w http.ResponseWriter, r *http.Request, _ Session) {
	for _, key := range []string{"revision", "snapshot", "event", "reason", "origin", "navigation"} {
		if len(r.PostForm[key]) != 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	id := r.PathValue("id")
	revision, e := strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
	if e != nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	in := closeReviewInput{Revision: revision, Snapshot: r.PostForm.Get("snapshot"), Reason: r.PostForm.Get("reason"), Origin: r.PostForm.Get("origin"), Navigation: r.PostForm.Get("navigation")}
	for _, raw := range r.PostForm["post_id"] {
		post, e := strconv.ParseInt(raw, 10, 64)
		if e != nil {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		if len(r.PostForm["outcome_"+raw]) != 1 || len(r.PostForm["evidence_"+raw]) != 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		in.Choices = append(in.Choices, closeReviewChoice{ID: post, Outcome: r.PostForm.Get("outcome_" + raw), Evidence: r.PostForm.Get("evidence_" + raw)})
	}
	receipt, e := a.store.applyCloseReview(owner, id, r.PostForm.Get("event"), in)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	if receipt.Revision != revision {
		a.changed(id)
	}
	dest, nav := a.postCommitDestination(id, in.Origin, in.Navigation, "/cards/"+id)
	if r.Header.Get("X-Wall-Close-Review") == "1" {
		w.Header().Set("X-Wall-Options-Location", dest)
		w.Header().Set("X-Wall-Options-Navigation", nav)
		w.Header().Set("X-Wall-Options-Revision", strconv.FormatInt(receipt.Revision, 10))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, cardOriginLink(dest), http.StatusSeeOther)
}
