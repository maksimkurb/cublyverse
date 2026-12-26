package instagram

import (
	"context"
	"errors"
	"fmt"

	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// handleMention decides what a call in a chat without the bot gets
// (docs/INSTAGRAM_VIDEO.md section 2.4). The message itself is neither kept nor
// logged.
func (s *Service) handleMention(ctx context.Context, _ *unibot.Context, event unibot.ResolvedEvent) error {
	mention := event.Mention
	// A plain reply to a message of the bot also reaches it.
	if mention == nil || !mention.Mentioned {
		return nil
	}
	link, err := firstLink(mention.Links)
	if errors.Is(err, ErrNotInstagram) {
		if mention.ReplyToSelf {
			return nil
		}
		link, err = firstLink(mention.ReplyLinks)
	}

	m := s.attached()
	if m == nil {
		return errors.New("instagram: no messenger is attached")
	}
	answer := func(message unibot.Message) error {
		_, sendErr := m.AnswerMention(ctx, event.Platform, mention.QueryID, message)
		return sendErr
	}
	// Never a sign-in link here: everybody in the chat would see it.
	if !event.Linked {
		if !s.answerStranger(event.RemoteUserID) {
			return nil
		}
		return answer(unibot.Message{Text: textStranger})
	}
	switch {
	case errors.Is(err, ErrNotInstagram):
		return answer(unibot.Message{Text: fmt.Sprintf(textHint, mention.BotName)})
	case err != nil:
		return answer(unibot.Message{Text: linkErrorText(err)})
	}

	private, err := s.privateChat(ctx, event)
	if err != nil {
		return err
	}
	return s.Submit(ctx, Request{Principal: event.PrincipalID, Private: private, QueryID: mention.QueryID, Link: link})
}

// handleMessage takes text messages of the private chat that carry an Instagram
// link.
func (s *Service) handleMessage(ctx context.Context, _ *unibot.Context, event unibot.ResolvedEvent) (bool, error) {
	message := event.Message
	if event.Platform != unibot.PlatformTelegram || message == nil || message.Audio != nil {
		return false, nil
	}
	link, err := firstLink(message.Links)
	if errors.Is(err, ErrNotInstagram) {
		return false, nil
	}
	private := unibot.Address{Platform: event.Platform, RemoteUserID: event.RemoteUserID, ConversationID: event.ConversationID}
	if err != nil {
		m := s.attached()
		if m == nil {
			return true, errors.New("instagram: no messenger is attached")
		}
		_, sendErr := m.SendToAddress(ctx, private, unibot.Message{Text: linkErrorText(err)})
		return true, sendErr
	}
	return true, s.Submit(ctx, Request{Principal: event.PrincipalID, Private: private, Link: link})
}

// firstLink parses the first Instagram address; ErrNotInstagram means there is
// none.
func firstLink(urls []string) (Link, error) {
	for _, raw := range urls {
		if link, err := ParseLink(raw); !errors.Is(err, ErrNotInstagram) {
			return link, err
		}
	}
	return Link{}, ErrNotInstagram
}

func linkErrorText(err error) string {
	if errors.Is(err, ErrShareLink) {
		return textShareLink
	}
	return textUnsupported
}

// privateChat finds the private chat of the account that mentioned the bot.
func (s *Service) privateChat(ctx context.Context, event unibot.ResolvedEvent) (unibot.Address, error) {
	bindings, err := s.bindings.Bindings(ctx, event.PrincipalID)
	if err != nil {
		return unibot.Address{}, fmt.Errorf("instagram: bindings: %w", err)
	}
	for _, b := range bindings {
		if b.Platform == event.Platform && b.RemoteUserID == event.RemoteUserID {
			return unibot.Address{Platform: b.Platform, RemoteUserID: b.RemoteUserID, ConversationID: b.ConversationID}, nil
		}
	}
	return unibot.Address{}, errors.New("instagram: the caller has no private chat")
}
