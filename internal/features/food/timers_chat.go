package food

// The chat messages of the timers: one when a timer starts, one when it rings.
// Both carry a button that stops it, and both are rewritten once it is stopped,
// wherever that happened.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/maksimkurb/cublyverse/internal/outbox"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// ActionFoodTimerStop stops the timer of the pressed message.
const ActionFoodTimerStop = "food.timer_stop"

// Topics of the timer messages in the queue; the ref is the timer id.
const (
	topicTimerStart = "food.timer_start"
	topicTimerRing  = "food.timer_ring"
)

// timerRingTTL is how late «Таймер готов» still helps.
const timerRingTTL = 30 * time.Minute

// sendTimerMessage messages the member who started the timer. Best effort.
func (s *Service) sendTimerMessage(ctx context.Context, row db.FoodTimer, topic, icon, title, text, button string) {
	if s.queue == nil {
		return
	}
	userID, timerID := workspace.FormatID(row.UserID), workspace.FormatID(row.ID)
	ttl := timerRingTTL
	if topic == topicTimerStart {
		ttl = time.Duration(row.Seconds) * time.Second
	}
	err := s.queue.Enqueue(ctx, nil, outbox.Message{
		UserID: userID, Topic: topic, Ref: timerID, Key: topic + ":" + timerID, TTL: ttl,
		Message: unibot.Message{
			Text: icon + " " + title + ": " + text,
			HTML: icon + " <b>" + title + ":</b> " + unibot.EscapeHTML(text),
			Actions: [][]unibot.Action{{{
				ID: ActionFoodTimerStop, Label: button, Icon: "⏹",
				Kind: unibot.ActionSubmit, Style: unibot.ActionStyleDanger,
				Payload: timerID, PrincipalID: unibot.PrincipalID(userID), TTL: timerKeep,
			}}},
		},
	})
	if err != nil {
		slog.WarnContext(ctx, "queue timer message failed", slog.String("error", err.Error()))
	}
}

// timerStillRuns drops the start message of a timer that is over.
func (s *Service) timerStillRuns(ctx context.Context, d *outbox.Delivery) (bool, error) {
	row, ok, err := s.deliveredTimer(ctx, d.Ref)
	return ok && !row.CancelledAt.Valid && !row.FiredAt.Valid, err
}

// timerStillRings drops the ring of a timer that was stopped.
func (s *Service) timerStillRings(ctx context.Context, d *outbox.Delivery) (bool, error) {
	row, ok, err := s.deliveredTimer(ctx, d.Ref)
	return ok && !row.CancelledAt.Valid, err
}

func (s *Service) deliveredTimer(ctx context.Context, timerID string) (db.FoodTimer, bool, error) {
	id, err := workspace.ParseID(timerID)
	if err != nil {
		return db.FoodTimer{}, false, nil
	}
	row, err := s.st.Queries().GetFoodTimer(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.FoodTimer{}, false, nil
	}
	if err != nil {
		return db.FoodTimer{}, false, fmt.Errorf("get timer: %w", err)
	}
	return row, true, nil
}

// trackTimerMessage remembers a message that arrived, so that stopping the timer
// rewrites it.
func (s *Service) trackTimerMessage(ctx context.Context, d outbox.Delivery, sent unibot.SentMessage) error {
	id, err := workspace.ParseID(d.Ref)
	if err != nil {
		return nil
	}
	raw, err := json.Marshal([]unibot.SentMessage{sent})
	if err != nil {
		return fmt.Errorf("encode timer message: %w", err)
	}
	saved, err := s.st.Queries().AddFoodTimerMessages(ctx, db.AddFoodTimerMessagesParams{ID: id, Messages: raw})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("save timer message: %w", err)
	}
	// Stopped while the message was on its way.
	if saved.CancelledAt.Valid {
		s.closeTimerMessages(ctx, saved)
	}
	return nil
}

// closeTimerMessages rewrites the messages of a stopped timer: no button, and
// the confirmation that it was stopped.
func (s *Service) closeTimerMessages(ctx context.Context, row db.FoodTimer) {
	if s.queue == nil {
		return
	}
	var sent []unibot.SentMessage
	if err := json.Unmarshal(row.Messages, &sent); err != nil {
		slog.WarnContext(ctx, "read timer messages failed", slog.String("error", err.Error()))
		return
	}
	title := "Таймер остановлен"
	if row.FiredAt.Valid {
		title = "Сигнал таймера отключён"
	}
	text := row.Label + " — " + describeTimer(int(row.Seconds))
	message := unibot.Message{Text: "✅ " + title + ": " + text, HTML: "✅ <b>" + title + ":</b> " + unibot.EscapeHTML(text)}
	if err := s.queue.Edit(ctx, nil, sent, message); err != nil {
		slog.WarnContext(ctx, "close timer messages failed", slog.String("error", err.Error()))
	}
}

// BotStopTimer stops the timer of a pressed message; false when it is stopped
// already or gone.
func (s *Service) BotStopTimer(ctx context.Context, presserID, timerID string) (bool, error) {
	id, err := workspace.ParseID(strings.TrimSpace(timerID))
	if err != nil {
		return false, nil
	}
	row, err := s.st.Queries().GetFoodTimer(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get timer: %w", err)
	}
	return s.stopTimer(ctx, presserID, workspace.FormatID(row.WorkspaceID), timerID)
}
