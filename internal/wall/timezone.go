package wall

import (
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata"
)

//go:embed schema-user-preferences.sql
var schemaUserPreferences string

// Zone names from the Go distribution's IANA zoneinfo.zip; manual entry is
// validated by time.LoadLocation, including any names added by newer tzdata.
//
//go:embed timezone-names.txt
var timezoneNames string

var timezonePattern = regexp.MustCompile("^[A-Za-z0-9_+-]+(/[A-Za-z0-9_+-]+)*$")

func loadTimezone(name string) (*time.Location, error) {
	if len(name) > 128 || name == "Local" || !timezonePattern.MatchString(name) {
		return nil, ErrInvalid
	}
	loc, e := time.LoadLocation(name)
	if e != nil {
		return nil, ErrInvalid
	}
	return loc, nil
}

func (s *Store) userTimezone(p Principal) (*time.Location, bool, error) {
	if !p.Owner {
		return time.UTC, false, ErrScope
	}
	var name string
	e := s.db.QueryRow("SELECT value FROM user_preferences WHERE principal=? AND name='timezone'", p.ID).Scan(&name)
	if errors.Is(e, sql.ErrNoRows) {
		return time.UTC, false, nil
	}
	if e != nil {
		return time.UTC, false, e
	}
	loc, e := loadTimezone(name)
	if e != nil {
		return time.UTC, true, e
	}
	return loc, true, nil
}

func (s *Store) setUserTimezone(p Principal, name string, auto bool) (bool, error) {
	if !p.Owner {
		return false, ErrScope
	}
	if _, e := loadTimezone(name); e != nil {
		return false, e
	}
	statement := "INSERT INTO user_preferences(principal,name,value) VALUES(?,'timezone',?) ON CONFLICT(principal,name) DO UPDATE SET value=excluded.value"
	if auto {
		// Browser detection can initialize an unset preference, but never
		// overwrite a choice or race an explicit save.
		statement = "INSERT INTO user_preferences(principal,name,value) VALUES(?,'timezone',?) ON CONFLICT(principal,name) DO NOTHING"
	}
	result, e := s.db.Exec(statement, p.ID, name)
	if e != nil {
		return false, e
	}
	n, e := result.RowsAffected()
	return n != 0, e
}

func (a *App) timezonePage(w http.ResponseWriter, r *http.Request, s Session) {
	a.draw(w, r, pageData{Title: "Time zone", View: "timezone-settings", CSRF: s.CSRF, TimezoneNames: strings.Fields(timezoneNames)})
}
func (a *App) saveTimezone(w http.ResponseWriter, r *http.Request, s Session) {
	if _, e := a.store.setUserTimezone(owner, r.FormValue("timezone"), false); e != nil {
		a.browserError(w, r, http.StatusBadRequest, "Choose a valid IANA time zone, such as Australia/Melbourne or UTC.")
		return
	}
	a.changed("")
	http.Redirect(w, r, "/settings/timezone", http.StatusSeeOther)
}
func (a *App) detectTimezone(w http.ResponseWriter, r *http.Request, s Session) {
	changed, e := a.store.setUserTimezone(owner, r.FormValue("timezone"), true)
	if e != nil {
		a.fail(w, e)
		return
	}
	if changed {
		a.changed("")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func timeLocation(locations []*time.Location) *time.Location {
	if len(locations) > 0 && locations[0] != nil {
		return locations[0]
	}
	return time.UTC
}
func displayTime(t int64, locations ...*time.Location) string {
	if t == 0 {
		return ""
	}
	return time.UnixMilli(t).In(timeLocation(locations)).Format("2006-01-02 15:04 MST")
}
func displayDate(t int64, locations ...*time.Location) string {
	if t == 0 {
		return ""
	}
	return time.UnixMilli(t).In(timeLocation(locations)).Format("2006-01-02")
}
func localDateTime(t int64, locations ...*time.Location) string {
	if t == 0 {
		return ""
	}
	return time.UnixMilli(t).In(timeLocation(locations)).Format("2006-01-02T15:04:05.000")
}

// A local wall clock can represent zero or multiple instants at a DST change.
// Determine candidate instants from offsets surrounding the requested wall
// time and round-trip each through the location; never guess a DST fold.
func parseDeferIn(raw, zone string) (int64, error) {
	if raw == "" {
		return 0, nil
	}
	if zone == "" {
		zone = "UTC"
	} // Existing UTC-date form submissions.
	loc, e := loadTimezone(zone)
	if e != nil {
		return 0, e
	}
	var nominal time.Time
	for _, layout := range []string{"2006-01-02", "2006-01-02T15:04", "2006-01-02T15:04:05"} {
		nominal, e = time.Parse(layout, raw)
		if e == nil {
			break
		}
	}
	if e != nil || nominal.Year() < 1970 {
		return 0, ErrInvalid
	}
	offsets := map[int]bool{}
	for delta := -36 * time.Hour; delta <= 36*time.Hour; delta += 30 * time.Minute {
		_, offset := nominal.Add(delta).In(loc).Zone()
		offsets[offset] = true
	}
	var candidates []time.Time
	for offset := range offsets {
		v := nominal.Add(-time.Duration(offset) * time.Second)
		local := v.In(loc)
		if local.Year() == nominal.Year() && local.Month() == nominal.Month() && local.Day() == nominal.Day() && local.Hour() == nominal.Hour() && local.Minute() == nominal.Minute() && local.Second() == nominal.Second() && local.Nanosecond() == nominal.Nanosecond() {
			candidates = append(candidates, v)
		}
	}
	if len(candidates) != 1 {
		return 0, fmt.Errorf("%w: local time is ambiguous or does not exist in %s; choose another time", ErrInvalid, zone)
	}
	if candidates[0].UnixMilli() <= 0 {
		return 0, ErrInvalid
	}
	return candidates[0].UnixMilli(), nil
}
