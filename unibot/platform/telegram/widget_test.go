package telegram

import (
	"context"
	"strings"
	"testing"
	"time"

	unibot "github.com/maksimkurb/cublyverse/unibot"
)

func TestSendWidget(t *testing.T) {
	api := newFakeBotAPI(t)
	adapter := newTestAdapter(t, api, nil)

	sent, err := adapter.SendWidget(context.Background(), privateAddress(), unibot.Widget{
		HTML:         "<h3>Список</h3><button>Купить</button>",
		Caption:      "Список «Купить»",
		AllowQueries: true,
		ChatData:     `{"r":[]}`,
		Width:        320,
		Height:       240,
	})
	if err != nil {
		t.Fatalf("SendWidget: %v", err)
	}
	if sent.RemoteMessageID != "100" || sent.ConversationID != "42" {
		t.Fatalf("sent = %+v, want message 100 in chat 42", sent)
	}
	call := api.waitForCall(t, "sendWidget")
	if got := call.body["chat_id"]; got != float64(42) {
		t.Errorf("chat_id = %v, want 42", got)
	}
	if got := call.body["html"]; got != "<h3>Список</h3><button>Купить</button>" {
		t.Errorf("html = %v", got)
	}
	if got := call.body["caption"]; got != "Список «Купить»" {
		t.Errorf("caption = %v", got)
	}
	if got := call.body["allow_queries"]; got != true {
		t.Errorf("allow_queries = %v, want true", got)
	}
	if got := call.body["chat_data"]; got != `{"r":[]}` {
		t.Errorf("chat_data = %v", got)
	}
	if got := call.body["width"]; got != float64(320) {
		t.Errorf("width = %v", got)
	}
	if got := call.body["height"]; got != float64(240) {
		t.Errorf("height = %v", got)
	}
	for _, field := range []string{"is_shared", "parse_mode"} {
		if _, exists := call.body[field]; exists {
			t.Errorf("sendWidget carried %s = %v, want it omitted", field, call.body[field])
		}
	}
}

func TestSendWidgetValidatesBeforeCalling(t *testing.T) {
	api := newFakeBotAPI(t)
	adapter := newTestAdapter(t, api, nil)

	if _, err := adapter.SendWidget(context.Background(), privateAddress(), unibot.Widget{HTML: "<b>x</b>\x00"}); err == nil {
		t.Fatal("SendWidget with NUL = nil, want an error")
	}
	if calls := api.callsOf("sendWidget"); len(calls) != 0 {
		t.Fatalf("sendWidget was called for an invalid widget: %+v", calls)
	}
}

func TestWidgetQueryBecomesEvent(t *testing.T) {
	api := newFakeBotAPI(t)
	adapter := newTestAdapter(t, api, nil)

	adapter.handleUpdate(context.Background(), tgUpdate{WidgetQuery: &tgWidgetQuery{
		ID:           "q-1",
		From:         &tgUser{ID: 42},
		Chat:         &tgChat{ID: 42, Type: "private"},
		MessageID:    7,
		ChatInstance: "ci-1",
		Data:         "t:abc",
	}})

	select {
	case event := <-adapter.Events():
		if event.Kind != unibot.EventWidgetQuery {
			t.Fatalf("kind = %q, want widget_query", event.Kind)
		}
		if event.AckToken != "q-1" {
			t.Errorf("ack token = %q, want q-1", event.AckToken)
		}
		if event.RemoteUserID != "42" || event.ConversationID != "42" {
			t.Errorf("event user/chat = %q/%q, want 42/42", event.RemoteUserID, event.ConversationID)
		}
		q := event.WidgetQuery
		if q == nil || q.QueryID != "q-1" || q.Data != "t:abc" || q.ChatInstance != "ci-1" || q.MessageID != "7" {
			t.Fatalf("widget query = %+v", q)
		}
	case <-time.After(time.Second):
		t.Fatal("the widget query produced no event")
	}

	// The adapter never answers a query it emitted: the runtime or the
	// handler does.
	if calls := api.callsOf("answerWidgetQuery"); len(calls) != 0 {
		t.Fatalf("the adapter answered the widget query immediately: %+v", calls)
	}
}

func TestWidgetQueryFromGroupIsDroppedAndAnswered(t *testing.T) {
	api := newFakeBotAPI(t)
	adapter := newTestAdapter(t, api, nil)

	adapter.handleUpdate(context.Background(), tgUpdate{WidgetQuery: &tgWidgetQuery{
		ID:   "q-1",
		From: &tgUser{ID: 42},
		Chat: &tgChat{ID: -100, Type: "group"},
		Data: "t:abc",
	}})

	select {
	case event := <-adapter.Events():
		t.Fatalf("group widget query produced an event: %+v", event)
	case <-time.After(100 * time.Millisecond):
	}
	call := api.waitForCall(t, "answerWidgetQuery")
	if call.body["widget_query_id"] != "q-1" {
		t.Errorf("widget_query_id = %v, want q-1", call.body["widget_query_id"])
	}
}

func TestAnswerWidgetQuery(t *testing.T) {
	api := newFakeBotAPI(t)
	adapter := newTestAdapter(t, api, nil)

	if err := adapter.AnswerWidgetQuery(context.Background(), "q-1", `{"ok":true}`); err != nil {
		t.Fatalf("AnswerWidgetQuery: %v", err)
	}
	call := api.waitForCall(t, "answerWidgetQuery")
	if call.body["widget_query_id"] != "q-1" || call.body["data"] != `{"ok":true}` {
		t.Fatalf("answerWidgetQuery body = %+v", call.body)
	}

	// An empty answer omits data, which is a valid answer.
	if err := adapter.AnswerWidgetQuery(context.Background(), "q-2", ""); err != nil {
		t.Fatalf("AnswerWidgetQuery empty: %v", err)
	}
	calls := api.callsOf("answerWidgetQuery")
	last := calls[len(calls)-1]
	if _, exists := last.body["data"]; exists {
		t.Errorf("empty answer carried data = %v", last.body["data"])
	}
	if err := adapter.AnswerWidgetQuery(context.Background(), "", "x"); err != nil {
		t.Fatalf("AnswerWidgetQuery without id: %v", err)
	}
}

func TestEditWidgetData(t *testing.T) {
	api := newFakeBotAPI(t)
	adapter := newTestAdapter(t, api, nil)
	sent := unibot.SentMessage{Platform: unibot.PlatformTelegram, ConversationID: "42", RemoteMessageID: "100"}

	if err := adapter.EditWidgetData(context.Background(), sent, `{"r":[]}`); err != nil {
		t.Fatalf("EditWidgetData: %v", err)
	}
	call := api.waitForCall(t, "editMessageWidgetData")
	if call.body["chat_id"] != float64(42) || call.body["message_id"] != float64(100) || call.body["chat_data"] != `{"r":[]}` {
		t.Fatalf("editMessageWidgetData body = %+v", call.body)
	}

	// An edit that changes nothing is the state the caller wanted.
	api.setFailureText("editMessageWidgetData", "Bad Request: message is not modified")
	if err := adapter.EditWidgetData(context.Background(), sent, `{"r":[]}`); err != nil {
		t.Fatalf("EditWidgetData not modified = %v, want nil", err)
	}

	api.setFailureText("editMessageWidgetData", "Bad Request: message to edit not found")
	if err := adapter.EditWidgetData(context.Background(), sent, `{"r":[]}`); err == nil {
		t.Fatal("EditWidgetData of a deleted message = nil, want an error")
	}
}

func TestGetUpdatesAllowsWidgetQueries(t *testing.T) {
	api := newFakeBotAPI(t)
	adapter := newTestAdapter(t, api, nil)

	if _, err := adapter.getUpdates(context.Background(), 0); err != nil {
		t.Fatalf("getUpdates: %v", err)
	}
	call := api.waitForCall(t, "getUpdates")
	raw, ok := call.body["allowed_updates"].([]any)
	if !ok {
		t.Fatalf("allowed_updates = %v", call.body["allowed_updates"])
	}
	var updates []string
	for _, item := range raw {
		updates = append(updates, item.(string))
	}
	if !strings.Contains(strings.Join(updates, ","), "widget_query") {
		t.Fatalf("allowed_updates = %v, want widget_query", updates)
	}
}
