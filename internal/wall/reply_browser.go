package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strconv"
)

var errReplyStale = fmt.Errorf("%w: reply revision changed", ErrConflict)

// The original attempt cannot subsequently commit if its revision is older
// than the current revision. Check the receipt under the same serialization
// lock as append. A receipt with ANY digest blocks starting a new event.
func (s *Store) canRecoverReply(id, event string, revision int64) (string, error) {
	if revision < 1 || event == "" {
		return "", ErrInvalid
	}
	if _, e := mutationDigest(event, nil); e != nil {
		return "", e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	card, e := getCard(s.db, owner, id)
	if e != nil {
		return "", e
	}
	var exists int
	e = s.db.QueryRow("SELECT 1 FROM mutation_receipts WHERE actor=? AND card_id=? AND operation='append' AND event_id=?", owner.ID, id, event).Scan(&exists)
	if e == nil {
		return "receipt_exists", ErrConflict
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return "", e
	}
	if revision >= card.Revision {
		return "not_stale", ErrConflict
	}
	return "stale_uncommitted", nil
}

// Recovery does not submit, reserve or acknowledge anything. The browser must
// ask again with fresh revision and event, after presenting the latest card.
func (a *App) recoverReply(w http.ResponseWriter, r *http.Request, _ Session) {
	revision, e := strconv.ParseInt(r.PostForm.Get("reply_revision"), 10, 64)
	if e != nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	reason, e := a.store.canRecoverReply(r.PathValue("id"), r.PostForm.Get("reply_event"), revision)
	if reason != "" {
		w.Header().Set("X-Wall-Reply-Recovery", reason)
		slog.Info("reply recovery checked", "reason", reason)
	}
	if e != nil {
		switch reason {
		case "receipt_exists":
			a.browserError(w, r, 409, "This attempt has a saved receipt. Review the current card; retry the original submission to recover the receipt. A new reply was not prepared.")
		case "not_stale":
			a.browserError(w, r, 409, "The original attempt is not stale. Retry the same submission to obtain its receipt; preparing another event could duplicate it.")
		default:
			a.browserFail(w, r, e)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d pageData) ReplyQueueReason() string {
	if d.Card.Status != "inbox" {
		return "Return the card to Inbox explicitly first."
	}
	if d.Card.Assignment == nil || !d.Card.Assignment.Reachable {
		return "No active assigned agent."
	}
	for _, c := range d.AssignmentChoices {
		if c.Matches(d.Card.Assignment) && c.Write {
			return ""
		}
	}
	return "The assigned agent cannot write to this card."
}

// Reply choices use existing exact grants only; the general assignment editor
// is separate because it can explicitly add an access tag.
func (d pageData) ReplyAgentChoices() []assignmentChoice {
	seen := map[string]bool{}
	out := []assignmentChoice{}
	for _, c := range d.AssignmentChoices {
		if c.Write && contains(d.Card.Tags, c.Tag) && !seen[c.AgentID] {
			seen[c.AgentID] = true
			out = append(out, c)
		}
	}
	return out
}
func (d pageData) SelectedReplyAgent() string {
	if d.ReplyAgent != "" || d.ReplyRetryURL != "" {
		return d.ReplyAgent
	}
	if d.Card.PreferredAgent != "" {
		return d.Card.PreferredAgent
	}
	choices := d.ReplyAgentChoices()
	if len(choices) > 1 {
		return firstAvailableAgent
	}
	if len(choices) == 1 {
		return choices[0].AgentID
	}
	return ""
}
func (d pageData) ReplySendReason() string {
	if d.Card.Status != "inbox" {
		return "Return the card to Inbox explicitly first."
	}
	if len(d.ReplyAgentChoices()) == 0 {
		return "No eligible writing agent with an existing access tag."
	}
	return ""
}
func (d pageData) ReplyAgentAvailable() bool {
	choice := d.SelectedReplyAgent()
	if choice == "" && d.ReplyRetryURL != "" {
		return true // Exact legacy retry, without a newly chosen agent.
	}
	if choice == firstAvailableAgent {
		return len(d.ReplyAgentChoices()) > 1
	}
	for _, c := range d.ReplyAgentChoices() {
		if c.AgentID == choice {
			return true
		}
	}
	return false
}

func canCloseCardNext(card Card) bool {
	return footerCloseReason(card) == ""
}
func (d pageData) CanCloseCardNext() bool {
	o, e := parseQueueOrigin(d.OriginToken)
	return e == nil && o.ID == d.Card.ID && canCloseCardNext(d.Card)
}
func (d pageData) ReplyCompleteReason() string {
	if d.Card.OpenActions > 0 {
		return "Resolve the remaining actionable comments first."
	}
	if d.Card.Status != "done" && d.Card.SkippedActions > 0 {
		return "Confirm verified overall completion explicitly with a status reason."
	}
	if d.Card.Status == "hold" || ownerTerminalStatus(d.Card.Status) {
		return "Resume or reopen this card explicitly first."
	}
	return ""
}

func (d pageData) ReplyScheduleReason() string {
	if terminalStatus(d.Card.Status) || d.Card.Status == "hold" {
		return "Resume or reopen explicitly first."
	}
	return ""
}

func (d pageData) SelectedReplyDisposition() string {
	if d.ReplyDisposition != "" {
		return d.ReplyDisposition
	}
	return ReplyUnchanged
}

// Return a native retry form for validation/conflict failures. Browser file
// inputs cannot be repopulated by a server, so require explicit reselection.
// Enhanced requests keep the actual form and File objects in the live DOM.
func (a *App) replyFail(w http.ResponseWriter, r *http.Request, s Session, after int64, err error, files []*multipart.FileHeader) {
	status := errorStatus(err)
	message := browserErrorMessage(status)
	if status == http.StatusConflict {
		reason := "disposition_conflict"
		switch {
		case errors.Is(err, errReplyStale):
			reason = "revision_changed"
			message = "The card changed before this reply saved. Your draft is retained. Load the latest card and prepare a new draft after confirming the original attempt was not saved."
		case errors.Is(err, errMutationEventConflict):
			reason = "event_input_conflict"
			message = "This reply event already has a receipt for different input. Review the saved reply; do not submit another event blindly."
		}
		w.Header().Set("X-Wall-Reply-Conflict", reason)
		slog.Info("reply rejected", "reason", reason)
	}
	if errors.Is(err, ErrOpenActions) {
		status = http.StatusConflict
		message = "Resolve the remaining actionable comments before completing this card."
	}
	if errors.Is(err, errSupersedeFields) {
		message = "Enter distinct open action IDs and a reason for this unresolved replacement reply. No actions were superseded."
	}
	if errors.Is(err, errSupersedeSelection) {
		message = "A selected action is unavailable, no longer open, or not on this card. Review the selection before retrying; no actions were superseded."
	}
	if errors.Is(err, ErrPostBodyLimit) {
		status = http.StatusRequestEntityTooLarge
		message = fmt.Sprintf("Comment text exceeds the configured maximum of %d UTF-8 bytes. Your draft is retained.", a.cfg.MaxPostBytes)
	}
	if errors.Is(err, errAttachmentLimit) {
		status = http.StatusRequestEntityTooLarge
		message = a.cfg.Attachments.Description()
	}
	if r.Header.Get("X-Wall-Reply") == "1" {
		a.browserError(w, r, status, message)
		return
	}
	id := r.PathValue("id")
	thread, e := a.store.Get(owner, id, after, 100)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	choices, e := a.store.assignmentChoices()
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	event := r.FormValue("reply_event")
	if len(event) > 160 || event == "" {
		event, e = randomID(16)
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
	}
	revision, _ := strconv.ParseInt(r.FormValue("reply_revision"), 10, 64)
	// Never silently rebase the attempted disposition. A different revision
	// must be chosen deliberately after reviewing the current card.
	notice := ""
	if len(files) > 0 {
		notice = "For privacy, browsers cannot restore selected files after a full page navigation. Select the same files again before retrying."
	}
	data := pageData{View: "error", Title: http.StatusText(status), Error: message, ErrorStatus: status, CSRF: s.CSRF, Card: thread.Card, AssignmentChoices: choices, DiscussionAfter: after, ReplyEventID: event, ReplyExpectedRevision: revision, ReplyBody: r.FormValue("body"), ReplyLabels: r.FormValue("post_labels"), ReplySupersedes: r.FormValue("supersedes_post_ids"), ReplySupersedeReason: r.FormValue("supersede_reason"), ReplyKind: r.FormValue("post_kind"), ReplyDisposition: r.FormValue("reply_disposition"), ReplyAgent: r.FormValue("reply_agent"), ReplyNavigation: r.FormValue("reply_navigation"), ReplyFileNotice: notice, ReplyRetryURL: discussionPageURL(id, after, "reply")}
	data.SupersedeChoices, _ = a.store.supersedeReplyChoices(owner, id)
	if token := r.FormValue("reply_schedule_token"); token != "" {
		if c, e := verifySchedule(a.store.db, token); e == nil && c.CardID == id && c.Revision == revision {
			data.ReplySchedule = &c
			data.ReplyScheduleToken = token
		}
	}
	if token := r.PostForm.Get("origin"); token != "" {
		if o, e := parseQueueOrigin(token); e == nil && o.ID == id {
			data.OriginToken = token
			data.ReplyRetryURL = originURL(data.ReplyRetryURL, token)
		}
	}
	a.drawStatus(w, r, data, status)
}
