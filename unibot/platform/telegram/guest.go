package telegram

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// selfRetryDelay is the pause between failed getMe calls.
const selfRetryDelay = 10 * time.Second

// loadSelf asks Telegram who the bot is.
func (a *Adapter) loadSelf(ctx context.Context) {
	var me tgUser
	if err := a.call(ctx, "getMe", struct{}{}, &me); err != nil {
		if ctx.Err() == nil {
			a.logger.WarnContext(ctx, "telegram getMe failed", slog.String("error", err.Error()))
		}
		return
	}
	a.self.Store(&me)
}

// handleGuestMessage turns a call of the bot in a chat it is not a member of
// into an EventMention. The chat of that message is deliberately dropped: its
// id may coincide with an unrelated chat of the bot, so ConversationID stays
// empty and nothing can be sent there. AckToken stays empty too: there is no
// callback query to answer.
func (a *Adapter) handleGuestMessage(ctx context.Context, msg *tgMessage, now time.Time) {
	if !a.cfg.GuestMode || msg.GuestQueryID == "" || msg.From == nil || msg.From.IsBot {
		return
	}
	self := a.self.Load()
	if self == nil {
		a.logger.WarnContext(ctx, "telegram guest message dropped: the bot account is not known yet")
		return
	}
	mention := &unibot.MentionEvent{
		QueryID:   msg.GuestQueryID,
		Mentioned: mentions(msg, *self),
		Links:     messageLinks(msg),
		BotName:   self.Username,
	}
	if reply := msg.ReplyToMessage; reply != nil {
		mention.ReplyLinks = messageLinks(reply)
		mention.ReplyToSelf = isUser(reply.From, self.ID) || isUser(reply.ViaBot, self.ID)
	}
	a.emit(ctx, unibot.Event{
		Kind:          unibot.EventMention,
		Platform:      unibot.PlatformTelegram,
		RemoteUserID:  strconv.FormatInt(msg.From.ID, 10),
		RemoteEventID: strconv.FormatInt(msg.MessageID, 10),
		ReceivedAt:    now,
		Mention:       mention,
	})
}

func isUser(user *tgUser, id int64) bool { return user != nil && user.ID == id }

// mentions reports whether the text or caption of the message names the bot.
func mentions(msg *tgMessage, self tgUser) bool {
	for _, part := range msg.parts() {
		for _, entity := range part.entities {
			switch entity.Type {
			case "mention":
				if self.Username != "" && strings.EqualFold(entityText(part.text, entity), "@"+self.Username) {
					return true
				}
			case "text_mention":
				if isUser(entity.User, self.ID) {
					return true
				}
			}
		}
	}
	return false
}

// messageLinks returns the URLs of the text and the caption, in order.
func messageLinks(msg *tgMessage) []string {
	var links []string
	for _, part := range msg.parts() {
		for _, entity := range part.entities {
			link := ""
			switch entity.Type {
			case "url":
				link = entityText(part.text, entity)
			case "text_link":
				link = entity.URL
			}
			if link != "" {
				links = append(links, link)
			}
		}
	}
	return links
}

type textPart struct {
	text     []uint16
	entities []tgEntity
}

// parts returns the text and the caption with their entities. Telegram counts
// entity offsets in UTF-16 code units.
func (m *tgMessage) parts() []textPart {
	var out []textPart
	if len(m.Entities) > 0 {
		out = append(out, textPart{utf16.Encode([]rune(m.Text)), m.Entities})
	}
	if len(m.CaptionEntities) > 0 {
		out = append(out, textPart{utf16.Encode([]rune(m.Caption)), m.CaptionEntities})
	}
	return out
}

func entityText(text []uint16, entity tgEntity) string {
	start, length := entity.Offset, entity.Length
	if start < 0 || length <= 0 || start > len(text) || length > len(text)-start {
		return ""
	}
	return string(utf16.Decode(text[start : start+length]))
}

type tgEntity struct {
	Type   string  `json:"type"`
	Offset int     `json:"offset"`
	Length int     `json:"length"`
	URL    string  `json:"url"`
	User   *tgUser `json:"user"`
}
