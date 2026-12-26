package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	unibot "github.com/maksimkurb/cublyverse/unibot"
	interactionmemory "github.com/maksimkurb/cublyverse/unibot/interaction/memory"
)

func newGuestAdapter(t *testing.T, api *fakeBotAPI) *Adapter {
	t.Helper()
	adapter := newTestAdapter(t, api, nil)
	adapter.cfg.GuestMode = true
	adapter.self.Store(&tgUser{ID: 999, IsBot: true, Username: "test_bot"})
	return adapter
}

func decodeUpdate(t *testing.T, raw string) tgUpdate {
	t.Helper()
	var update tgUpdate
	if err := json.Unmarshal([]byte(raw), &update); err != nil {
		t.Fatalf("decode update: %v", err)
	}
	return update
}

func nextEvent(t *testing.T, a *Adapter) (unibot.Event, bool) {
	t.Helper()
	select {
	case event := <-a.Events():
		return event, true
	case <-time.After(50 * time.Millisecond):
		return unibot.Event{}, false
	}
}

func TestGuestMessageBecomesMention(t *testing.T) {
	adapter := newGuestAdapter(t, newFakeBotAPI(t))
	// The emoji takes two UTF-16 units, so the offsets differ from rune and
	// byte offsets.
	adapter.handleUpdate(context.Background(), decodeUpdate(t, `{"update_id":1,"guest_message":{
		"message_id":5,"guest_query_id":"gq-1","from":{"id":42},"chat":{"id":-100,"type":"supergroup"},
		"text":"😀 @Test_Bot https://www.instagram.com/reel/AAAAAAA/",
		"entities":[{"type":"mention","offset":3,"length":9},{"type":"url","offset":13,"length":39}],
		"reply_to_message":{"message_id":4,"from":{"id":999,"is_bot":true},"chat":{"id":-100,"type":"supergroup"},
			"caption":"see here","caption_entities":[{"type":"text_link","offset":0,"length":3,"url":"https://example.com/a"}]}}}`))

	event, ok := nextEvent(t, adapter)
	if !ok {
		t.Fatal("no event")
	}
	if event.Kind != unibot.EventMention || event.RemoteUserID != "42" {
		t.Fatalf("event = %+v", event)
	}
	if event.ConversationID != "" || event.AckToken != "" || event.Message != nil {
		t.Fatalf("a guest event must not carry a chat, an ack token or the message: %+v", event)
	}
	want := unibot.MentionEvent{
		QueryID:     "gq-1",
		Mentioned:   true,
		Links:       []string{"https://www.instagram.com/reel/AAAAAAA/"},
		ReplyLinks:  []string{"https://example.com/a"},
		ReplyToSelf: true,
		BotName:     "test_bot",
	}
	if !reflect.DeepEqual(*event.Mention, want) {
		t.Fatalf("mention = %+v, want %+v", *event.Mention, want)
	}
}

func TestGuestMessageMentionDetection(t *testing.T) {
	tests := []struct {
		name string
		body string
		want bool
	}{
		{name: "text mention", body: `"text":"bot hi","entities":[{"type":"text_mention","offset":0,"length":3,"user":{"id":999}}]`, want: true},
		{name: "another bot", body: `"text":"@other_bot","entities":[{"type":"mention","offset":0,"length":10}]`},
		{name: "name without entity", body: `"text":"test_bot"`},
		{name: "offset out of range", body: `"text":"x","entities":[{"type":"mention","offset":5,"length":9}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapter := newGuestAdapter(t, newFakeBotAPI(t))
			adapter.handleUpdate(context.Background(), decodeUpdate(t,
				`{"guest_message":{"message_id":5,"guest_query_id":"q","from":{"id":42},"chat":{"id":1,"type":"group"},`+tt.body+`}}`))
			event, ok := nextEvent(t, adapter)
			if !ok {
				t.Fatal("no event")
			}
			if event.Mention.Mentioned != tt.want {
				t.Fatalf("mentioned = %v, want %v", event.Mention.Mentioned, tt.want)
			}
		})
	}
}

func TestGuestMessageDropped(t *testing.T) {
	tests := []struct {
		name  string
		raw   string
		setup func(*Adapter)
	}{
		{name: "from a bot", raw: `"guest_query_id":"q","from":{"id":1,"is_bot":true}`},
		{name: "no sender", raw: `"guest_query_id":"q"`},
		{name: "no query id", raw: `"from":{"id":42}`},
		{name: "guest mode off", raw: `"guest_query_id":"q","from":{"id":42}`, setup: func(a *Adapter) { a.cfg.GuestMode = false }},
		{name: "bot unknown", raw: `"guest_query_id":"q","from":{"id":42}`, setup: func(a *Adapter) { a.self.Store(nil) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapter := newGuestAdapter(t, newFakeBotAPI(t))
			if tt.setup != nil {
				tt.setup(adapter)
			}
			adapter.handleUpdate(context.Background(), decodeUpdate(t,
				`{"guest_message":{"message_id":5,"chat":{"id":1,"type":"group"},`+tt.raw+`}}`))
			if event, ok := nextEvent(t, adapter); ok {
				t.Fatalf("event = %+v, want none", event)
			}
		})
	}
}

func TestPrivateMessageCarriesLinks(t *testing.T) {
	adapter := newTestAdapter(t, newFakeBotAPI(t), nil)
	adapter.handleUpdate(context.Background(), decodeUpdate(t, `{"message":{"message_id":1,"from":{"id":42},
		"chat":{"id":42,"type":"private"},"text":"instagram.com/p/AAAAAAA","entities":[{"type":"url","offset":0,"length":23}]}}`))
	event, ok := nextEvent(t, adapter)
	if !ok || !reflect.DeepEqual(event.Message.Links, []string{"instagram.com/p/AAAAAAA"}) {
		t.Fatalf("event = %+v", event.Message)
	}
}

func TestGuestModeStart(t *testing.T) {
	for _, guest := range []bool{false, true} {
		api := newFakeBotAPI(t)
		adapter := newTestAdapter(t, api, nil)
		adapter.cfg.GuestMode = guest
		ctx, cancel := context.WithCancel(context.Background())
		if err := adapter.Start(ctx); err != nil {
			t.Fatalf("Start: %v", err)
		}
		updates := api.waitForCall(t, "getUpdates")
		want := []any{"message", "callback_query", "widget_query"}
		if guest {
			want = append(want, "guest_message")
		}
		if !reflect.DeepEqual(updates.body["allowed_updates"], want) {
			t.Fatalf("guest=%v allowed_updates = %v, want %v", guest, updates.body["allowed_updates"], want)
		}
		if guest {
			settings := api.waitForCall(t, "setMySettings")
			if !reflect.DeepEqual(settings.body, map[string]any{"supports_guest_queries": true}) {
				t.Fatalf("setMySettings = %v", settings.body)
			}
			api.waitForCall(t, "getMe")
		} else if len(api.callsOf("setMySettings"))+len(api.callsOf("getMe")) != 0 {
			t.Fatal("guest mode calls without guest mode")
		}
		cancel()
		_ = adapter.Close()
	}
}

func TestEditInlineMessage(t *testing.T) {
	api := newFakeBotAPI(t)
	adapter := newTestAdapter(t, api, nil)
	err := adapter.Edit(context.Background(), unibot.SentMessage{Platform: unibot.PlatformTelegram, InlineMessageID: "in-1"}, unibot.Message{Text: "hi"})
	if err != nil {
		t.Fatalf("Edit: %v", err)
	}
	got := api.waitForCall(t, "editMessageText").body
	want := map[string]any{"inline_message_id": "in-1", "text": "hi", "link_preview_options": map[string]any{"is_disabled": true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("payload = %v, want %v", got, want)
	}
}

// TestErrorsDoNotContainToken: the Bot API URL carries the token, and errors
// end up in logs.
func TestErrorsDoNotContainToken(t *testing.T) {
	const token = "123456:very-secret-token"
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://[::1"+r.URL.Path)
		w.WriteHeader(http.StatusFound)
	}))
	defer redirect.Close()

	for name, base := range map[string]string{"unreachable": closed.URL, "bad redirect": redirect.URL, "bad base url": "http://[::1"} {
		adapter, err := New(Config{Token: token, BaseURL: base, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, interactionmemory.New())
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		_, err = adapter.Send(context.Background(), privateAddress(), unibot.Message{Text: "x"})
		if err == nil {
			t.Fatalf("%s: no error", name)
		}
		if strings.Contains(err.Error(), "very-secret") {
			t.Fatalf("%s: the error leaks the token: %v", name, err)
		}
		var target interface{ Unwrap() error }
		for errors.As(err, &target) && target.Unwrap() != nil {
			err = target.Unwrap()
			if strings.Contains(err.Error(), "very-secret") {
				t.Fatalf("%s: a wrapped error leaks the token: %v", name, err)
			}
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	adapter := newTestAdapter(t, newFakeBotAPI(t), nil)
	if _, err := adapter.Send(ctx, privateAddress(), unibot.Message{Text: "x"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
