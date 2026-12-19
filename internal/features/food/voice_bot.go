package food

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/maksimkurb/cublyverse/internal/bot"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// Voice messages sent to the messenger bot (Telegram voice/audio, Matrix
// m.audio/audio m.file) run through the same STT + agent + pending proposal
// pipeline as the WebApp voice request. The reply carries the transcript and,
// when the agent proposed changes, the proposal card with the apply/reject
// buttons (DESIGN section 8).

const (
	voiceBotDownloadFailed = "Не удалось получить голосовое сообщение. Попробуйте ещё раз."
	voiceBotTooLong        = "Голосовое сообщение слишком длинное. Максимум — 60 секунд."
	voiceBotDisabled       = "Голосовой ввод не настроен на сервере."
	voiceBotSTTFailed      = "Не удалось распознать голосовое сообщение. Попробуйте ещё раз."
	voiceBotAgentFailed    = "Не удалось разобрать просьбу. Попробуйте ещё раз."
	voiceBotRateLimited    = "Слишком много голосовых просьб. Попробуйте позже."
	voiceBotFailed         = "Не удалось обработать голосовое сообщение. Попробуйте ещё раз."
	voiceBotNoSpace        = "Создайте пространство «Покушать» в приложении."
)

// registerVoiceBot adds the bot voice message handler. It runs before the
// fallback and ignores text messages so other handlers (and the fallback) keep
// working; only the recipe-link story F9-7 adds another message handler.
func (f *Feature) registerVoiceBot(router *bot.Router) {
	router.Message(f.handleVoiceMessage)
}

// handleVoiceMessage answers an incoming voice note or audio attachment. A
// text message returns handled=false. The audio was already downloaded by the
// transport; this handler only turns it into a reply.
func (f *Feature) handleVoiceMessage(ctx context.Context, botctx *unibot.Context, event unibot.ResolvedEvent) (bool, error) {
	if event.Message == nil || event.Message.Audio == nil {
		return false, nil
	}
	audio := event.Message.Audio
	if audio.TooLarge {
		return true, replyVoiceBot(ctx, botctx, voiceBotTooLong)
	}
	if len(audio.Data) == 0 {
		return true, replyVoiceBot(ctx, botctx, voiceBotDownloadFailed)
	}
	// The voice note is held here: show "typing..." while STT and the agent
	// work (refreshed by the runtime), then clear it before sending the reply.
	stopTyping := botctx.StartTyping(ctx)
	defer stopTyping()
	out, err := f.service.VoiceBot(ctx, string(event.PrincipalID), VoiceInput{
		Audio: audio.Data,
		Mime:  audio.MIMEType,
	})
	stopTyping()
	if err != nil {
		if !isVoiceBotUserError(err) {
			slog.WarnContext(ctx, "food voice bot failed", slog.String("error", err.Error()))
		}
		return true, replyVoiceBot(ctx, botctx, voiceBotErrorText(err))
	}
	if _, err := botctx.Reply(ctx, f.service.voiceBotMessage(ctx, out)); err != nil {
		return true, err
	}
	return true, nil
}

// VoiceBot handles one voice request sent to the messenger bot: it picks the
// speaker's food space (the personal one, else the first available) and runs
// the one-shot Voice pipeline with the screenless chat context.
func (s *Service) VoiceBot(ctx context.Context, userID string, in VoiceInput) (VoiceOutcome, error) {
	spaceID, err := s.voiceBotSpace(ctx, userID)
	if err != nil {
		return VoiceOutcome{}, err
	}
	in.Screen = VoiceScreenChat
	return s.Voice(ctx, userID, spaceID, in)
}

// voiceBotSpace picks the space of a bot voice message. The personal space
// wins; without one, the first available space (the list is ordered personal
// first, then by name). The same spoken phrase cannot name a concrete space,
// so the messenger never asks the speaker to pick one.
func (s *Service) voiceBotSpace(ctx context.Context, userID string) (string, error) {
	spaces, err := s.workspaces.List(ctx, userID, workspace.AppFood)
	if err != nil {
		return "", err
	}
	if len(spaces) == 0 {
		return "", invalid(voiceBotNoSpace)
	}
	for _, space := range spaces {
		if space.Personal {
			return space.ID, nil
		}
	}
	return spaces[0].ID, nil
}

// voiceBotMessage renders the bot reply to a voice message: the transcript
// followed by the proposal card (apply/reject/open buttons) or, when the agent
// proposed nothing, the bare reply.
func (s *Service) voiceBotMessage(ctx context.Context, out VoiceOutcome) unibot.Message {
	transcript := strings.TrimSpace(out.Transcript)
	prefix := ""
	if transcript != "" {
		prefix = "Вы сказали: " + transcript + "\n\n"
	}
	if out.Proposal != nil {
		message := s.proposalBotMessage(ctx, out.Proposal.AuthorID, out.Proposal.WorkspaceID, *out.Proposal)
		if prefix != "" {
			message.Text = prefix + message.Text
			message.HTML = unibot.EscapeHTML(prefix) + message.HTML
		}
		return message
	}
	body := strings.TrimSpace(prefix + strings.TrimSpace(out.Reply))
	return unibot.Message{Text: body, HTML: unibot.EscapeHTML(body)}
}

// voiceBotErrorText maps a VoiceBot failure to the Russian text sent in the
// chat. Validation errors already carry user-facing Russian text.
func voiceBotErrorText(err error) string {
	var verr *VoiceError
	if errors.As(err, &verr) {
		switch verr.Code {
		case VoiceDisabled:
			return voiceBotDisabled
		case VoiceTooLong:
			return voiceBotTooLong
		case VoiceRateLimit:
			return voiceBotRateLimited
		case VoiceSTTFailed:
			return voiceBotSTTFailed
		case VoiceAgentFail, VoiceAgentDis:
			return voiceBotAgentFailed
		default:
			return voiceBotFailed
		}
	}
	var validation *ValidationError
	if errors.As(err, &validation) {
		return validation.Message
	}
	return voiceBotFailed
}

// isVoiceBotUserError reports failures that are expected user-facing replies,
// so the handler does not log them as internal errors.
func isVoiceBotUserError(err error) bool {
	var verr *VoiceError
	var validation *ValidationError
	return errors.As(err, &verr) || errors.As(err, &validation)
}

// replyVoiceBot sends a plain Russian reply in the same chat.
func replyVoiceBot(ctx context.Context, botctx *unibot.Context, text string) error {
	_, err := botctx.Reply(ctx, unibot.Message{Text: text, HTML: unibot.EscapeHTML(text)})
	return err
}
