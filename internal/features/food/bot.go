package food

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/maksimkurb/cublyverse/internal/bot"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// Answers of the proposal buttons. They are shown as a toast (or as a modal
// dialog for a foreign press), like the reminder confirmations.
const (
	ackProposalApplied  = "Применено ✅"
	ackProposalRejected = "Отклонено"
	ackProposalForeign  = "Это предложение не для вас"
	ackProposalStale    = "Предложение уже недоступно"
	ackProposalFailed   = "Не удалось применить предложение. Откройте его в приложении."

	ackTimerStopped = "Таймер остановлен ✅"
	ackTimerStale   = "Таймер уже остановлен"
	ackTimerFailed  = "Не удалось остановить таймер. Откройте «Покушать» в приложении."
)

// registerProposalBot adds the food.* action prefix to the router. The prefix
// is "food." so the apply, reject and (should one ever arrive) open actions
// land in one place; the handler dispatches on the exact action id.
func (f *Feature) registerProposalBot(router *bot.Router) {
	router.Action("food.", f.handleProposalAction)
}

// handleProposalAction answers a pressed proposal or timer button. Only the author's
// press applies or rejects: a foreign press is answered and changes nothing,
// and so does a press on a proposal that no longer waits. A failed apply
// (for example a changed plan slot) keeps the proposal pending and points the
// author at the WebApp.
func (f *Feature) handleProposalAction(ctx context.Context, botctx *unibot.Context, event unibot.ResolvedEvent) error {
	if event.Action == nil {
		return nil
	}
	presser := string(event.PrincipalID)
	switch event.Action.ActionID {
	case ActionFoodApply:
		if _, err := f.service.BotApplyProposal(ctx, presser, event.Action.Payload); err != nil {
			return ackProposalError(ctx, botctx, err)
		}
		return ackProposal(ctx, botctx, ackProposalApplied, false)
	case ActionFoodReject:
		if _, err := f.service.BotRejectProposal(ctx, presser, event.Action.Payload); err != nil {
			return ackProposalError(ctx, botctx, err)
		}
		return ackProposal(ctx, botctx, ackProposalRejected, false)
	case ActionFoodTimerStop:
		stopped, err := f.service.BotStopTimer(ctx, presser, event.Action.Payload)
		switch {
		case err != nil:
			slog.WarnContext(ctx, "food timer bot press failed", slog.String("error", err.Error()))
			return ackProposal(ctx, botctx, ackTimerFailed, true)
		case !stopped:
			return ackProposal(ctx, botctx, ackTimerStale, false)
		}
		return ackProposal(ctx, botctx, ackTimerStopped, false)
	default:
		return ackProposal(ctx, botctx, ackProposalStale, false)
	}
}

// ackProposalError maps a press failure to the answer shown to the presser.
func ackProposalError(ctx context.Context, botctx *unibot.Context, err error) error {
	switch {
	case errors.Is(err, ErrProposalNotAuthor):
		return ackProposal(ctx, botctx, ackProposalForeign, true)
	case errors.Is(err, ErrProposalStale):
		return ackProposal(ctx, botctx, ackProposalStale, false)
	default:
		slog.WarnContext(ctx, "food proposal bot press failed", slog.String("error", err.Error()))
		return ackProposal(ctx, botctx, ackProposalFailed, false)
	}
}

// ackProposal answers a pressed button. A transport without acknowledgement
// support (Matrix) treats it as a no-op.
func ackProposal(ctx context.Context, botctx *unibot.Context, text string, alert bool) error {
	if err := botctx.Ack(ctx, text, alert); err != nil {
		return fmt.Errorf("acknowledge food proposal action: %w", err)
	}
	return nil
}
