package food

// Cooking timers (docs/food/DESIGN.md, timers). The server keeps them, so
// leaving the page loses nothing. When one is due the member who started it
// gets a chat message and, when they picked a phone, a Home Assistant alarm.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/maksimkurb/cublyverse/internal/homeassistant"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

const (
	// MaxTimerSeconds is the longest timer: a day.
	MaxTimerSeconds = 24 * 3600
	timerMaxLabel   = 120
	timerMaxRunning = 20
	// timerStale bounds a late ring (after a downtime): older ones stay quiet.
	timerStale = time.Hour
	// timerKeep is how long finished timers are kept.
	timerKeep = 7 * 24 * time.Hour
	// timerSpeakerSync is how often cancels made on the speaker are read.
	timerSpeakerSync = 3 * time.Second
	// timerTick is how often the scheduler looks for due timers.
	timerTick        = 2 * time.Second
	timerRingTimeout = 30 * time.Second
	// timerRingLimit is when a speaker is surely quiet by itself: a later
	// dismissal must not stop what it plays by then.
	timerRingLimit = 10 * time.Minute
)

// TimerPhones is the part of Home Assistant the timers use.
type TimerPhones interface {
	Phones(ctx context.Context) ([]homeassistant.Phone, error)
	Ring(ctx context.Context, service, platform string, alarm homeassistant.Alarm) error
	Speakers(ctx context.Context) ([]homeassistant.Speaker, error)
	Announce(ctx context.Context, entityIDs []string, message string) error
	StartTimer(ctx context.Context, list, name string, duration time.Duration) (string, error)
	StopTimer(ctx context.Context, list, timerID string) error
	StopPlayer(ctx context.Context, entityID string) error
	ClearAlarm(ctx context.Context, service, tag string) error
	CancelledTimers(ctx context.Context, list string) ([]string, error)
}

// WithTimerPhones connects Home Assistant for the members of one space: the
// instance belongs to one household, so no other space may list or ring its
// phones.
func WithTimerPhones(phones TimerPhones, workspaceID string) Option {
	return func(s *Service) {
		s.timerPhones = phones
		s.timerPhonesSpace = strings.TrimSpace(workspaceID)
	}
}

// Timer is one cooking timer.
type Timer struct {
	ID      string
	Label   string
	Seconds int
	EndsAt  time.Time
	Rung    bool
}

// TimerPhone is the phone a member picked.
type TimerPhone struct {
	Service  string
	Platform string
}

// TimerPhoneSettings tells the client what it can offer.
type TimerPhoneSettings struct {
	// Available is false when the space has no Home Assistant.
	Available bool
	Phones    []homeassistant.Phone
	Selected  *TimerPhone
	// Speakers are the voice satellites; SelectedSpeakers, shared by the
	// space, are the ones that announce a due timer.
	Speakers         []homeassistant.Speaker
	SelectedSpeakers []string
}

func timerFromRow(row db.FoodTimer) Timer {
	return Timer{
		ID: workspace.FormatID(row.ID), Label: row.Label, Seconds: int(row.Seconds),
		EndsAt: row.EndsAt, Rung: row.FiredAt.Valid,
	}
}

// StartTimer starts a timer of the space for the caller.
func (s *Service) StartTimer(ctx context.Context, userID, workspaceID, label string, seconds int) (Timer, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return Timer{}, err
	}
	label = strings.TrimSpace(label)
	if label == "" {
		label = "Таймер"
	}
	if utf8.RuneCountInString(label) > timerMaxLabel {
		label = string([]rune(label)[:timerMaxLabel])
	}
	if seconds < 1 || seconds > MaxTimerSeconds {
		return Timer{}, invalid("Таймер можно поставить на срок от секунды до суток.")
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return Timer{}, workspace.ErrNotFound
	}
	running, err := s.st.Queries().CountRunningFoodTimers(ctx, ws)
	if err != nil {
		return Timer{}, fmt.Errorf("count timers: %w", err)
	}
	if running >= timerMaxRunning {
		return Timer{}, invalid("Уже идёт %d таймеров — остановите лишние.", running)
	}
	row, err := s.st.Queries().CreateFoodTimer(ctx, db.CreateFoodTimerParams{
		WorkspaceID: ws, UserID: parseUser(userID), Label: label, Seconds: int32(seconds),
		EndsAt: s.now().Add(time.Duration(seconds) * time.Second),
	})
	if err != nil {
		return Timer{}, fmt.Errorf("create timer: %w", err)
	}
	s.startSpeakerTimer(row)
	s.announceStart(ctx, userID, workspaceID, row)
	return timerFromRow(row), nil
}

// announceStart messages the member who started the timer, so the chat keeps
// when it began even if the alarm is missed. Best effort, in the background.
func (s *Service) announceStart(ctx context.Context, userID, workspaceID string, row db.FoodTimer) {
	if s.queue == nil {
		return
	}
	_, loc, err := s.planLocation(ctx, userID, workspaceID)
	if err != nil {
		loc = time.UTC
	}
	start := row.EndsAt.Add(-time.Duration(row.Seconds) * time.Second)
	text := fmt.Sprintf("%s — %s, с %s до %s", row.Label, describeTimer(int(row.Seconds)),
		start.In(loc).Format("15:04"), row.EndsAt.In(loc).Format("15:04"))
	s.inBackground(func(ctx context.Context) {
		s.sendTimerMessage(ctx, row, topicTimerStart, "⏳", "Таймер запущен", text, "Остановить")
	})
}

// Timers lists the running timers of the space and the rung ones until somebody
// dismisses them.
func (s *Service) Timers(ctx context.Context, userID, workspaceID string) ([]Timer, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return nil, err
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return nil, workspace.ErrNotFound
	}
	rows, err := s.st.Queries().ListFoodTimers(ctx, ws)
	if err != nil {
		return nil, fmt.Errorf("list timers: %w", err)
	}
	out := make([]Timer, 0, len(rows))
	for _, row := range rows {
		out = append(out, timerFromRow(row))
	}
	return out, nil
}

// CancelTimer stops a running timer or dismisses a rung one. Cancelling twice
// is not an error.
func (s *Service) CancelTimer(ctx context.Context, userID, workspaceID, timerID string) error {
	_, err := s.stopTimer(ctx, userID, workspaceID, timerID)
	return err
}

// stopTimer reports whether this call stopped the timer.
func (s *Service) stopTimer(ctx context.Context, userID, workspaceID, timerID string) (bool, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return false, err
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return false, workspace.ErrNotFound
	}
	id, err := workspace.ParseID(timerID)
	if err != nil {
		return false, invalid("Такого таймера нет.")
	}
	rows, err := s.st.Queries().CancelFoodTimer(ctx, db.CancelFoodTimerParams{ID: id, WorkspaceID: ws})
	if err != nil {
		return false, fmt.Errorf("cancel timer: %w", err)
	}
	for _, row := range rows {
		s.afterStop(row)
	}
	return len(rows) > 0, nil
}

// afterStop silences what still rings and closes the chat messages, in the
// background.
func (s *Service) afterStop(row db.FoodTimer) {
	workspaceID := workspace.FormatID(row.WorkspaceID)
	s.stopSpeakerTimer(workspaceID, row.SpeakerTimerID)
	if row.FiredAt.Valid && s.phonesAllowed(workspaceID) {
		s.inBackground(func(ctx context.Context) { s.silence(ctx, row) })
	}
	s.inBackground(func(ctx context.Context) { s.closeTimerMessages(ctx, row) })
}

// silence stops the ring of a due timer on the speaker and takes the alarm off
// the phone.
func (s *Service) silence(ctx context.Context, row db.FoodTimer) {
	if s.timerPlayer != "" && row.SpeakerTimerID != "" && s.now().Sub(row.FiredAt.Time) < timerRingLimit {
		if err := s.timerPhones.StopPlayer(ctx, s.timerPlayer); err != nil {
			slog.WarnContext(ctx, "silence the speaker failed", slog.String("error", err.Error()))
		}
	}
	phone, err := s.timerPhone(ctx, workspace.FormatID(row.UserID), workspace.FormatID(row.WorkspaceID))
	if err == nil && phone != nil {
		err = s.timerPhones.ClearAlarm(ctx, phone.Service, timerTag(row))
	}
	if err != nil {
		slog.WarnContext(ctx, "clear the phone alarm failed", slog.String("error", err.Error()))
	}
}

// timerTag ties the phone notification to its timer.
func timerTag(row db.FoodTimer) string { return "cubly-timer-" + workspace.FormatID(row.ID) }

// noPhoneHint is what the assistant passes on after starting a timer for a
// member who has not picked a phone yet; empty when nothing is missing.
func (s *Service) noPhoneHint(ctx context.Context, userID, workspaceID string) string {
	if !s.phonesAllowed(workspaceID) {
		return ""
	}
	if phone, err := s.timerPhone(ctx, userID, workspaceID); err != nil || phone != nil {
		return ""
	}
	return "Телефон не выбран, на него таймер не позвонит. Выбрать: настройки «Покушать» → «Сигналы таймера»."
}

// phonesAllowed reports whether the space may use Home Assistant.
func (s *Service) phonesAllowed(workspaceID string) bool {
	return s.timerPhones != nil && s.timerPhonesSpace != "" && strings.EqualFold(s.timerPhonesSpace, workspaceID)
}

// TimerPhoneSettings lists the phones of Home Assistant and the caller's pick.
func (s *Service) TimerPhoneSettings(ctx context.Context, userID, workspaceID string) (TimerPhoneSettings, error) {
	out := TimerPhoneSettings{Phones: []homeassistant.Phone{}, Speakers: []homeassistant.Speaker{}, SelectedSpeakers: []string{}}
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return out, err
	}
	if !s.phonesAllowed(workspaceID) {
		return out, nil
	}
	out.Available = true
	selected, err := s.timerPhone(ctx, userID, workspaceID)
	if err != nil {
		return out, err
	}
	out.Selected = selected
	if out.SelectedSpeakers, err = s.timerSpeakers(ctx, workspaceID); err != nil {
		return out, err
	}
	if speakers, err := s.timerPhones.Speakers(ctx); err != nil {
		slog.WarnContext(ctx, "list timer speakers failed", slog.String("error", err.Error()))
	} else {
		out.Speakers = speakers
	}
	phones, err := s.timerPhones.Phones(ctx)
	if err != nil {
		// The pick stays visible while Home Assistant is down.
		slog.WarnContext(ctx, "list timer phones failed", slog.String("error", err.Error()))
		return out, nil
	}
	out.Phones = phones
	return out, nil
}

func (s *Service) timerPhone(ctx context.Context, userID, workspaceID string) (*TimerPhone, error) {
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return nil, workspace.ErrNotFound
	}
	row, err := s.st.Queries().GetFoodTimerPhone(ctx, db.GetFoodTimerPhoneParams{WorkspaceID: ws, UserID: parseUser(userID)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get timer phone: %w", err)
	}
	return &TimerPhone{Service: row.Service, Platform: row.Platform}, nil
}

// SetTimerPhone stores the caller's phone; an empty service clears it.
func (s *Service) SetTimerPhone(ctx context.Context, userID, workspaceID, service, platform string) error {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return err
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return workspace.ErrNotFound
	}
	if service == "" {
		if err := s.st.Queries().DeleteFoodTimerPhone(ctx, db.DeleteFoodTimerPhoneParams{WorkspaceID: ws, UserID: parseUser(userID)}); err != nil {
			return fmt.Errorf("delete timer phone: %w", err)
		}
		return nil
	}
	if !s.phonesAllowed(workspaceID) {
		return invalid("Уведомления на телефон не настроены.")
	}
	if platform != homeassistant.PlatformAndroid && platform != homeassistant.PlatformIOS {
		return invalid("Выберите тип телефона: Android или iPhone.")
	}
	phones, err := s.timerPhones.Phones(ctx)
	if err != nil {
		slog.WarnContext(ctx, "list timer phones failed", slog.String("error", err.Error()))
		return invalid("Home Assistant сейчас недоступен.")
	}
	for _, phone := range phones {
		if phone.Service == service {
			if err := s.st.Queries().UpsertFoodTimerPhone(ctx, db.UpsertFoodTimerPhoneParams{
				WorkspaceID: ws, UserID: parseUser(userID), Service: service, Platform: platform,
			}); err != nil {
				return fmt.Errorf("save timer phone: %w", err)
			}
			return nil
		}
	}
	return invalid("Такого телефона нет в Home Assistant.")
}

func (s *Service) timerSpeakers(ctx context.Context, workspaceID string) ([]string, error) {
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return nil, workspace.ErrNotFound
	}
	ids, err := s.st.Queries().ListFoodTimerSpeakers(ctx, ws)
	if err != nil {
		return nil, fmt.Errorf("list timer speakers: %w", err)
	}
	return ids, nil
}

// SetTimerSpeakers replaces the speakers of the space that announce due
// timers; an empty list switches the announcements off.
func (s *Service) SetTimerSpeakers(ctx context.Context, userID, workspaceID string, entityIDs []string) error {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return err
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return workspace.ErrNotFound
	}
	if !s.phonesAllowed(workspaceID) {
		return invalid("Уведомления через Home Assistant не настроены.")
	}
	if len(entityIDs) > 0 {
		speakers, err := s.timerPhones.Speakers(ctx)
		if err != nil {
			slog.WarnContext(ctx, "list timer speakers failed", slog.String("error", err.Error()))
			return invalid("Home Assistant сейчас недоступен.")
		}
		for _, id := range entityIDs {
			if !slices.ContainsFunc(speakers, func(sp homeassistant.Speaker) bool { return sp.EntityID == id }) {
				return invalid("Такой колонки нет в Home Assistant.")
			}
		}
	}
	return s.st.InTx(ctx, func(q *db.Queries) error {
		if err := q.DeleteFoodTimerSpeakers(ctx, ws); err != nil {
			return fmt.Errorf("delete timer speakers: %w", err)
		}
		for _, id := range entityIDs {
			if err := q.AddFoodTimerSpeaker(ctx, db.AddFoodTimerSpeakerParams{WorkspaceID: ws, EntityID: id}); err != nil {
				return fmt.Errorf("save timer speaker: %w", err)
			}
		}
		return nil
	})
}

// TestTimerPhone rings the caller's phone and the selected speakers once.
func (s *Service) TestTimerPhone(ctx context.Context, userID, workspaceID string) error {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return err
	}
	if !s.phonesAllowed(workspaceID) {
		return invalid("Уведомления на телефон не настроены.")
	}
	phone, err := s.timerPhone(ctx, userID, workspaceID)
	if err != nil {
		return err
	}
	speakers, err := s.timerSpeakers(ctx, workspaceID)
	if err != nil {
		return err
	}
	if phone == nil && len(speakers) == 0 {
		return invalid("Сначала выберите телефон или колонку.")
	}
	if err := s.alert(ctx, phone, speakers, homeassistant.Alarm{
		Title: "Проверка таймера", Text: "Так прозвучит таймер", Tag: "cubly-timer-test",
	}); err != nil {
		slog.WarnContext(ctx, "test timer alert failed", slog.String("error", err.Error()))
		return invalid("Не получилось отправить сигнал: Home Assistant не ответил.")
	}
	return nil
}

// alert rings the phone and announces on the speakers; a failure of one does
// not stop the other.
func (s *Service) alert(ctx context.Context, phone *TimerPhone, speakers []string, alarm homeassistant.Alarm) error {
	var errs []error
	if len(speakers) > 0 {
		errs = append(errs, s.timerPhones.Announce(ctx, speakers, alarm.Title+". "+alarm.Text))
	}
	if phone != nil {
		errs = append(errs, s.timerPhones.Ring(ctx, phone.Service, phone.Platform, alarm))
	}
	return errors.Join(errs...)
}

// RingDueTimers claims the due timers and alerts their owners. The scheduler
// calls it every timerTick; tests call it directly.
func (s *Service) RingDueTimers(ctx context.Context) error {
	now := s.now()
	rows, err := s.st.Queries().ClaimDueFoodTimers(ctx, now)
	if err != nil {
		return fmt.Errorf("claim due timers: %w", err)
	}
	for _, row := range rows {
		if now.Sub(row.EndsAt) > timerStale {
			continue
		}
		s.widgetSync.Add(1)
		go func() {
			defer s.widgetSync.Done()
			ringCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timerRingTimeout)
			defer cancel()
			s.ringTimer(ringCtx, row)
		}()
	}
	return nil
}

// ringTimer is best effort: one failed channel never blocks the other.
func (s *Service) ringTimer(ctx context.Context, row db.FoodTimer) {
	userID, workspaceID := workspace.FormatID(row.UserID), workspace.FormatID(row.WorkspaceID)
	// A member who left gets nothing.
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return
	}
	text := row.Label + " — " + describeTimer(int(row.Seconds)) + " прошло"
	if s.phonesAllowed(workspaceID) {
		phone, err := s.timerPhone(ctx, userID, workspaceID)
		if err != nil {
			slog.WarnContext(ctx, "ring timer phone failed", slog.String("error", err.Error()))
		}
		speakers, err := s.timerSpeakers(ctx, workspaceID)
		if err != nil {
			slog.WarnContext(ctx, "announce timer failed", slog.String("error", err.Error()))
		}
		if err := s.alert(ctx, phone, speakers, homeassistant.Alarm{
			Title: "Таймер готов", Text: text, Tag: timerTag(row),
		}); err != nil {
			slog.WarnContext(ctx, "timer alert failed", slog.String("error", err.Error()))
		}
	}
	s.sendTimerMessage(ctx, row, topicTimerRing, "⏰", "Таймер готов", text, "Отключить")
}

// describeTimer renders a duration as «1 ч 5 мин» or «30 с».
func describeTimer(seconds int) string {
	parts := []string{}
	if h := seconds / 3600; h > 0 {
		parts = append(parts, strconv.Itoa(h)+" ч")
	}
	if m := seconds % 3600 / 60; m > 0 {
		parts = append(parts, strconv.Itoa(m)+" мин")
	}
	if sec := seconds % 60; sec > 0 {
		parts = append(parts, strconv.Itoa(sec)+" с")
	}
	return strings.Join(parts, " ")
}

// timersJob rings the due timers. The claim is one statement, so it needs no
// lock between replicas.
type timersJob struct {
	service *Service
	logger  *slog.Logger
}

// Name identifies the job in logs.
func (j *timersJob) Name() string { return "food.timers" }

// Run ticks until ctx ends.
func (j *timersJob) Run(ctx context.Context) error {
	ticker := time.NewTicker(timerTick)
	defer ticker.Stop()
	cleanup := time.NewTicker(time.Hour)
	defer cleanup.Stop()
	speaker := time.NewTicker(timerSpeakerSync)
	defer speaker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := j.service.RingDueTimers(ctx); err != nil && ctx.Err() == nil {
				j.logger.ErrorContext(ctx, "food timers failed", slog.String("error", err.Error()))
			}
		case <-speaker.C:
			if err := j.service.SyncSpeakerCancels(ctx); err != nil && ctx.Err() == nil {
				j.logger.WarnContext(ctx, "food speaker sync failed", slog.String("error", err.Error()))
			}
		case <-cleanup.C:
			if _, err := j.service.st.Queries().DeleteOldFoodTimers(ctx, j.service.now().Add(-timerKeep)); err != nil && ctx.Err() == nil {
				j.logger.WarnContext(ctx, "delete old timers failed", slog.String("error", err.Error()))
			}
		}
	}
}
