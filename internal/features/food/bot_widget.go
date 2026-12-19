package food

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/maksimkurb/cublyverse/internal/bot"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// widgetAnswerTimeout keeps the handler well inside Telegram's 15-second
// answer window: the runtime answers an unanswered query after the handler
// returns, so the handler itself must not run for the full 30-second limit.
const widgetAnswerTimeout = 10 * time.Second

// registerWidgetBot routes widget queries of the shopping list. The router
// sends them here before the binding check: an unlinked account gets a JSON
// answer the widget can show, not a login prompt it cannot render.
func (f *Feature) registerWidgetBot(router *bot.Router) {
	router.Widget(f.handleWidgetQuery)
}

// handleWidgetQuery answers one tap in a shopping widget. Every query is
// answered: the result of the service, or a short JSON error.
func (f *Feature) handleWidgetQuery(ctx context.Context, botctx *unibot.Context, event unibot.ResolvedEvent) error {
	query := event.WidgetQuery
	if query == nil {
		return nil
	}
	answerCtx, cancel := context.WithTimeout(ctx, widgetAnswerTimeout)
	defer cancel()

	answer := widgetError("Не удалось изменить отметку.")
	if event.Linked {
		answer = f.service.HandleWidgetQuery(answerCtx, WidgetQueryInput{
			Platform:        string(event.Platform),
			ConversationID:  event.ConversationID,
			RemoteMessageID: query.MessageID,
			UserID:          string(event.PrincipalID),
			Linked:          true,
			Data:            query.Data,
		})
	} else {
		answer = widgetError("Войдите в приложение и привяжите Telegram.")
	}
	if err := botctx.AnswerWidget(answerCtx, answer); err != nil {
		slog.WarnContext(ctx, "answer food widget query failed", slog.String("error", err.Error()))
		return fmt.Errorf("answer food widget query: %w", err)
	}
	return nil
}
