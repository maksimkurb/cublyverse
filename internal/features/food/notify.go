package food

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// Delivery moves food notifications to the user's messengers. It has the same
// method set as reminders.Delivery, so the same messenger adapter serves both
// features, but the interface is owned by food (DESIGN §1, §8).
type Delivery interface {
	// Send delivers message to the user over the preferred messenger.
	Send(ctx context.Context, principalID string, message unibot.Message) ([]unibot.SentMessage, error)
	// Edit replaces the delivered messages in place.
	Edit(ctx context.Context, sent []unibot.SentMessage, message unibot.Message) error
	// Delete removes the delivered messages.
	Delete(ctx context.Context, sent []unibot.SentMessage) error
}

// Notification kinds stored in food_notifications_sent.
const (
	NotifyWeekly  = "weekly"
	NotifyMorning = "morning"
)

// Scheduler defaults (DESIGN §8).
const (
	// NotifyInterval is how often the scheduler looks for due notifications.
	NotifyInterval = 5 * time.Minute
	// NotifyLateThreshold bounds a late run: a notification more than this late
	// (for example after a downtime) is skipped and recorded, never sent.
	NotifyLateThreshold = 2 * time.Hour
	// lockKeyNotify is the advisory lock key of the notification job within
	// LockClassFood.
	lockKeyNotify int32 = 2
)

// Default notification times (DESIGN §2, JSONB shapes).
const (
	DefaultWeeklyAt  = "sun 18:00"
	DefaultMorningAt = "08:00"
)

// WithDelivery sets the messenger delivery. Without one the scheduler finds
// due notifications but cannot send them; the HTTP API still works.
func WithDelivery(delivery Delivery) Option {
	return func(s *Service) {
		s.delivery = delivery
	}
}

// weekdayByCode maps the weekly_at weekday to time.Weekday.
var weekdayByCode = map[string]time.Weekday{
	"mon": time.Monday,
	"tue": time.Tuesday,
	"wed": time.Wednesday,
	"thu": time.Thursday,
	"fri": time.Friday,
	"sat": time.Saturday,
	"sun": time.Sunday,
}

// parseWeeklyAt parses "sun 18:00" into the weekday and the wall time.
func parseWeeklyAt(raw string) (time.Weekday, int, int, error) {
	parts := strings.Fields(strings.ToLower(strings.TrimSpace(raw)))
	if len(parts) != 2 {
		return time.Sunday, 0, 0, fmt.Errorf("invalid weekly_at %q", raw)
	}
	day, ok := weekdayByCode[parts[0]]
	if !ok {
		return time.Sunday, 0, 0, fmt.Errorf("invalid weekly_at %q", raw)
	}
	hour, minute, err := parseHM(parts[1])
	if err != nil {
		return time.Sunday, 0, 0, fmt.Errorf("invalid weekly_at %q", raw)
	}
	return day, hour, minute, nil
}

// parseMorningAt parses "08:00" into the wall time.
func parseMorningAt(raw string) (int, int, error) {
	return parseHM(strings.TrimSpace(raw))
}

func parseHM(raw string) (int, int, error) {
	var hour, minute int
	if _, err := fmt.Sscanf(raw, "%d:%d", &hour, &minute); err != nil {
		return 0, 0, err
	}
	if len(raw) != 5 || raw[2] != ':' || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, 0, fmt.Errorf("invalid time %q", raw)
	}
	return hour, minute, nil
}

// notifySchedule is the due state of one notification kind at one instant.
type notifySchedule struct {
	// Due means the scheduled time has come and the run is still within the
	// late threshold.
	Due bool
	// Late means the scheduled time of today passed more than the threshold
	// ago: the run records the date and sends nothing.
	Late bool
	// Scheduled is the local scheduled instant of today.
	Scheduled time.Time
	// ForDate is the local send date (YYYY-MM-DD).
	ForDate string
}

// weeklySchedule reports whether the weekly notification is due at now. now is
// an instant; loc is the space time zone. A broken weekly_at never fires.
func weeklySchedule(now time.Time, loc *time.Location, n Notify) notifySchedule {
	day, hour, minute, err := parseWeeklyAt(n.WeeklyAt)
	if err != nil || !n.Weekly {
		return notifySchedule{}
	}
	local := now.In(loc)
	if local.Weekday() != day {
		return notifySchedule{}
	}
	y, m, d := local.Date()
	scheduled := time.Date(y, m, d, hour, minute, 0, 0, loc)
	return classifySchedule(local, scheduled)
}

// morningSchedule reports whether the morning notification is due at now.
func morningSchedule(now time.Time, loc *time.Location, n Notify) notifySchedule {
	hour, minute, err := parseMorningAt(n.MorningAt)
	if err != nil || !n.Morning {
		return notifySchedule{}
	}
	local := now.In(loc)
	y, m, d := local.Date()
	scheduled := time.Date(y, m, d, hour, minute, 0, 0, loc)
	return classifySchedule(local, scheduled)
}

// classifySchedule compares the local now with today's scheduled instant.
func classifySchedule(local, scheduled time.Time) notifySchedule {
	out := notifySchedule{Scheduled: scheduled, ForDate: scheduled.Format("2006-01-02")}
	if local.Before(scheduled) {
		return out
	}
	if local.Sub(scheduled) > NotifyLateThreshold {
		out.Late = true
		return out
	}
	out.Due = true
	return out
}

// decodeNotify parses the raw notify JSON of one member. A missing or broken
// value means the defaults (everything off): notifications stay silent rather
// than firing on a corrupt row.
func decodeNotify(raw []byte) Notify {
	notify := defaultNotify()
	if len(raw) == 0 {
		return notify
	}
	var decoded Notify
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return defaultNotify()
	}
	if decoded.WeeklyAt == "" {
		decoded.WeeklyAt = DefaultWeeklyAt
	}
	if decoded.MorningAt == "" {
		decoded.MorningAt = DefaultMorningAt
	}
	return decoded
}

// nextWeekMonday returns the Monday after the week containing today (UTC days;
// today is already a local midnight in the space zone, see spaceToday).
func nextWeekMonday(today time.Time) time.Time {
	monday := today
	for monday.Weekday() != time.Monday {
		monday = monday.AddDate(0, 0, -1)
	}
	return monday.AddDate(0, 0, 7)
}

// plural picks the Russian form for a number: 1 позиция, 3 позиции, 5 позиций.
func plural(number int, one, few, many string) string {
	mod100 := number % 100
	if mod100 >= 11 && mod100 <= 14 {
		return many
	}
	switch number % 10 {
	case 1:
		return one
	case 2, 3, 4:
		return few
	default:
		return many
	}
}

// weeklyMessage is the "План на неделю готов" text: the count is the
// un-bought, un-hidden explicit shopping lines of the week; an empty list
// stays out of the text.
func weeklyMessage(count int) unibot.Message {
	text := "План на неделю готов"
	if count > 0 {
		text = fmt.Sprintf("План на неделю готов, в покупках %d %s", count, plural(count, "позиция", "позиции", "позиций"))
	}
	return unibot.Message{
		Text: text,
		HTML: unibot.EscapeHTML(text),
	}
}

// morningMessage lists today's dishes and the freezer products the family
// needs to take out for today and tomorrow.
func morningMessage(today []string, freezer []string) unibot.Message {
	var text strings.Builder
	text.WriteString("Сегодня готовим: ")
	text.WriteString(strings.Join(today, ", "))
	if len(freezer) > 0 {
		text.WriteString("\nДостаньте из морозилки: ")
		text.WriteString(strings.Join(freezer, ", "))
	}
	return unibot.Message{
		Text: text.String(),
		HTML: unibot.EscapeHTML(text.String()),
	}
}
