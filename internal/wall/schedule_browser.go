package wall

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type schedulePreset struct {
	Value string
	Label string
}

// Presets resolve to a precise local wall clock. The option includes the
// displayed value, and save verifies it has not changed while the form was
// open. A stale preset must be refreshed rather than silently shifted.
func presetLocal(now time.Time, zone *time.Location, key string) (string, error) {
	local := now.In(zone)
	date := time.Date(local.Year(), local.Month(), local.Day(), 12, 0, 0, 0, time.UTC)
	var days []time.Time
	switch key {
	case "today":
		for _, clock := range [][2]int{{12, 0}, {15, 0}, {18, 0}, {21, 0}, {23, 59}} {
			raw := date.Format("2006-01-02") + fmt.Sprintf("T%02d:%02d", clock[0], clock[1])
			if ms, e := parseDeferIn(raw, zone.String()); e == nil && ms > now.UnixMilli() {
				return raw, nil
			}
		}
		return "", ErrInvalid
	case "tomorrow":
		days = []time.Time{date.AddDate(0, 0, 1)}
	case "next-week":
		delta := (8 - int(date.Weekday())) % 7
		if delta == 0 {
			delta = 7
		}
		days = []time.Time{date.AddDate(0, 0, delta)}
	default:
		return "", ErrInvalid
	}
	raw := days[0].Format("2006-01-02") + "T09:00"
	if ms, e := parseDeferIn(raw, zone.String()); e != nil || ms <= now.UnixMilli() {
		return "", ErrInvalid
	}
	return raw, nil
}

func (d pageData) SchedulePresets() []schedulePreset {
	zone := d.Timezone
	if zone == nil {
		zone = time.UTC
	}
	now := time.UnixMilli(d.Now)
	var out []schedulePreset
	for _, p := range []struct{ key, label string }{{"today", "Later today"}, {"tomorrow", "Tomorrow"}, {"next-week", "Next week"}} {
		if raw, e := presetLocal(now, zone, p.key); e == nil {
			out = append(out, schedulePreset{p.key + "|" + raw, p.label + " · " + strings.Replace(raw, "T", " ", 1) + " " + zone.String()})
		}
	}
	return out
}
func (d pageData) ScheduleStatus() string {
	if d.Card.Schedule != nil {
		return d.Card.Schedule.ReturnStatus
	}
	if d.Card.Status == "scheduled" {
		return ""
	}
	return d.Card.Status
}
func (d pageData) ScheduleActor() string {
	if d.Card.Schedule != nil && d.Card.Schedule.ReturnActor != "" {
		return d.Card.Schedule.ReturnActor
	}
	return d.Card.NextActor
}
func (d pageData) DefaultScheduleLocal() string {
	return localDateTime(d.Card.DeferUntil, d.Timezone)
}

func (a *App) scheduleFromBrowser(w http.ResponseWriter, r *http.Request, s Session) {
	for _, key := range []string{"expected_revision", "due_preset", "due_local", "return_status", "return_actor"} {
		if len(r.PostForm[key]) != 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	revision, e := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
	if e != nil || revision < 1 {
		a.browserFail(w, r, ErrConflict)
		return
	}
	zone, _, e := a.store.userTimezone(owner)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	raw := r.PostForm.Get("due_local")
	if preset := r.PostForm.Get("due_preset"); preset != "custom" {
		key, shown, ok := strings.Cut(preset, "|")
		if !ok {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		resolved, e := presetLocal(time.UnixMilli(a.store.stamp()), zone, key)
		if e != nil || resolved != shown {
			a.browserError(w, r, 400, "The selected preset has changed. Reload and choose its exact date and time again.")
			return
		}
		raw = resolved
	}
	if len(raw) != len("2006-01-02T15:04") {
		a.browserError(w, r, 400, "Choose a date and a clock time to the minute.")
		return
	}
	due, e := parseDeferIn(raw, zone.String())
	if e != nil {
		a.browserError(w, r, 400, e.Error())
		return
	}
	if due <= a.store.stamp() {
		a.browserError(w, r, 400, "Choose a future date and time.")
		return
	}
	id := r.PathValue("id")
	status := canonicalStatus(r.PostForm.Get("return_status"))
	actor := r.PostForm.Get("return_actor")
	if !statusValid(status) || status == "scheduled" || terminalStatus(status) || ownerStatus(status) {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	in := ScheduleInput{CardID: id, ExpectedRevision: revision, DueMS: due, Action: RelationAction{Status: status, NextActor: actor}}
	in.EventID = "browser-schedule:" + hash(fmt.Sprintf("%s|%d|%d|%s|%s", id, revision, due, status, actor))
	result, e := a.store.ScheduleCard(owner, in)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(result.Card.ID)
	http.Redirect(w, r, cardActionDestination(r, id), 303)
}

func (a *App) scheduleAuditPage(w http.ResponseWriter, r *http.Request, s Session) {
	issues, e := a.store.TimerAudit(owner, 100)
	if e != nil {
		a.fail(w, e)
		return
	}
	a.draw(w, r, pageData{Title: "Schedule integrity", View: "schedule-audit", CSRF: s.CSRF, TimerIssues: issues})
}
func (a *App) cancelScheduleFromBrowser(w http.ResponseWriter, r *http.Request, s Session) {
	if len(r.PostForm["expected_revision"]) != 1 || len(r.PostForm["timer_action"]) != 1 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	revision, e := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
	if e != nil || revision < 1 {
		a.browserFail(w, r, ErrConflict)
		return
	}
	action := r.PostForm.Get("timer_action")
	if action != "cancel" && action != "return-now" {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	id := r.PathValue("id")
	recoveryStatus := r.PostForm.Get("recovery_status")
	recoveryActor := r.PostForm.Get("recovery_actor")
	in := CancelScheduleInput{CardID: id, ExpectedRevision: revision, ReturnNow: action == "return-now", EventID: "browser-timer:" + hash(fmt.Sprintf("%s|%d|%s|%s|%s", id, revision, action, recoveryStatus, recoveryActor))}
	if recoveryStatus != "" {
		if len(r.PostForm["recovery_status"]) != 1 || len(r.PostForm["recovery_actor"]) != 1 || !nextActorValid(recoveryActor) || ownerStatus(recoveryStatus) || terminalStatus(recoveryStatus) || recoveryStatus == "scheduled" || !statusValid(recoveryStatus) {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		in.Action = RelationAction{Status: recoveryStatus, NextActor: recoveryActor}
	}
	c, e := a.store.CancelSchedule(owner, in)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(c.ID)
	http.Redirect(w, r, cardActionDestination(r, id), 303)
}
