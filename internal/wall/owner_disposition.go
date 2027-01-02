package wall

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// A standalone Options action is not an empty reply. It shares the exact
// reply disposition helpers while recording a distinct retry receipt.
type optionDispositionInput struct {
	Revision                               int64
	Disposition, Agent, Origin, Navigation string
	Schedule                               *scheduleConfirmation
	NoticeIDs                              []int64 `json:",omitempty"`
	CompletePostID                         int64   `json:",omitempty"`
	PageAfter                              int64   `json:",omitempty"`
}
type optionDispositionReceipt struct {
	Revision    int64
	TimerID     string
	PostChanged bool `json:",omitempty"`
}

func (s *Store) applyOptionDisposition(id, event string, in optionDispositionInput) (out optionDispositionReceipt, err error) {
	if event == "" || in.Revision < 1 || !validPostCommitNavigation(in.Navigation) || in.Disposition == "" || (in.Agent != "" && in.Disposition != ReplyQueueAgent) {
		return out, ErrInvalid
	}
	if in.PageAfter < 0 || in.CompletePostID < 0 || len(in.NoticeIDs) > 100 || len(in.NoticeIDs) > 0 && (in.CompletePostID != 0 || in.Disposition != ReplyUnchanged) ||
		in.CompletePostID != 0 && (in.Disposition == ReplyComplete || in.Disposition == ReplySchedule) {
		return out, ErrInvalid
	}
	in.NoticeIDs = slices.Clone(in.NoticeIDs)
	slices.Sort(in.NoticeIDs)
	for i, pid := range in.NoticeIDs {
		if pid < 1 || i > 0 && pid == in.NoticeIDs[i-1] {
			return out, ErrInvalid
		}
	}
	if in.Schedule != nil && in.Disposition != ReplySchedule {
		return out, ErrInvalid
	}
	if in.Origin != "" {
		o, e := parseQueueOrigin(in.Origin)
		if e != nil || o.ID != id {
			return out, ErrConflict
		}
	}
	// A standalone disposition is an owner card update, not a new receipt
	// table operation. Its event namespace separates it from ordinary updates.
	receiptEvent := "owner-options:" + event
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
	before, e := getCard(tx, owner, id)
	if e != nil {
		return out, e
	}
	if e = requireWrite(tx, owner); e != nil {
		return out, e
	}
	if found, e := lookupMutation(tx, owner, id, "update", receiptEvent, digest, &out); found || e != nil {
		return out, e
	}
	if before.Revision != in.Revision {
		return out, ErrConflict
	}
	if e = enrichCard(tx, owner, &before); e != nil {
		return out, e
	}
	// Without a new explanatory reply, quick closure retains its existing
	// stricter guard for legacy actions and blocked/scheduled/terminal cards.
	if in.Disposition == ReplyComplete {
		if reason := footerCloseReason(before); reason != "" {
			return out, fmt.Errorf("%w: %s", ErrConflict, reason)
		}
	}
	meta := PostMetadata{Kind: CommentInformation, ReplyDisposition: in.Disposition, ReplyAgent: in.Agent, ReplySchedule: in.Schedule, ExpectedRevision: &in.Revision}
	if e = validateReplyDisposition(tx, owner, before, meta); e != nil {
		return out, e
	}
	if len(in.NoticeIDs) > 0 || in.CompletePostID != 0 {
		ids := in.NoticeIDs
		if in.CompletePostID != 0 {
			ids = []int64{in.CompletePostID}
		}
		for _, pid := range ids {
			var visible bool
			if e = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM (SELECT id FROM posts WHERE card_id=? AND id>? ORDER BY id LIMIT 100) WHERE id=?)`, id, in.PageAfter, pid).Scan(&visible); e != nil {
				return out, e
			}
			if !visible {
				return out, ErrConflict
			}
		}
	}
	if len(in.NoticeIDs) > 0 {
		if e = acknowledgeOwnerNotices(tx, owner, id, in.NoticeIDs); e != nil {
			return out, e
		}
		out.PostChanged = true
	}
	if in.CompletePostID != 0 {
		if e = s.completeSelectedOwnerAction(tx, before, in.CompletePostID); e != nil {
			return out, e
		}
		out.PostChanged = true
	}
	out.TimerID, e = s.applyReplyDisposition(tx, owner, id, meta)
	if e != nil {
		return out, e
	}
	after, e := getCard(tx, owner, id)
	if e != nil {
		return out, e
	}
	out.Revision = after.Revision
	if e = recordMutation(tx, owner, id, "update", receiptEvent, digest, out); e != nil {
		return out, e
	}
	return out, tx.Commit()
}

func (d pageData) OptionCloseReason() string { return footerCloseReason(d.Card) }

func (a *App) optionDisposition(w http.ResponseWriter, r *http.Request, _ Session) {
	for _, key := range []string{"option_event", "option_revision", "reply_disposition", "reply_navigation", "origin", "reply_agent", "reply_schedule_token", "option_shortcut", "option_notice_ids", "option_post_id", "discussion_after"} {
		if len(r.PostForm[key]) > 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	id := r.PathValue("id")
	revision, e := strconv.ParseInt(r.FormValue("option_revision"), 10, 64)
	if e != nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	in := optionDispositionInput{Revision: revision, Disposition: r.FormValue("reply_disposition"), Origin: r.FormValue("origin"), Navigation: r.FormValue("reply_navigation")}
	// Shortcut buttons explicitly override only the operation they name.
	// Their native form may include unused remembered disposition fields.
	switch shortcut := r.FormValue("option_shortcut"); {
	case shortcut == "":
	case strings.HasPrefix(shortcut, "nav:"):
		in.Navigation = strings.TrimPrefix(shortcut, "nav:")
		if in.Navigation == "" || in.Navigation == navStay || !validPostCommitNavigation(in.Navigation) {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		in.Disposition = ReplyUnchanged
	case shortcut == "ack":
		in.Disposition = ReplyUnchanged
		for _, raw := range strings.Split(r.FormValue("option_notice_ids"), ",") {
			pid, e := strconv.ParseInt(raw, 10, 64)
			if e != nil || pid < 1 {
				a.browserFail(w, r, ErrInvalid)
				return
			}
			in.NoticeIDs = append(in.NoticeIDs, pid)
		}
	case shortcut == "done" || shortcut == "done-route":
		if shortcut == "done" {
			in.Disposition = ReplyUnchanged
		} else if in.Disposition != ReplyQueueAgent && in.Disposition != ReplyQueueOwner && in.Disposition != ReplyQueueNone {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		pid, e := strconv.ParseInt(r.FormValue("option_post_id"), 10, 64)
		if e != nil || pid < 1 || in.Disposition == ReplyComplete || in.Disposition == ReplySchedule {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		in.CompletePostID = pid
	default:
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if len(in.NoticeIDs) > 0 || in.CompletePostID != 0 {
		after, e := discussionAfter(r)
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
		in.PageAfter = after
	}
	if in.Disposition == ReplyQueueAgent {
		in.Agent = r.FormValue("reply_agent")
	}
	if in.Disposition == ReplySchedule {
		c, e := verifySchedule(a.store.db, r.FormValue("reply_schedule_token"))
		if e != nil || c.CardID != id || c.Revision != revision {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		in.Schedule = &c
	}
	event := r.FormValue("option_event")
	receipt, e := a.store.applyOptionDisposition(id, event, in)
	if e != nil {
		switch {
		case errors.Is(e, errMutationEventConflict):
			w.Header().Set("X-Wall-Options-Rejected", "event_conflict")
		case errors.Is(e, ErrConflict):
			w.Header().Set("X-Wall-Options-Rejected", "stale")
		case errors.Is(e, ErrOpenActions) || errors.Is(e, ErrInvalid) || errors.Is(e, ErrScope):
			w.Header().Set("X-Wall-Options-Rejected", "invalid")
		}
		a.browserFail(w, r, e)
		return
	}
	if receipt.Revision != revision || receipt.PostChanged {
		a.changed(id)
	}
	stay := "/cards/" + id
	if len(in.NoticeIDs) > 0 || in.CompletePostID != 0 {
		stay = discussionPageURL(id, in.PageAfter, "reply")
	}
	dest, nav := a.postCommitDestination(id, in.Origin, in.Navigation, stay)
	if r.Header.Get("X-Wall-Options") == "1" {
		w.Header().Set("X-Wall-Options-Event", event)
		w.Header().Set("X-Wall-Options-Location", dest)
		w.Header().Set("X-Wall-Options-Navigation", nav)
		w.Header().Set("X-Wall-Options-Revision", strconv.FormatInt(receipt.Revision, 10))
		w.Header().Set("X-Wall-Options-Timer", receipt.TimerID)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, cardOriginLink(dest), http.StatusSeeOther)
}
