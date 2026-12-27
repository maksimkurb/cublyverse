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

	"github.com/jackc/pgx/v5"

	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// ActionFoodTimerStop stops the timer of the pressed message.
const ActionFoodTimerStop = "food.timer_stop"

// sendTimerMessage messages the member who started the timer. Best effort.
func (s *Service) sendTimerMessage(ctx context.Context, row db.FoodTimer, icon, title, text, button string) {
	if s.delivery == nil {
		return
	}
	userID := workspace.FormatID(row.UserID)
	sent, err := s.delivery.Send(ctx, userID, unibot.Message{
		Text: icon + " " + title + ": " + text,
		HTML: icon + " <b>" + title + ":</b> " + unibot.EscapeHTML(text),
		Actions: [][]unibot.Action{{{
			ID: ActionFoodTimerStop, Label: button, Icon: "⏹",
			Kind: unibot.ActionSubmit, Style: unibot.ActionStyleDanger,
			Payload: workspace.FormatID(row.ID), PrincipalID: unibot.PrincipalID(userID), TTL: timerKeep,
		}}},
	})
	if err != nil {
		slog.WarnContext(ctx, "send timer message failed", slog.String("error", err.Error()))
	}
	if len(sent) == 0 {
		return
	}
	raw, err := json.Marshal(sent)
	if err != nil {
		slog.WarnContext(ctx, "encode timer messages failed", slog.String("error", err.Error()))
		return
	}
	saved, err := s.st.Queries().AddFoodTimerMessages(ctx, db.AddFoodTimerMessagesParams{ID: row.ID, Messages: raw})
	if err != nil {
		slog.WarnContext(ctx, "save timer messages failed", slog.String("error", err.Error()))
		return
	}
	// Stopped while the message was on its way.
	if saved.CancelledAt.Valid {
		s.closeTimerMessages(ctx, saved)
	}
}

// closeTimerMessages rewrites the messages of a stopped timer: no button, and
// the confirmation that it was stopped.
func (s *Service) closeTimerMessages(ctx context.Context, row db.FoodTimer) {
	if s.delivery == nil {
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
	for _, one := range sent {
		if err := s.delivery.Edit(ctx, []unibot.SentMessage{one}, message); err != nil && !isMessageNotModified(err) {
			slog.WarnContext(ctx, "close timer message failed", slog.String("error", err.Error()))
		}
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
