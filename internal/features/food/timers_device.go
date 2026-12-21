package food

// The countdown on the household speaker (a Qingping CGS2 and alike, which
// takes {"action":"start","seconds":N} on "<topic>/timer/set" over MQTT, sent
// through Home Assistant). The device has one timer, so it shows the running
// timer that ends first; it rings by itself.

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// timerHandover lets the device ring before the next timer replaces it (a new
// countdown silences the ring).
const timerHandover = time.Minute

// deviceState is what the speaker was last told. It lives in memory: after a
// restart the device keeps counting on its own.
type deviceState struct {
	timerID string
	// holdUntil delays handing the device the next timer while it rings.
	holdUntil time.Time
}

// WithTimerDevice sets the MQTT base topic of the speaker that counts the
// timers down; it needs WithTimerPhones. Empty switches it off.
func WithTimerDevice(topic string) Option {
	return func(s *Service) { s.timerDeviceTopic = strings.Trim(strings.TrimSpace(topic), "/") }
}

// scheduleDeviceSync updates the speaker in the background, so a slow Home
// Assistant never delays the timer itself.
func (s *Service) scheduleDeviceSync(workspaceID, cancelledID string) {
	if s.timerDeviceTopic == "" || !s.phonesAllowed(workspaceID) {
		return
	}
	s.widgetSync.Add(1)
	go func() {
		defer s.widgetSync.Done()
		ctx, cancel := context.WithTimeout(context.Background(), timerRingTimeout)
		defer cancel()
		s.syncDevice(ctx, workspaceID, cancelledID)
	}()
}

// syncDevice hands the speaker the nearest running timer. cancelledID is the
// timer the user just stopped, so the device can be reset with it.
func (s *Service) syncDevice(ctx context.Context, workspaceID, cancelledID string) {
	s.deviceMu.Lock()
	defer s.deviceMu.Unlock()
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return
	}
	now := s.now()
	rows, err := s.st.Queries().ListFoodTimers(ctx, db.ListFoodTimersParams{WorkspaceID: ws, FiredSince: now})
	if err != nil {
		slog.WarnContext(ctx, "list timers for the speaker failed", slog.String("error", err.Error()))
		return
	}
	command := map[string]any{"action": "reset"}
	next := ""
	for _, row := range rows { // ordered by the end time
		if !row.FiredAt.Valid && row.EndsAt.After(now) {
			next = workspace.FormatID(row.ID)
			command = map[string]any{"action": "start", "seconds": int(math.Ceil(row.EndsAt.Sub(now).Seconds()))}
			break
		}
	}
	current := s.device.timerID
	switch {
	case next != "" && next == current:
		return
	case next == "" && (cancelledID == "" || current != "" && current != cancelledID):
		return
	}
	payload, err := json.Marshal(command)
	if err != nil {
		return
	}
	if err := s.timerPhones.Publish(ctx, s.timerDeviceTopic+"/timer/set", string(payload)); err != nil {
		slog.WarnContext(ctx, "set the speaker timer failed", slog.String("error", err.Error()))
		return
	}
	s.device = deviceState{timerID: next}
}

// holdDevice notes that the speaker is ringing for the fired timer.
func (s *Service) holdDevice(timerID string) {
	s.deviceMu.Lock()
	defer s.deviceMu.Unlock()
	if s.device.timerID == timerID {
		s.device.holdUntil = s.now().Add(timerHandover)
	}
}

// handOverDevice gives the speaker the next timer once the ring had its time.
func (s *Service) handOverDevice(ctx context.Context) {
	s.deviceMu.Lock()
	due := !s.device.holdUntil.IsZero() && !s.now().Before(s.device.holdUntil)
	if due {
		s.device.holdUntil = time.Time{}
	}
	s.deviceMu.Unlock()
	if due {
		s.syncDevice(ctx, s.timerPhonesSpace, "")
	}
}
