package instagram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	unibot "github.com/maksimkurb/cublyverse/unibot"
)

const (
	actionRetry = "instagram.retry"
	// maxDetails bounds the technical reason in the private chat.
	maxDetails = 300
)

// retryPayload travels in the interaction store, not through the messenger.
type retryPayload struct {
	Code  string `json:"code"`
	Slide int    `json:"slide,omitempty"`
	// Inline is the message in another chat that has to become the video. Empty
	// means the message with the button.
	Inline string `json:"inline,omitempty"`
}

// withRetry adds «Повторить попытку». shown is the message of the request that
// a new attempt turns into the video. Only the caller can press the button.
func withRetry(message unibot.Message, r Request, shown unibot.SentMessage) unibot.Message {
	payload, err := json.Marshal(retryPayload{Code: r.Link.Code, Slide: r.Link.Slide, Inline: shown.InlineMessageID})
	if err != nil || len(payload) > unibot.MaxActionPayloadBytes {
		return message
	}
	message.Actions = [][]unibot.Action{{{
		ID: actionRetry, Label: textRetry, Icon: "🔄", Kind: unibot.ActionSubmit,
		Payload: string(payload), PrincipalID: r.Principal,
	}}}
	return message
}

// reasonMessage explains a failure to the caller in the private chat.
func reasonMessage(text string, link Link, reason error) unibot.Message {
	details := reason.Error()
	if utf8.RuneCountInString(details) > maxDetails {
		details = string([]rune(details)[:maxDetails]) + "…"
	}
	return unibot.Message{Text: fmt.Sprintf("%s\n%s\n\n%s\n\n%s%s", textReason, link.URL(), text, textDetails, details)}
}

// handleRetry starts the download again for the message that failed.
func (s *Service) handleRetry(ctx context.Context, bot *unibot.Context, event unibot.ResolvedEvent) error {
	m := s.attached()
	if m == nil {
		return errors.New("instagram: no messenger is attached")
	}
	pressed := event.Action.Sent
	var payload retryPayload
	if err := json.Unmarshal([]byte(event.Action.Payload), &payload); err != nil {
		return fmt.Errorf("instagram: retry payload: %w", err)
	}
	private, err := s.privateChat(ctx, event)
	if err != nil {
		return err
	}
	target := pressed
	if payload.Inline != "" {
		target = unibot.SentMessage{Platform: event.Platform, RemoteUserID: event.RemoteUserID, InlineMessageID: payload.Inline}
	}
	// This also takes the button away, so it is not pressed twice. It fails when
	// the message has already become a video or was deleted.
	if err := m.Edit(ctx, target, unibot.Message{Text: textLoading}); err != nil {
		if bot != nil {
			_ = bot.Ack(ctx, textRetryStale, true)
		}
		return fmt.Errorf("instagram: retry: %w", err)
	}
	if pressed.InlineMessageID == "" && target.InlineMessageID != "" {
		// The explanation in the private chat is out of date now.
		s.remove(ctx, m, pressed)
	}
	return s.Submit(ctx, Request{
		Principal: event.PrincipalID, Private: private, Message: target,
		Link: Link{Code: payload.Code, Slide: payload.Slide},
	})
}
