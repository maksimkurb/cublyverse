package unibot

import (
	"context"
	"sync"
	"testing"
	"time"
)

// widgetTransport is a testTransport that also implements the optional widget
// interfaces.
type widgetTransport struct {
	*testTransport
	mu      sync.Mutex
	widgets []Widget
	edits   []string
	answers []string
}

func newWidgetTransport() *widgetTransport {
	return &widgetTransport{testTransport: &testTransport{platform: PlatformTelegram}}
}

func (w *widgetTransport) SendWidget(_ context.Context, address Address, widget Widget) (SentMessage, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.widgets = append(w.widgets, widget)
	return SentMessage{Platform: PlatformTelegram, RemoteUserID: address.RemoteUserID, ConversationID: address.ConversationID, RemoteMessageID: "77"}, nil
}

func (w *widgetTransport) EditWidgetData(_ context.Context, _ SentMessage, chatData string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.edits = append(w.edits, chatData)
	return nil
}

func (w *widgetTransport) AnswerWidgetQuery(_ context.Context, _, data string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.answers = append(w.answers, data)
	return nil
}

func (w *widgetTransport) answerCalls() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.answers...)
}

func (w *widgetTransport) editCalls() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.edits...)
}

func startWidgetRuntime(t *testing.T, handler Handler, transport *widgetTransport) *Runtime {
	t.Helper()
	_ = transport.eventChan()
	runtime, err := NewRuntimeWithConfig(RuntimeConfig{Logger: discardLogger()}, &testIdentity{}, handler, transport)
	if err != nil {
		t.Fatalf("NewRuntimeWithConfig: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := runtime.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		_ = runtime.Close()
	})
	return runtime
}

// TestWidgetQueryAnswering covers the widget counterpart of Ack: the handler
// answers once, and an unanswered query still gets an empty answer.
func TestWidgetQueryAnswering(t *testing.T) {
	tests := []struct {
		name  string
		reply []string
		want  []string
	}{
		{name: "runtime answers an unanswered query", want: []string{""}},
		{name: "handler answers", reply: []string{`{"ok":true}`}, want: []string{`{"ok":true}`}},
		{name: "second answer is a no-op", reply: []string{`{"ok":true}`, `{"ok":false}`}, want: []string{`{"ok":true}`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transport := newWidgetTransport()
			done := make(chan struct{})
			handler := func(ctx context.Context, botctx *Context, _ ResolvedEvent) error {
				defer close(done)
				for _, data := range tt.reply {
					if err := botctx.AnswerWidget(ctx, data); err != nil {
						return err
					}
				}
				return nil
			}
			startWidgetRuntime(t, handler, transport)

			transport.eventChan() <- Event{
				Kind:           EventWidgetQuery,
				Platform:       PlatformTelegram,
				RemoteUserID:   "42",
				ConversationID: "42",
				ReceivedAt:     time.Now(),
				AckToken:       "q-1",
				WidgetQuery:    &WidgetQueryEvent{QueryID: "q-1", Data: "t:abc", MessageID: "7"},
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the handler did not run")
			}
			waitFor(t, func() bool { return len(transport.answerCalls()) == len(tt.want) })
			got := transport.answerCalls()
			for i := range tt.want {
				if got[i] != tt.want[i] {
					t.Fatalf("answers = %q, want %q", got, tt.want)
				}
			}
		})
	}
}

// TestWidgetAnswerTooLong checks the 1024-byte answer limit.
func TestWidgetAnswerTooLong(t *testing.T) {
	transport := newWidgetTransport()
	var answerErr error
	done := make(chan struct{})
	handler := func(ctx context.Context, botctx *Context, _ ResolvedEvent) error {
		defer close(done)
		answerErr = botctx.AnswerWidget(ctx, string(make([]byte, MaxWidgetAnswerBytes+1)))
		return nil
	}
	startWidgetRuntime(t, handler, transport)
	transport.eventChan() <- Event{
		Kind: EventWidgetQuery, Platform: PlatformTelegram, RemoteUserID: "42", AckToken: "q-1",
		WidgetQuery: &WidgetQueryEvent{QueryID: "q-1"},
	}
	<-done
	if answerErr == nil {
		t.Fatal("AnswerWidget with an oversized answer = nil, want an error")
	}
	// The runtime still answers the query, with an empty answer.
	waitFor(t, func() bool { return len(transport.answerCalls()) == 1 })
	if got := transport.answerCalls()[0]; got != "" {
		t.Fatalf("fallback answer = %q, want an empty answer", got)
	}
}

// TestSendWidgetAndEditData covers the runtime helpers over the optional
// transport interfaces.
func TestSendWidgetAndEditData(t *testing.T) {
	transport := newWidgetTransport()
	runtime := startWidgetRuntime(t, func(context.Context, *Context, ResolvedEvent) error { return nil }, transport)

	widget := Widget{HTML: "<b>Купить</b>", Caption: "Список", AllowQueries: true, ChatData: `{"a":1}`}
	sent, err := runtime.SendWidgetToAddress(context.Background(), Address{
		Platform: PlatformTelegram, RemoteUserID: "42", ConversationID: "42",
	}, widget)
	if err != nil {
		t.Fatalf("SendWidgetToAddress: %v", err)
	}
	if sent.RemoteMessageID != "77" {
		t.Errorf("message id = %q, want 77", sent.RemoteMessageID)
	}
	if len(transport.widgets) != 1 || transport.widgets[0].Caption != "Список" {
		t.Fatalf("widgets = %+v, want the widget", transport.widgets)
	}
	if err := runtime.EditWidgetData(context.Background(), sent, `{"a":2}`); err != nil {
		t.Fatalf("EditWidgetData: %v", err)
	}
	if edits := transport.editCalls(); len(edits) != 1 || edits[0] != `{"a":2}` {
		t.Fatalf("edits = %q, want the new chat data", edits)
	}
	if err := runtime.EditWidgetData(context.Background(), sent, string(make([]byte, MaxWidgetDataBytes+1))); err == nil {
		t.Fatal("EditWidgetData with oversized data = nil, want an error")
	}
}

// TestSendWidgetRequiresWidgetSupport checks that a transport without the
// widget capability fails clearly instead of silently dropping the widget.
func TestSendWidgetRequiresWidgetSupport(t *testing.T) {
	transport := &testTransport{platform: PlatformMatrix}
	runtime, err := NewRuntimeWithConfig(RuntimeConfig{Logger: discardLogger()}, &testIdentity{},
		func(context.Context, *Context, ResolvedEvent) error { return nil }, transport)
	if err != nil {
		t.Fatal(err)
	}
	_, err = runtime.SendWidgetToAddress(context.Background(), Address{Platform: PlatformMatrix}, Widget{HTML: "<b>x</b>"})
	if err == nil {
		t.Fatal("SendWidgetToAddress on a transport without widgets = nil, want an error")
	}
}

// TestSendWidgetToPrincipalFiltersPlatforms checks that the widget goes only
// to the requested platform, like a plain message.
func TestSendWidgetToPrincipalFiltersPlatforms(t *testing.T) {
	transport := newWidgetTransport()
	runtime, err := NewRuntimeWithConfig(RuntimeConfig{Logger: discardLogger()}, &testIdentity{bindings: []Binding{
		{Platform: PlatformMatrix, RemoteUserID: "@u:x", ConversationID: "!r:x"},
		{Platform: PlatformTelegram, RemoteUserID: "42", ConversationID: "42"},
	}}, func(context.Context, *Context, ResolvedEvent) error { return nil }, transport)
	if err != nil {
		t.Fatal(err)
	}
	sent, err := runtime.SendWidgetToPrincipal(context.Background(), "p", Widget{HTML: "<b>x</b>"},
		DeliveryOptions{Platforms: []Platform{PlatformTelegram}})
	if err != nil {
		t.Fatalf("SendWidgetToPrincipal: %v", err)
	}
	if len(sent) != 1 || sent[0].Platform != PlatformTelegram {
		t.Fatalf("sent = %+v, want one Telegram widget", sent)
	}
	if _, err := runtime.SendWidgetToPrincipal(context.Background(), "p", Widget{HTML: "<b>x</b>"},
		DeliveryOptions{Platforms: []Platform{PlatformMatrix}}); err == nil {
		t.Fatal("a Matrix-only widget send = nil, want an error")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition was not met in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
