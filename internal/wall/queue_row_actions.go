package wall

import (
	"net/http"
	"strconv"
)

// QueueRowScheduleReason, QueueRowCloseReason and QueueRowAgentReason use
// the same domain policy as the existing card controls. The mutation routes
// remain authoritative; these are only contextual affordances.
func (d pageData) QueueRowScheduleReason() string {
	if reason := d.ReplyScheduleReason(); reason != "" {
		return reason
	}
	if d.ScheduleSettings == nil {
		return "Schedule preferences unavailable."
	}
	return ""
}

func (d pageData) QueueRowCloseReason() string { return footerCloseReason(d.Card) }

func (d pageData) QueueRowAgentReason() string {
	if d.Card.NextActor == NextAssignedAgent {
		return "Already queued for the assigned agent."
	}
	return d.ReplyQueueReason()
}

// Enhanced queue controls receive a commitment receipt only after the usual
// owner/CSRF, revision, workflow and timer checks have committed. Native forms
// keep their original validated queue-return redirect. No new write endpoint.
func browserCardMutationResponse(w http.ResponseWriter, r *http.Request, c Card) {
	dest := cardActionDestination(r, c.ID)
	if r.Header.Get("X-Wall-Queue-Action") == "1" && dest != "/cards/"+c.ID {
		w.Header().Set("X-Wall-Queue-Card", c.ID)
		w.Header().Set("X-Wall-Queue-Revision", strconv.FormatInt(c.Revision, 10))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}
