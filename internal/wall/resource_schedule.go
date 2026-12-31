package wall

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

const (
	resourceInterval = "interval"
	resourceCron     = "cron"
)

// A standard five-field expression, not a command, descriptor, or embedded
// timezone directive. The timezone is separately validated and persisted.
var resourceCronField = regexp.MustCompile(`^[A-Za-z0-9*/,\-]+$`)
var resourceCronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

func parseResourceCron(expression, zone string) (cron.Schedule, error) {
	if len(expression) > 120 || strings.TrimSpace(expression) != expression {
		return nil, ErrInvalid
	}
	fields := strings.Fields(expression)
	if len(fields) != 5 {
		return nil, ErrInvalid
	}
	for _, field := range fields {
		if !resourceCronField.MatchString(field) {
			return nil, ErrInvalid
		}
	}
	if _, e := loadTimezone(zone); e != nil {
		return nil, e
	}
	schedule, e := resourceCronParser.Parse("CRON_TZ=" + zone + " " + strings.Join(fields, " "))
	if e != nil {
		return nil, ErrInvalid
	}
	return schedule, nil
}

func (v *Resource) validateCheckSchedule() error {
	if v.ScheduleMode == "" {
		v.ScheduleMode = resourceInterval
	}
	switch v.ScheduleMode {
	case resourceInterval:
		if v.CheckMinutes == 0 {
			v.CheckMinutes = 60
		}
		if v.CheckMinutes < 5 || v.CheckMinutes > 10080 || v.ScheduleCron != "" || v.ScheduleZone != "" {
			return ErrInvalid
		}
	case resourceCron:
		if v.CheckMinutes != 0 {
			return ErrInvalid
		}
		if _, e := parseResourceCron(v.ScheduleCron, v.ScheduleZone); e != nil {
			return e
		}
	default:
		return ErrInvalid
	}
	return nil
}

func (v Resource) nextCheckAfter(after int64) (int64, error) {
	if v.ScheduleMode == resourceCron {
		schedule, e := parseResourceCron(v.ScheduleCron, v.ScheduleZone)
		if e != nil {
			return 0, e
		}
		next := schedule.Next(time.UnixMilli(after))
		// robfig/cron bounds its search to five years. One further bounded
		// search accommodates a leap-day schedule across a non-leap century.
		if next.IsZero() {
			next = schedule.Next(time.UnixMilli(after).AddDate(5, 0, 0))
		}
		if next.IsZero() {
			return 0, ErrInvalid
		}
		return next.UnixMilli(), nil
	}
	return after + int64(v.CheckMinutes)*60000, nil
}
func (v Resource) sameCheckSchedule(other Resource) bool {
	return v.ScheduleMode == other.ScheduleMode && v.CheckMinutes == other.CheckMinutes && v.ScheduleCron == other.ScheduleCron && v.ScheduleZone == other.ScheduleZone
}

type resourceScheduleFields struct {
	Mode, Preset, Cron, Zone string
	Minutes                  int
}

func (v Resource) ScheduleFields(zone *time.Location) resourceScheduleFields {
	f := resourceScheduleFields{Mode: v.ScheduleMode, Minutes: v.CheckMinutes, Cron: v.ScheduleCron, Zone: v.ScheduleZone}
	if f.Mode == "" {
		f.Mode = resourceInterval
	}
	if f.Minutes == 0 {
		f.Minutes = 60
	}
	if f.Cron == "" {
		f.Cron = "0 9 * * *"
	}
	if f.Zone == "" {
		f.Zone = "UTC"
		if zone != nil {
			f.Zone = zone.String()
		}
	}
	switch f.Minutes {
	case 5, 15, 30, 60, 120, 240, 720, 1440, 10080:
		f.Preset = strconv.Itoa(f.Minutes)
	default:
		f.Preset = "custom"
	}
	return f
}
func (d pageData) NewResourceScheduleFields() resourceScheduleFields {
	return (Resource{CheckMinutes: 60}).ScheduleFields(d.Timezone)
}
func (v Resource) CheckLabel() string {
	if v.ScheduleMode == resourceCron {
		return "Cron " + v.ScheduleCron + " · " + v.ScheduleZone
	}
	switch v.CheckMinutes {
	case 60:
		return "About hourly"
	case 1440:
		return "About daily"
	case 10080:
		return "About weekly"
	}
	if v.CheckMinutes%1440 == 0 {
		return "About every " + strconv.Itoa(v.CheckMinutes/1440) + " days"
	}
	if v.CheckMinutes%60 == 0 {
		return "About every " + strconv.Itoa(v.CheckMinutes/60) + " hours"
	}
	return "About every " + strconv.Itoa(v.CheckMinutes) + " minutes"
}

// Old HTML submissions have only check_minutes. New submissions use the
// selected branch; irrelevant inputs are intentionally ignored, including in
// browsers without :has support.
func readResourceSchedule(r *http.Request) (Resource, error) {
	v := Resource{ScheduleMode: r.FormValue("schedule_mode")}
	switch v.ScheduleMode {
	case "", resourceInterval:
		raw := r.FormValue("check_minutes")
		if preset := r.FormValue("check_preset"); preset != "" {
			if preset == "custom" {
				raw = r.FormValue("custom_check_minutes")
			} else {
				switch preset {
				case "5", "15", "30", "60", "120", "240", "720", "1440", "10080":
					raw = preset
				default:
					return v, ErrInvalid
				}
			}
			if raw == "" {
				return v, ErrInvalid
			}
		}
		if raw != "" {
			minutes, e := strconv.Atoi(raw)
			if e != nil || minutes < 5 || minutes > 10080 {
				return v, ErrInvalid
			}
			v.CheckMinutes = minutes
		}
	case resourceCron:
		v.ScheduleCron = r.FormValue("schedule_cron")
		v.ScheduleZone = r.FormValue("schedule_zone")
	default:
		return v, ErrInvalid
	}
	return v, v.validateCheckSchedule()
}
