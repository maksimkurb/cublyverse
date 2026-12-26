package telegram

import (
	"context"
	"strconv"
	"time"

	unibot "github.com/maksimkurb/cublyverse/unibot"
)

var _ unibot.InlineAnswerer = (*Adapter)(nil)

// inlineStartParameter is the /start argument of the hint above the results.
const inlineStartParameter = "inline"

type tgInlineQuery struct {
	ID    string  `json:"id"`
	From  *tgUser `json:"from"`
	Query string  `json:"query"`
}

type tgChosenInlineResult struct {
	ResultID        string  `json:"result_id"`
	From            *tgUser `json:"from"`
	InlineMessageID string  `json:"inline_message_id"`
	Query           string  `json:"query"`
}

// Inline events carry no ConversationID, like guest messages: the chat they
// come from is unknown to the bot.
func (a *Adapter) handleInlineQuery(ctx context.Context, q *tgInlineQuery, now time.Time) {
	if !a.cfg.InlineMode || q.From == nil {
		return
	}
	a.emit(ctx, unibot.Event{
		Kind:          unibot.EventInlineQuery,
		Platform:      unibot.PlatformTelegram,
		RemoteUserID:  strconv.FormatInt(q.From.ID, 10),
		RemoteEventID: q.ID,
		ReceivedAt:    now,
		InlineQuery:   &unibot.InlineQueryEvent{QueryID: q.ID, Text: q.Query},
	})
}

func (a *Adapter) handleChosenInlineResult(ctx context.Context, c *tgChosenInlineResult, now time.Time) {
	if !a.cfg.InlineMode || c.From == nil {
		return
	}
	chosen := &unibot.InlineChosenEvent{ResultID: c.ResultID, Text: c.Query}
	if c.InlineMessageID != "" {
		chosen.Sent = unibot.SentMessage{Platform: unibot.PlatformTelegram, RemoteUserID: strconv.FormatInt(c.From.ID, 10), InlineMessageID: c.InlineMessageID}
	}
	a.emit(ctx, unibot.Event{
		Kind:          unibot.EventInlineChosen,
		Platform:      unibot.PlatformTelegram,
		RemoteUserID:  strconv.FormatInt(c.From.ID, 10),
		RemoteEventID: c.InlineMessageID,
		ReceivedAt:    now,
		InlineChosen:  chosen,
	})
}

// AnswerInline implements unibot.InlineAnswerer. Answers depend on the account
// and on the cache of videos, so Telegram must not keep them.
func (a *Adapter) AnswerInline(ctx context.Context, queryID string, answer unibot.InlineAnswer) error {
	results := make([]map[string]any, 0, len(answer.Results))
	var video unibot.Video
	for _, r := range answer.Results {
		if r.Video != nil {
			video = *r.Video
			result := storedVideoResult(r.ID, r.Title, video)
			if r.Description != "" && video.File.Kind == unibot.VideoKindVideo {
				result["description"] = r.Description
			}
			results = append(results, result)
			continue
		}
		result := map[string]any{
			"type": "article", "id": r.ID, "title": r.Title,
			"input_message_content": map[string]any{
				"message_text":         r.Text,
				"link_preview_options": map[string]any{"is_disabled": true},
			},
			// Telegram reports the id of the sent message only when it has a
			// keyboard; without the id it cannot become a video.
			"reply_markup": tgInlineKeyboardMarkup{InlineKeyboard: [][]tgInlineKeyboardButton{{
				{Text: r.LinkLabel, URL: r.LinkURL},
			}}},
		}
		if r.Description != "" {
			result["description"] = r.Description
		}
		results = append(results, result)
	}
	payload := map[string]any{
		"inline_query_id": queryID, "results": results, "cache_time": 0, "is_personal": true,
	}
	if answer.Hint != "" {
		payload["button"] = map[string]any{"text": answer.Hint, "start_parameter": inlineStartParameter}
	}
	return videoError(a.call(ctx, "answerInlineQuery", payload, nil), video)
}
