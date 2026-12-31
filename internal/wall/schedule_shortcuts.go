package wall

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const maxScheduleShortcuts = 12

type ScheduleShortcut struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Amount  int    `json:"amount,omitempty"` // minutes for elapsed, days for calendar
	Clock   string `json:"clock,omitempty"`
	Weekday int    `json:"weekday,omitempty"` // Sunday=0, Monday=1
}
type scheduleSettings struct {
	Zone      *time.Location
	Shortcuts []ScheduleShortcut
	Version   string
}
type shortcutRow struct {
	ScheduleShortcut
	Position int
	New      bool
}

func defaultScheduleShortcuts() []ScheduleShortcut {
	return []ScheduleShortcut{
		{Name: "Tomorrow 9am", Kind: "calendar", Amount: 1, Clock: "09:00"},
		{Name: "Next midnight", Kind: "next-clock", Clock: "00:00"},
		{Name: "+8 hours", Kind: "elapsed", Amount: 480},
		{Name: "Next week 9am", Kind: "weekday", Clock: "09:00", Weekday: 1},
		{Name: "+30 minutes", Kind: "elapsed", Amount: 30},
		{Name: "+1 hour", Kind: "elapsed", Amount: 60},
		{Name: "+4 hours", Kind: "elapsed", Amount: 240},
		{Name: "Next business day 9am", Kind: "business-day", Clock: "09:00"},
	}
}
func validateScheduleShortcuts(v []ScheduleShortcut) error {
	if len(v) > maxScheduleShortcuts {
		return ErrInvalid
	}
	names := map[string]bool{}
	for _, p := range v {
		if p.Name != strings.TrimSpace(p.Name) || p.Name == "" || len(p.Name) > 80 || !utf8.ValidString(p.Name) || strings.IndexFunc(p.Name, unicode.IsControl) >= 0 || names[p.Name] {
			return ErrInvalid
		}
		names[p.Name] = true
		clockOK := func() bool { t, e := time.Parse("15:04", p.Clock); return e == nil && t.Format("15:04") == p.Clock }
		switch p.Kind {
		case "elapsed":
			if p.Amount < 1 || p.Amount > 525600 || p.Clock != "" || p.Weekday != 0 {
				return ErrInvalid
			}
		case "calendar":
			if p.Amount < 1 || p.Amount > 365 || !clockOK() || p.Weekday != 0 {
				return ErrInvalid
			}
		case "next-clock", "business-day":
			if p.Amount != 0 || !clockOK() || p.Weekday != 0 {
				return ErrInvalid
			}
		case "weekday":
			if p.Amount != 0 || !clockOK() || p.Weekday < 0 || p.Weekday > 6 {
				return ErrInvalid
			}
		default:
			return ErrInvalid
		}
	}
	return nil
}
func readScheduleSettings(q cardQueryer, p Principal) (scheduleSettings, error) {
	out := scheduleSettings{Zone: time.UTC, Shortcuts: defaultScheduleShortcuts()}
	if !p.Owner {
		return out, ErrScope
	}
	var zone, raw string
	e := q.QueryRow("SELECT value FROM user_preferences WHERE principal=? AND name='timezone'", p.ID).Scan(&zone)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return out, e
	}
	if e == nil {
		out.Zone, e = loadTimezone(zone)
		if e != nil {
			return out, e
		}
	}
	e = q.QueryRow("SELECT value FROM user_preferences WHERE principal=? AND name='schedule_shortcuts'", p.ID).Scan(&raw)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return out, e
	}
	if e == nil {
		out.Shortcuts = nil
		if strictJSON(raw, &out.Shortcuts) != nil || out.Shortcuts == nil || validateScheduleShortcuts(out.Shortcuts) != nil {
			return out, ErrInvalid
		}
	}
	encoded, e := json.Marshal(out.Shortcuts)
	if e != nil {
		return out, e
	}
	out.Version = hash(zone + "\x00" + string(encoded))
	return out, nil
}
func (s *Store) saveScheduleShortcuts(p Principal, v []ScheduleShortcut, expected string) error {
	if !p.Owner {
		return ErrScope
	}
	if e := validateScheduleShortcuts(v); e != nil {
		return e
	}
	if v == nil {
		v = []ScheduleShortcut{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	current, e := readScheduleSettings(tx, p)
	if e != nil {
		return e
	}
	if expected != current.Version {
		return ErrConflict
	}
	raw, e := json.Marshal(v)
	if e != nil {
		return e
	}
	_, e = tx.Exec("INSERT INTO user_preferences(principal,name,value) VALUES(?,'schedule_shortcuts',?) ON CONFLICT(principal,name) DO UPDATE SET value=excluded.value", p.ID, string(raw))
	if e != nil {
		return e
	}
	return tx.Commit()
}
func (p ScheduleShortcut) resolve(now time.Time, zone *time.Location) (int64, error) {
	if e := validateScheduleShortcuts([]ScheduleShortcut{p}); e != nil {
		return 0, e
	}
	if p.Kind == "elapsed" {
		return now.Add(time.Duration(p.Amount) * time.Minute).UnixMilli(), nil
	}
	local := now.In(zone)
	date := time.Date(local.Year(), local.Month(), local.Day(), 12, 0, 0, 0, time.UTC)
	switch p.Kind {
	case "calendar":
		date = date.AddDate(0, 0, p.Amount)
	case "weekday":
		days := (p.Weekday - int(date.Weekday()) + 7) % 7
		if days == 0 {
			days = 7
		}
		date = date.AddDate(0, 0, days)
	case "business-day":
		// Strictly the next Monday–Friday local date; no holiday calendar.
		date = date.AddDate(0, 0, 1)
		for date.Weekday() == time.Saturday || date.Weekday() == time.Sunday {
			date = date.AddDate(0, 0, 1)
		}
	case "next-clock":
		if local.Format("15:04") >= p.Clock {
			date = date.AddDate(0, 0, 1)
		}
	}
	due, e := parseDeferIn(date.Format("2006-01-02")+"T"+p.Clock, zone.String())
	if e != nil {
		return 0, e
	}
	if due <= now.UnixMilli() {
		return 0, ErrInvalid
	}
	return due, nil
}
func (d pageData) ScheduleRows() []shortcutRow {
	if d.ScheduleSettings == nil {
		return nil
	}
	rows := []shortcutRow{}
	for i, p := range d.ScheduleSettings.Shortcuts {
		rows = append(rows, shortcutRow{p, i + 1, false})
	}
	if len(rows) < maxScheduleShortcuts {
		rows = append(rows, shortcutRow{ScheduleShortcut{Kind: "elapsed", Amount: 480}, len(rows) + 1, true})
	}
	return rows
}
func (a *App) scheduleSettingsPage(w http.ResponseWriter, r *http.Request, s Session) {
	prefs, e := readScheduleSettings(a.store.db, owner)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.draw(w, r, pageData{Title: "Schedule shortcuts", View: "schedule-settings", CSRF: s.CSRF, ScheduleSettings: &prefs})
}
func (a *App) saveScheduleSettings(w http.ResponseWriter, r *http.Request, s Session) {
	var v []ScheduleShortcut
	switch r.PostForm.Get("operation") {
	case "reset":
		v = defaultScheduleShortcuts()
	case "save":
		n, e := strconv.Atoi(r.PostForm.Get("count"))
		if e != nil || n < 0 || n > maxScheduleShortcuts {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		rows := []shortcutRow{}
		for i := 0; i < n; i++ {
			key := strconv.Itoa(i) + "-"
			get := func(k string) string { return r.PostForm.Get(key + k) }
			if get("remove") == "1" {
				continue
			}
			name := strings.TrimSpace(get("name"))
			if name == "" && i == n-1 {
				continue
			}
			position, e := strconv.Atoi(get("position"))
			if e != nil || position < 1 || position > maxScheduleShortcuts {
				a.browserFail(w, r, ErrInvalid)
				return
			}
			kind := get("kind")
			p := ScheduleShortcut{Name: name, Kind: kind}
			switch kind {
			case "elapsed", "calendar":
				p.Amount, e = strconv.Atoi(get("amount"))
				if e != nil {
					a.browserFail(w, r, ErrInvalid)
					return
				}
			case "next-clock", "weekday", "business-day":
			default:
				a.browserFail(w, r, ErrInvalid)
				return
			}
			if kind != "elapsed" {
				p.Clock = get("clock")
			}
			if kind == "weekday" {
				p.Weekday, e = strconv.Atoi(get("weekday"))
				if e != nil {
					a.browserFail(w, r, ErrInvalid)
					return
				}
			}
			rows = append(rows, shortcutRow{p, position, false})
		}
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Position < rows[j].Position })
		for _, row := range rows {
			v = append(v, row.ScheduleShortcut)
		}
	default:
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if e := a.store.saveScheduleShortcuts(owner, v, r.PostForm.Get("preference_version")); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	http.Redirect(w, r, "/settings/schedule-shortcuts", 303)
}
func (p ScheduleShortcut) Description() string {
	switch p.Kind {
	case "elapsed":
		return fmt.Sprintf("%d minutes elapsed", p.Amount)
	case "calendar":
		return fmt.Sprintf("Local date +%d days at %s", p.Amount, p.Clock)
	case "next-clock":
		return "Next local " + p.Clock
	case "business-day":
		return "Next Monday–Friday at " + p.Clock + " (holidays not excluded)"
	case "weekday":
		return "Next " + time.Weekday(p.Weekday).String() + " at " + p.Clock
	}
	return ""
}
func (d pageData) ScheduleWeekdays() []string {
	return []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
}
