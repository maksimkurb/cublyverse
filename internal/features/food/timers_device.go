package food

// The countdown on the household speaker: a Home Assistant timer list (the
// voice satellite shows its timers with their names and rings by itself). Every
// app timer gets its own speaker timer.

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// WithTimerList sets the Home Assistant timer list ("timer_list.…") of the
// speaker that counts the timers down; it needs WithTimerPhones.
func WithTimerList(entityID string) Option {
	return func(s *Service) { s.timerList = strings.TrimSpace(entityID) }
}

// WithTimerPlayer sets the media player ("media_player.…") of that speaker. A
// finished timer cannot be cancelled in Home Assistant, so its ring is silenced
// with a stop of the player.
func WithTimerPlayer(entityID string) Option {
	return func(s *Service) { s.timerPlayer = strings.TrimSpace(entityID) }
}

func (s *Service) speakerCounts(workspaceID string) bool {
	return s.timerList != "" && s.phonesAllowed(workspaceID)
}

// startSpeakerTimer puts a new timer on the speaker in the background, so a
// slow Home Assistant never delays the timer itself.
func (s *Service) startSpeakerTimer(row db.FoodTimer) {
	workspaceID := workspace.FormatID(row.WorkspaceID)
	if !s.speakerCounts(workspaceID) {
		return
	}
	s.inBackground(func(ctx context.Context) {
		speakerID, err := s.timerPhones.StartTimer(ctx, s.timerList, row.Label, time.Duration(row.Seconds)*time.Second)
		if err != nil {
			slog.WarnContext(ctx, "start the speaker timer failed", slog.String("error", err.Error()))
			return
		}
		cancelled, err := s.st.Queries().SetFoodTimerSpeakerID(ctx, db.SetFoodTimerSpeakerIDParams{ID: row.ID, SpeakerTimerID: speakerID})
		if err != nil {
			slog.WarnContext(ctx, "save the speaker timer failed", slog.String("error", err.Error()))
			return
		}
		// Stopped while Home Assistant was answering.
		if cancelled.Valid {
			s.removeSpeakerTimer(ctx, speakerID)
		}
	})
}

// stopSpeakerTimer removes the speaker timer of a cancelled app timer.
func (s *Service) stopSpeakerTimer(workspaceID, speakerID string) {
	if speakerID == "" || !s.speakerCounts(workspaceID) {
		return
	}
	s.inBackground(func(ctx context.Context) { s.removeSpeakerTimer(ctx, speakerID) })
}

func (s *Service) removeSpeakerTimer(ctx context.Context, speakerID string) {
	if err := s.timerPhones.StopTimer(ctx, s.timerList, speakerID); err != nil {
		slog.WarnContext(ctx, "stop the speaker timer failed", slog.String("error", err.Error()))
	}
}

func (s *Service) inBackground(fn func(context.Context)) {
	s.widgetSync.Add(1)
	go func() {
		defer s.widgetSync.Done()
		ctx, cancel := context.WithTimeout(context.Background(), timerRingTimeout)
		defer cancel()
		fn(ctx)
	}()
}

// SyncSpeakerCancels stops the app timers that were cancelled on the speaker
// (by voice or in Home Assistant). A timer that Home Assistant no longer lists
// is left alone: a restart there must not silence the phone.
func (s *Service) SyncSpeakerCancels(ctx context.Context) error {
	if !s.speakerCounts(s.timerPhonesSpace) {
		return nil
	}
	ws, err := workspace.ParseID(s.timerPhonesSpace)
	if err != nil {
		return nil
	}
	rows, err := s.st.Queries().ListRunningSpeakerTimers(ctx, ws)
	if err != nil {
		return fmt.Errorf("list speaker timers: %w", err)
	}
	if len(rows) == 0 {
		return nil
	}
	cancelled, err := s.timerPhones.CancelledTimers(ctx, s.timerList)
	if err != nil {
		return fmt.Errorf("read speaker timers: %w", err)
	}
	for _, row := range rows {
		if !slices.Contains(cancelled, row.SpeakerTimerID) {
			continue
		}
		stopped, err := s.st.Queries().CancelFoodTimer(ctx, db.CancelFoodTimerParams{ID: row.ID, WorkspaceID: ws})
		if err != nil {
			return fmt.Errorf("cancel timer: %w", err)
		}
		for _, one := range stopped {
			s.afterStop(one)
		}
	}
	return nil
}
