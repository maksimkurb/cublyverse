package instagram

import (
	"context"
	"errors"
	"strings"

	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// Ids of the offered results.
const (
	inlineDownload = "download"
	inlineCached   = "cached"
)

// handleInlineQuery offers the video while the user types «@bot link» in any
// chat. Nothing is downloaded yet: Telegram sends a query for every change of
// the text.
func (s *Service) handleInlineQuery(ctx context.Context, _ *unibot.Context, event unibot.ResolvedEvent) error {
	m := s.attached()
	if m == nil {
		return errors.New("instagram: no messenger is attached")
	}
	query := event.InlineQuery
	answer := func(a unibot.InlineAnswer) error {
		return m.AnswerInline(ctx, event.Platform, query.QueryID, a)
	}
	// Only the caller sees the hint, and it leads to the private chat, where the
	// bot offers to sign in.
	if !event.Linked {
		return answer(unibot.InlineAnswer{Hint: textInlineLogin})
	}
	link, err := firstLink(strings.Fields(query.Text))
	switch {
	case errors.Is(err, ErrNotInstagram):
		return answer(unibot.InlineAnswer{Hint: textInlineHint})
	case errors.Is(err, ErrShareLink):
		return answer(unibot.InlineAnswer{Hint: textInlineShare})
	case err != nil:
		return answer(unibot.InlineAnswer{Hint: linkErrorText(err)})
	}

	if cached, ok := s.cached(ctx, link); ok {
		err := answer(unibot.InlineAnswer{Results: []unibot.InlineResult{{
			ID: inlineCached, Title: textInlineTitle, Description: textInlineReady,
			Video: &unibot.Video{File: cached.File, CaptionHTML: cached.Caption},
		}}})
		if !errors.Is(err, unibot.ErrStaleFile) {
			return err
		}
		s.forget(ctx, link)
	}
	return answer(unibot.InlineAnswer{Results: []unibot.InlineResult{{
		ID: inlineDownload, Title: textInlineTitle, Description: textInlineAbout,
		Text: textLoading, LinkLabel: textInlineOpen, LinkURL: link.URL(),
	}}})
}

// handleInlineChosen starts the download for the message the user has just sent.
func (s *Service) handleInlineChosen(ctx context.Context, _ *unibot.Context, event unibot.ResolvedEvent) error {
	chosen := event.InlineChosen
	if chosen.ResultID != inlineDownload || chosen.Sent.InlineMessageID == "" {
		return nil
	}
	m := s.attached()
	if m == nil {
		return errors.New("instagram: no messenger is attached")
	}
	if !event.Linked {
		return m.Edit(ctx, chosen.Sent, unibot.Message{Text: textStranger})
	}
	link, err := firstLink(strings.Fields(chosen.Text))
	if err != nil {
		return m.Edit(ctx, chosen.Sent, unibot.Message{Text: linkErrorText(err)})
	}
	private, err := s.privateChat(ctx, event)
	if err != nil {
		return errors.Join(err, m.Edit(ctx, chosen.Sent, errorMessage(textFailed, link)))
	}
	return s.Submit(ctx, Request{Principal: event.PrincipalID, Private: private, Inline: chosen.Sent, Link: link})
}
