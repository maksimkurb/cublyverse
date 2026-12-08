package reminders

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/reminders/schedule"
)

// layoutOffset is the ISO 8601 UTC offset of the time package: Z or ±hh:mm.
const layoutOffset = "Z07:00"

// errMCPTimeFormat is the answer to a time without an explicit offset. MCP
// clients run anywhere, so a bare wall clock is ambiguous and is refused.
var errMCPTimeFormat = errors.New("time must be ISO 8601 with an explicit UTC offset, " +
	"for example 09:30+03:00, 09:30Z or 2026-12-09T09:30:00+03:00")

// mcpTime is a time of an MCP call: a wall clock in a fixed UTC offset and,
// when the caller sent a full date-time, the date in that offset.
type mcpTime struct {
	hour, minute int
	offset       *time.Location
	date         schedule.Date
}

// parseMCPTime accepts an RFC 3339 date-time or an ISO 8601 time HH:MM
// followed by Z or ±hh:mm.
func parseMCPTime(raw string) (mcpTime, error) {
	raw = strings.TrimSpace(raw)
	if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
		if parsed.Second() != 0 || parsed.Nanosecond() != 0 {
			return mcpTime{}, errors.New("time must be a whole minute: reminders fire at HH:MM")
		}
		return mcpTime{
			hour:   parsed.Hour(),
			minute: parsed.Minute(),
			offset: parsed.Location(),
			date:   schedule.DateOf(parsed, parsed.Location()),
		}, nil
	}
	if len(raw) <= len("15:04") {
		return mcpTime{}, errMCPTimeFormat
	}
	hour, minute, err := schedule.ParseHHMM(raw[:len("15:04")])
	if err != nil {
		return mcpTime{}, errMCPTimeFormat
	}
	zone, err := time.Parse(layoutOffset, raw[len("15:04"):])
	if err != nil {
		return mcpTime{}, errMCPTimeFormat
	}
	return mcpTime{hour: hour, minute: minute, offset: zone.Location()}, nil
}

// offsetSeconds is the offset east of UTC.
func (t mcpTime) offsetSeconds() int {
	_, seconds := time.Unix(0, 0).In(t.offset).Zone()
	return seconds
}

// fixedZone names the IANA zone of the offset. Etc/GMT zones exist for whole
// hours only and have the inverted sign (Etc/GMT-3 is UTC+3); any other offset
// needs an explicit IANA time zone from the caller.
func (t mcpTime) fixedZone() (string, error) {
	seconds := t.offsetSeconds()
	if seconds == 0 {
		return "UTC", nil
	}
	hours := seconds / 3600
	if seconds%3600 != 0 || hours < -12 || hours > 14 {
		return "", fmt.Errorf("offset %s is not a whole hour: pass timezone as an IANA name such as Asia/Kolkata",
			time.Unix(0, 0).In(t.offset).Format(layoutOffset))
	}
	return fmt.Sprintf("Etc/GMT%+d", -hours), nil
}

// in converts the time into the wall clock of zone. The day of the conversion
// is the date of the input, else refDate (YYYY-MM-DD in zone), else today; it
// matters only around a daylight saving change. The returned date is the day of
// the instant in zone.
func (t mcpTime) in(zone, refDate string, now time.Time) (hhmm, date string, err error) {
	loc, err := schedule.LoadLocation(zone)
	if err != nil {
		return "", "", err
	}
	day := t.date
	if day.IsZero() && refDate != "" {
		if day, err = schedule.ParseDate(refDate); err != nil {
			return "", "", err
		}
	}
	if day.IsZero() {
		day = schedule.DateOf(now, loc)
	}
	instant := time.Date(day.Year, day.Month, day.Day, t.hour, t.minute, 0, 0, t.offset).In(loc)
	return instant.Format("15:04"), schedule.DateOf(instant, loc).String(), nil
}

// formatMCPClock renders the wall clock of a reminder with the offset its zone
// has at the reference instant (the next firing, else now): 09:30+03:00.
func formatMCPClock(hhmm string, loc *time.Location, at time.Time) string {
	return hhmm + at.In(loc).Format(layoutOffset)
}

// mcpLocation is the zone outputs are rendered in; UTC when the stored name
// cannot be loaded, so a read never fails on a corrupt row.
func mcpLocation(zone string) *time.Location {
	loc, err := schedule.LoadLocation(zone)
	if err != nil {
		return time.UTC
	}
	return loc
}
