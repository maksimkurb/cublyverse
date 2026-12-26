package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	unibot "github.com/maksimkurb/cublyverse/unibot"
)

func newInlineAdapter(t *testing.T, api *fakeBotAPI) *Adapter {
	t.Helper()
	adapter := newTestAdapter(t, api, nil)
	adapter.cfg.InlineMode = true
	adapter.cfg.InlinePlaceholder = "link"
	return adapter
}

func lastCall(t *testing.T, api *fakeBotAPI, method string) string {
	t.Helper()
	api.mu.Lock()
	defer api.mu.Unlock()
	for i := len(api.calls) - 1; i >= 0; i-- {
		if api.calls[i].method == method {
			raw, err := json.Marshal(api.calls[i].body)
			if err != nil {
				t.Fatal(err)
			}
			return string(raw)
		}
	}
	t.Fatalf("no %s call", method)
	return ""
}

func TestInlineUpdatesBecomeEvents(t *testing.T) {
	const query = `{"inline_query":{"id":"iq","from":{"id":42},"query":"some link","chat_type":"group"}}`
	const chosen = `{"chosen_inline_result":{"result_id":"r","from":{"id":42},"inline_message_id":"in-7","query":"some link"}}`

	adapter := newInlineAdapter(t, newFakeBotAPI(t))
	adapter.handleUpdate(context.Background(), decodeUpdate(t, query))
	event, ok := nextEvent(t, adapter)
	if !ok || event.Kind != unibot.EventInlineQuery || event.RemoteUserID != "42" || event.ConversationID != "" || event.AckToken != "" ||
		!reflect.DeepEqual(*event.InlineQuery, unibot.InlineQueryEvent{QueryID: "iq", Text: "some link"}) {
		t.Fatalf("event = %+v", event)
	}
	adapter.handleUpdate(context.Background(), decodeUpdate(t, chosen))
	event, ok = nextEvent(t, adapter)
	if !ok || event.Kind != unibot.EventInlineChosen || event.RemoteUserID != "42" || event.ConversationID != "" ||
		event.InlineChosen.ResultID != "r" || event.InlineChosen.Text != "some link" || event.InlineChosen.Sent.InlineMessageID != "in-7" {
		t.Fatalf("event = %+v", event)
	}

	adapter.cfg.InlineMode = false
	for _, raw := range []string{query, chosen} {
		adapter.handleUpdate(context.Background(), decodeUpdate(t, raw))
		if event, ok := nextEvent(t, adapter); ok {
			t.Fatalf("event with inline mode off = %+v", event)
		}
	}
}

func TestAnswerInline(t *testing.T) {
	api := newFakeBotAPI(t)
	adapter := newInlineAdapter(t, api)
	err := adapter.AnswerInline(context.Background(), "iq", unibot.InlineAnswer{
		Hint: "hint",
		Results: []unibot.InlineResult{
			{ID: "a", Title: "T", Description: "D", Text: "wait", LinkLabel: "Open", LinkURL: "https://example.com/"},
			{ID: "b", Title: "V", Video: &unibot.Video{File: unibot.VideoFile{ID: "f", Kind: unibot.VideoKindVideo}, CaptionHTML: "c"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := lastCall(t, api, "answerInlineQuery")
	for _, want := range []string{
		`"inline_query_id":"iq"`, `"is_personal":true`, `"cache_time":0`,
		`"button":{"start_parameter":"inline","text":"hint"}`,
		// Without a keyboard Telegram does not report the message id.
		`"reply_markup":{"inline_keyboard":[[{"text":"Open","url":"https://example.com/"}]]}`,
		`"message_text":"wait"`, `"video_file_id":"f"`, `"caption":"c"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}

	// An empty answer is a list, not null.
	if err := adapter.AnswerInline(context.Background(), "iq", unibot.InlineAnswer{}); err != nil {
		t.Fatal(err)
	}
	if got := lastCall(t, api, "answerInlineQuery"); !strings.Contains(got, `"results":[]`) {
		t.Errorf("empty answer = %s", got)
	}

	api.mu.Lock()
	api.failText["answerInlineQuery"] = "Bad Request: wrong file identifier/HTTP URL specified"
	api.mu.Unlock()
	err = adapter.AnswerInline(context.Background(), "iq", unibot.InlineAnswer{Results: []unibot.InlineResult{
		{ID: "b", Title: "V", Video: &unibot.Video{File: unibot.VideoFile{ID: "f", Kind: unibot.VideoKindVideo}}},
	}})
	if !errors.Is(err, unibot.ErrStaleFile) {
		t.Fatalf("err = %v, want ErrStaleFile", err)
	}
}

// Guest mode needs a paid username: its refusal must not stop inline mode.
func TestSetupEnablesInlineModeWithoutGuestMode(t *testing.T) {
	api := newFakeBotAPI(t)
	adapter := newInlineAdapter(t, api)
	adapter.cfg.GuestMode = true
	api.mu.Lock()
	api.failText["setMySettings"] = "Bad Request: BOT_GUESTCHAT_FRAGMENT_USERNAME_REQUIRED"
	api.mu.Unlock()
	adapter.setup(context.Background())
	got := lastCall(t, api, "setMySettings")
	for _, want := range []string{`"supports_inline_queries":true`, `"inline_feedback_share_denominator":1`, `"inline_query_placeholder":"link"`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	if _, err := adapter.getUpdates(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	if got := lastCall(t, api, "getUpdates"); !strings.Contains(got, `"inline_query","chosen_inline_result"`) {
		t.Errorf("getUpdates = %s", got)
	}
}

func TestButtonOfAnInlineMessage(t *testing.T) {
	api := newFakeBotAPI(t)
	adapter := newInlineAdapter(t, api)
	err := adapter.Edit(context.Background(), unibot.SentMessage{RemoteUserID: "42", InlineMessageID: "in-7"}, unibot.Message{
		Text: "failed", Actions: [][]unibot.Action{{{ID: "x.retry", Label: "Again", Kind: unibot.ActionSubmit, Payload: "p"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sent := lastCall(t, api, "editMessageText")
	_, data, _ := strings.Cut(sent, `"callback_data":"`)
	data, _, _ = strings.Cut(data, `"`)
	press := func(user string) {
		adapter.handleUpdate(context.Background(), decodeUpdate(t,
			`{"callback_query":{"id":"cb","from":{"id":`+user+`},"inline_message_id":"in-7","data":"`+data+`"}}`))
	}

	// Another person in the chat only gets the spinner stopped.
	press("7")
	if event, ok := nextEvent(t, adapter); ok {
		t.Fatalf("event of another person = %+v", event)
	}
	lastCall(t, api, "answerCallbackQuery")

	press("42")
	event, ok := nextEvent(t, adapter)
	if !ok || event.Kind != unibot.EventAction || event.ConversationID != "" || event.AckToken != "cb" ||
		event.Action.Payload != "p" || event.Action.Sent.InlineMessageID != "in-7" {
		t.Fatalf("event = %+v", event)
	}
}
