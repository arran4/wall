package wall

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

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
	if d.ScheduleSettings != nil {
		return localDateTime(d.Card.DeferUntil, d.ScheduleSettings.Zone)
	}
	return localDateTime(d.Card.DeferUntil, d.Timezone)
}

type scheduleConfirmation struct {
	CardID                     string
	Revision                   int64
	DueMS                      int64
	PreferenceVersion          string
	Status, Actor, Zone, Label string
	Navigation                 string `json:"navigation,omitempty"`
	ReturnAgent                string `json:"return_agent,omitempty"`
	RecipientLabel             string `json:"recipient_label,omitempty"`
	Token, Origin, ReturnTo    string `json:"-"`
}

func (c scheduleConfirmation) Local() string {
	loc, e := loadTimezone(c.Zone)
	if e != nil {
		loc = time.UTC
	}
	return time.UnixMilli(c.DueMS).In(loc).Format("2006-01-02 15:04:05 MST (Z07:00)")
}
func (c scheduleConfirmation) UTC() string {
	return time.UnixMilli(c.DueMS).UTC().Format(time.RFC3339Nano)
}
func scheduleMAC(q cardQueryer, raw string) (string, error) {
	var key []byte
	if e := q.QueryRow("SELECT secret FROM change_cursor_key WHERE id=1").Scan(&key); e != nil {
		return "", e
	}
	if len(key) != 32 {
		return "", ErrInvalid
	}
	h := hmac.New(sha256.New, key)
	h.Write([]byte("wall-schedule-confirm-v1\x00" + raw))
	return hex.EncodeToString(h.Sum(nil)), nil
}
func signSchedule(q cardQueryer, c scheduleConfirmation) (string, error) {
	raw, e := json.Marshal(c)
	if e != nil {
		return "", e
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	mac, e := scheduleMAC(q, encoded)
	return encoded + "." + mac, e
}
func verifySchedule(q cardQueryer, token string) (scheduleConfirmation, error) {
	var c scheduleConfirmation
	if len(token) > 4096 {
		return c, ErrInvalid
	}
	raw, mac, ok := strings.Cut(token, ".")
	if !ok {
		return c, ErrInvalid
	}
	expected, e := scheduleMAC(q, raw)
	if e != nil {
		return c, e
	}
	if !hmac.Equal([]byte(mac), []byte(expected)) {
		return c, ErrInvalid
	}
	b, e := base64.RawURLEncoding.DecodeString(raw)
	if e != nil {
		return c, ErrInvalid
	}
	if strictJSON(string(b), &c) != nil {
		return c, ErrInvalid
	}
	return c, nil
}
func (a *App) previewSchedule(w http.ResponseWriter, r *http.Request, s Session) {
	for _, key := range []string{"expected_revision", "due_preset", "return_status", "return_actor", "preference_version"} {
		if len(r.PostForm[key]) != 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	// The enhanced picker disables its custom date field when a preset is selected.
	// Accept omission for presets, but custom mode still needs exactly one value.
	if n := len(r.PostForm["due_local"]); n > 1 || (r.PostForm.Get("due_preset") == "custom" && n != 1) {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	revision, e := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
	if e != nil || revision < 1 {
		a.browserFail(w, r, ErrConflict)
		return
	}
	prefs, e := readScheduleSettings(a.store.db, owner)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	if prefs.Version != r.PostForm.Get("preference_version") {
		a.browserError(w, r, 409, "Schedule shortcuts or time zone changed. Reload and choose again.")
		return
	}
	id := r.PathValue("id")
	card, e := a.store.get(owner, id)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	if card.Revision != revision {
		a.browserFail(w, r, ErrConflict)
		return
	}
	now := time.UnixMilli(a.store.stamp())
	var due int64
	label := "Custom date and time"
	if preset := r.PostForm.Get("due_preset"); preset == "custom" {
		raw := r.PostForm.Get("due_local")
		if len(raw) != len("2006-01-02T15:04") {
			a.browserError(w, r, 400, "Choose a date and a clock time to the minute.")
			return
		}
		due, e = parseDeferIn(raw, prefs.Zone.String())
	} else {
		index, err := strconv.Atoi(preset)
		if err != nil || index < 0 || index >= len(prefs.Shortcuts) {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		p := prefs.Shortcuts[index]
		label = p.Name
		due, e = p.resolve(now, prefs.Zone)
	}
	if e != nil {
		a.browserError(w, r, 400, e.Error())
		return
	}
	if due <= now.UnixMilli() {
		a.browserError(w, r, 400, "Choose a future date and time.")
		return
	}
	status := canonicalStatus(r.PostForm.Get("return_status"))
	actor := r.PostForm.Get("return_actor")
	recipient := r.PostForm.Get("return_agent")
	if len(r.PostForm["return_agent"]) > 1 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	// A standalone date edit preserves the saved explicit recipient unless
	// the owner explicitly chooses a different destination.
	if recipient == "" && actor == NextAssignedAgent && card.Schedule != nil && card.Schedule.ReturnAgent != "" {
		recipient = card.Schedule.ReturnAgent
	}
	if !statusValid(status) || status == "scheduled" || terminalStatus(status) || ownerStatus(status) || !nextActorValid(actor) {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if terminalStatus(card.Status) || card.Status == "blocked" && (status != "blocked" || actor != card.NextActor) ||
		card.Status == "scheduled" && card.Schedule != nil && card.Schedule.ReturnStatus == "blocked" && status != "blocked" {
		a.browserError(w, r, 409, "This wake action would change an unresolved block or terminal card. Choose a permitted destination.")
		return
	}
	if e = validateTimerDestination(a.store.db, owner, card, RelationAction{Status: status, NextActor: actor}, recipient); e != nil {
		a.browserFail(w, r, e)
		return
	}
	nav := r.PostForm.Get("schedule_navigation")
	if len(r.PostForm["schedule_navigation"]) > 1 || (nav != "" && nav != navStay && nav != navNext) {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if nav == navNext {
		if origin, err := parseQueueOrigin(r.PostForm.Get("origin")); err != nil || origin.ID != id {
			nav = navStay
		}
	}
	recipientLabel := ""
	if recipient == firstAvailableAgent {
		recipientLabel = "First available eligible agent"
	} else if recipient != "" {
		if e = a.store.db.QueryRow("SELECT name FROM agents WHERE id=?", recipient).Scan(&recipientLabel); e != nil {
			a.browserFail(w, r, e)
			return
		}
	}
	c := scheduleConfirmation{ReturnAgent: recipient, RecipientLabel: recipientLabel, Navigation: nav, CardID: id, Revision: revision, DueMS: due, PreferenceVersion: prefs.Version, Zone: prefs.Zone.String(), Status: status, Actor: actor, Label: label, Origin: r.PostForm.Get("origin"), ReturnTo: r.PostForm.Get("return_to")}
	c.Token, e = signSchedule(a.store.db, c)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.draw(w, r, pageData{Title: "Confirm schedule", View: "schedule-confirm", CSRF: s.CSRF, Card: card, ScheduleConfirmation: &c})
}
func checkSchedulePreference(q cardQueryer, c scheduleConfirmation) error {
	prefs, e := readScheduleSettings(q, owner)
	if e != nil {
		return e
	}
	if prefs.Version != c.PreferenceVersion || prefs.Zone.String() != c.Zone {
		return fmt.Errorf("%w: schedule shortcuts or time zone changed; preview again", ErrConflict)
	}
	return nil
}

func (a *App) scheduleFromBrowser(w http.ResponseWriter, r *http.Request, s Session) {
	if len(r.PostForm["schedule_token"]) != 1 {
		a.browserError(w, r, 400, "Preview the exact wake time before confirming.")
		return
	}
	c, e := verifySchedule(a.store.db, r.PostForm.Get("schedule_token"))
	if e != nil || c.CardID != r.PathValue("id") {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	in := ScheduleInput{CardID: c.CardID, ExpectedRevision: c.Revision, DueMS: c.DueMS, Action: RelationAction{Status: c.Status, NextActor: c.Actor}, ReturnAgent: c.ReturnAgent}
	in.EventID = "browser-schedule:" + hash(fmt.Sprintf("%s|%d|%d|%s|%s", c.CardID, c.Revision, c.DueMS, c.Status, c.Actor))
	if c.ReturnAgent != "" {
		in.EventID += ":" + hash(c.ReturnAgent)
	}
	result, e := a.store.scheduleCard(owner, in, func(tx *sql.Tx) error {
		return checkSchedulePreference(tx, c)
	})
	if e != nil {
		if errors.Is(e, ErrConflict) {
			a.browserError(w, r, 409, "The card, schedule shortcuts or time zone changed. Reload and preview again.")
		} else {
			a.browserFail(w, r, e)
		}
		return
	}
	a.changed(result.Card.ID)
	if r.Header.Get("X-Wall-Queue-Action") == "1" {
		browserCardMutationResponse(w, r, result.Card)
		return
	}
	dest := cardActionDestination(r, c.CardID)
	actual := navStay
	if c.Navigation == navNext {
		dest, actual = a.postCommitDestination(c.CardID, r.PostForm.Get("origin"), navNext, "/cards/"+c.CardID)
	}
	if r.Header.Get("X-Wall-Schedule") == "1" {
		w.Header().Set("X-Wall-Schedule-Location", dest)
		w.Header().Set("X-Wall-Schedule-Timer", result.TimerID)
		w.Header().Set("X-Wall-Schedule-Navigation", actual)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, cardOriginLink(dest), http.StatusSeeOther)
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
	browserCardMutationResponse(w, r, c)
}
