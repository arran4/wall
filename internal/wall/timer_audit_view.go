package wall

import (
	"fmt"
	"strings"
	"time"
)

func (a TimerAudit) missingDestination() string {
	if a.ReturnStatus == "" && a.ReturnActor == "" {
		return "status and next actor"
	}
	if a.ReturnStatus == "" {
		return "status"
	}
	return "next actor"
}
func orUnknown(v string) string {
	if v == "" {
		return "Not recorded"
	}
	return v
}
func (a TimerAudit) DateLabel(loc *time.Location) string {
	if a.DueMS == 0 {
		return "Not recorded"
	}
	if loc == nil {
		loc = time.UTC
	}
	t := time.UnixMilli(a.DueMS).In(loc)
	return t.Format("2006-01-02 15:04:05.000 -07:00 MST") + " (" + loc.String() + ")"
}
func (a TimerAudit) CardLabel() string {
	if !a.CardExists {
		return "Missing card"
	}
	return a.CardTitle
}
func (a TimerAudit) CopyText(base string, loc *time.Location) string {
	link := "No current card URL"
	if a.CardExists {
		link = strings.TrimRight(base, "/") + "/cards/" + a.CardID
	}
	return fmt.Sprintf("Card: %s\nCard URL: %s\nCard ID: %s\nCard status: %s\nTimer ID: %s\nScheduled: %s\nTimer state: %s\nRecorded outcome: %s\nReturn status: %s\nNext actor: %s\nIssue: %s", a.CardLabel(), link, a.CardID, orUnknown(a.CardStatus), orUnknown(a.TimerID), a.DateLabel(loc), a.State, orUnknown(a.Outcome), orUnknown(a.ReturnStatus), orUnknown(a.ReturnActor), a.Issue)
}
func (d pageData) TimerAuditCopyText() string {
	texts := make([]string, 0, len(d.TimerIssues))
	for _, a := range d.TimerIssues {
		texts = append(texts, a.CopyText(d.BaseURL, d.Timezone))
	}
	return strings.Join(texts, "\n\n---\n\n")
}
