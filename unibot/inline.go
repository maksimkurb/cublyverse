package unibot

import (
	"context"
	"errors"
	"fmt"
)

// InlineQueryEvent: a user is typing a request to the bot in the message field
// of any chat (Telegram inline mode). Only that user sees the answer.
type InlineQueryEvent struct {
	QueryID string
	// Text is what follows the name of the bot.
	Text string
}

// InlineChosenEvent: the user sent one of the offered results to their chat.
type InlineChosenEvent struct {
	// ResultID is the InlineResult.ID of the sent result.
	ResultID string
	// Text is the query the result was offered for.
	Text string
	// Sent addresses the message for Edit and ReplaceWithVideo. It is empty for
	// a result without a Link button.
	Sent SentMessage
}

// InlineResult is one offered message: a text with a link button, or a stored
// video.
type InlineResult struct {
	ID          string
	Title       string
	Description string
	// Text and the button LinkLabel → LinkURL make a message that can be edited
	// after it was sent.
	Text      string
	LinkLabel string
	LinkURL   string
	// Video offers a stored video (Video.File) instead of a text.
	Video *Video
}

// InlineAnswer is the answer to an inline query.
type InlineAnswer struct {
	Results []InlineResult
	// Hint is a line above the results that opens the private chat of the bot.
	Hint string
}

// Validate checks that the messenger can show the answer.
func (a InlineAnswer) Validate() error {
	for _, result := range a.Results {
		if result.ID == "" || result.Title == "" {
			return errors.New("inline result needs an id and a title")
		}
		if result.Video != nil {
			if err := result.Video.Validate(); err != nil {
				return err
			}
			if result.Video.File.ID == "" {
				return errors.New("an inline result can only carry a stored video")
			}
			continue
		}
		if result.Text == "" || result.LinkLabel == "" || result.LinkURL == "" {
			return errors.New("inline text result needs a text and a link button")
		}
	}
	return nil
}

// InlineAnswerer is an optional Transport capability: it answers inline queries.
type InlineAnswerer interface {
	AnswerInline(ctx context.Context, queryID string, answer InlineAnswer) error
}

// AnswerInline answers an inline query.
func (r *Runtime) AnswerInline(ctx context.Context, platform Platform, queryID string, answer InlineAnswer) error {
	if err := answer.Validate(); err != nil {
		return err
	}
	transport, err := r.transport(platform)
	if err != nil {
		return err
	}
	answerer, ok := transport.(InlineAnswerer)
	if !ok {
		return fmt.Errorf("%s does not support inline queries", platform)
	}
	return answerer.AnswerInline(ctx, queryID, answer)
}
