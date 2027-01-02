package wall

import (
	"regexp"
	"strings"
	"time"
)

// Queries persist an absolute UTC instant, independent of the current account
// zone or the agent making the request. Millisecond precision matches storage.
var absoluteQueryTime = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,3})?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

func parseQueryInstant(raw string) (time.Time, error) {
	if !absoluteQueryTime.MatchString(raw) {
		return time.Time{}, ErrInvalid
	}
	t, e := time.Parse(time.RFC3339Nano, raw)
	if e != nil || t.Year() < 1970 || t.Nanosecond()%int(time.Millisecond) != 0 {
		return time.Time{}, ErrInvalid
	}
	return t, nil
}
func dateQueryField(field string) bool {
	switch strings.ToLower(field) {
	case "updated.before", "updated.after", "created.before", "created.after", "unread.before", "unread.after":
		return true
	}
	return false
}
func (s *Store) queryOperand(field, value string) (string, error) {
	if !dateQueryField(field) {
		return value, nil
	}
	if t, e := parseQueryInstant(value); e == nil {
		return t.UTC().Format(time.RFC3339Nano), nil
	}
	loc, _, e := s.userTimezone(owner)
	if e != nil {
		return "", e
	}
	stamp, e := parseDeferIn(value, loc.String())
	if e != nil || stamp == 0 {
		return "", ErrInvalid
	}
	return time.UnixMilli(stamp).UTC().Format(time.RFC3339Nano), nil
}
func (s *Store) addQueryOperand(search, field, value string, exclude bool) (string, error) {
	v, e := s.queryOperand(field, value)
	if e != nil {
		return "", e
	}
	return addCardSearchTerm(search, field, v, exclude)
}
