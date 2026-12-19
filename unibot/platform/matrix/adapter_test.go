package matrix

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	unibot "github.com/maksimkurb/cublyverse/unibot"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/attachment"
	"maunium.net/go/mautrix/event"
)

// TestRenderMessageHTML covers M2-1 for Matrix: the formatted body carries the
// HTML subset, the plain body stays the fallback.
func TestRenderMessageHTML(t *testing.T) {
	tests := []struct {
		name          string
		message       unibot.Message
		wantBody      string
		wantFormatted string
		wantFormat    bool
		wantReactions int
	}{
		{
			name:     "plain text",
			message:  unibot.Message{Text: "первая\nвторая"},
			wantBody: "первая\nвторая",
		},
		{
			name:          "html newlines become line breaks",
			message:       unibot.Message{Text: "a\nb", HTML: "<b>a</b>\nb"},
			wantBody:      "a\nb",
			wantFormatted: "<b>a</b><br>b",
			wantFormat:    true,
		},
		{
			name:     "plain text is not formatted",
			message:  unibot.Message{Text: "музыка & кино"},
			wantBody: "музыка & кино",
		},
		{
			name:          "html",
			message:       unibot.Message{Text: "Первое напоминание", HTML: "<b>Первое напоминание</b>"},
			wantBody:      "Первое напоминание",
			wantFormatted: "<b>Первое напоминание</b>",
			wantFormat:    true,
		},
		{
			name:          "html only",
			message:       unibot.Message{HTML: "Готово <i>сегодня</i>"},
			wantBody:      "Готово сегодня",
			wantFormatted: "Готово <i>сегодня</i>",
			wantFormat:    true,
		},
		{
			name: "html with an action",
			message: unibot.Message{
				Text: "Напоминание",
				HTML: "<b>Напоминание</b>",
				Actions: [][]unibot.Action{{{
					ID:    "done",
					Label: "Готово",
					Icon:  "✅",
					Kind:  unibot.ActionSubmit,
				}}},
			},
			wantBody:      "Напоминание\n\nНажмите реакцию под сообщением:\n• ✅ — Готово",
			wantFormatted: "<b>Напоминание</b><br><br><i>Нажмите реакцию под сообщением:</i><ul><li>✅ — Готово</li></ul>",
			wantFormat:    true,
			wantReactions: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content, reactions, err := renderMessage(tt.message)
			if err != nil {
				t.Fatalf("renderMessage: %v", err)
			}
			if content.Body != tt.wantBody {
				t.Errorf("body = %q, want %q", content.Body, tt.wantBody)
			}
			if tt.wantFormat {
				if content.FormattedBody != tt.wantFormatted {
					t.Errorf("formatted body = %q, want %q", content.FormattedBody, tt.wantFormatted)
				}
				if content.Format != "org.matrix.custom.html" {
					t.Errorf("format = %q, want org.matrix.custom.html", content.Format)
				}
			} else if content.FormattedBody != "" {
				t.Errorf("formatted body = %q, want none", content.FormattedBody)
			}
			if len(reactions) != tt.wantReactions {
				t.Errorf("reactions = %v, want %d", reactions, tt.wantReactions)
			}
		})
	}
}

// TestRenderMessageEscapesActionLabels checks that action labels and URLs of
// a message are escaped inside the formatted body.
func TestRenderMessageEscapesActionLabels(t *testing.T) {
	content, _, err := renderMessage(unibot.Message{
		Text: "Открыть",
		Actions: [][]unibot.Action{{{
			ID:    "open",
			Label: "Открыть <приложение>",
			Kind:  unibot.ActionURL,
			URL:   "https://example.com/app/?a=1&b=2",
		}}},
	})
	if err != nil {
		t.Fatalf("renderMessage: %v", err)
	}
	if strings.Contains(content.FormattedBody, "<приложение>") {
		t.Fatalf("formatted body is not escaped: %q", content.FormattedBody)
	}
	if !strings.Contains(content.FormattedBody, "a=1&amp;b=2") {
		t.Fatalf("formatted body does not escape the URL: %q", content.FormattedBody)
	}
}

// TestAckIsANoOp checks that Matrix accepts an acknowledgement without doing
// anything.
func TestAckIsANoOp(t *testing.T) {
	adapter := &Adapter{}
	if err := adapter.Ack(t.Context(), "token", "текст", true); err != nil {
		t.Fatalf("Ack: %v", err)
	}
}

// newMediaAdapter builds a Matrix adapter whose client points at handler, so
// media download requests hit the test server.
func newMediaAdapter(t *testing.T, handler http.Handler) *Adapter {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@bot:example.org", "token")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return &Adapter{
		cfg:    Config{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))},
		client: cli,
		events: make(chan unibot.Event, 4),
	}
}

func audioEvent(content *event.MessageEventContent) *event.Event {
	return &event.Event{
		Sender:  "@alice:example.org",
		ID:      "$evt",
		RoomID:  "!room:example.org",
		Type:    event.EventMessage,
		Content: event.Content{Parsed: content},
	}
}

func nextEvent(t *testing.T, adapter *Adapter) unibot.Event {
	t.Helper()
	select {
	case evt := <-adapter.Events():
		return evt
	default:
		t.Fatal("the message produced no event")
		return unibot.Event{}
	}
}

// TestMatrixTypingSendsTypingEvent checks the Matrix typing capability: PUT
// m.typing with typing=true and the short timeout, then typing=false to clear.
func TestMatrixTypingSendsTypingEvent(t *testing.T) {
	type putRequest struct {
		method string
		path   string
		body   map[string]any
	}
	var mu sync.Mutex
	var requests []putRequest
	adapter := newMediaAdapter(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		requests = append(requests, putRequest{method: r.Method, path: r.URL.Path, body: body})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	address := unibot.Address{
		Platform:       unibot.PlatformMatrix,
		RemoteUserID:   "@alice:example.org",
		ConversationID: "!room:example.org",
	}
	ctx := context.Background()
	if err := adapter.Typing(ctx, address, true); err != nil {
		t.Fatalf("Typing(true): %v", err)
	}
	if err := adapter.Typing(ctx, address, false); err != nil {
		t.Fatalf("Typing(false): %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 {
		t.Fatalf("requests = %+v, want two typing requests", requests)
	}
	for _, req := range requests {
		if req.method != http.MethodPut || !strings.Contains(req.path, "/typing/") || !strings.Contains(req.path, "!room:example.org") {
			t.Errorf("request = %+v, want PUT /rooms/.../typing/...", req)
		}
	}
	if requests[0].body["typing"] != true {
		t.Errorf("first typing = %v, want true", requests[0].body["typing"])
	}
	if requests[0].body["timeout"] != float64(5000) {
		t.Errorf("first timeout = %v, want 5000 ms", requests[0].body["timeout"])
	}
	if requests[1].body["typing"] != false {
		t.Errorf("second typing = %v, want false", requests[1].body["typing"])
	}
	if _, hasTimeout := requests[1].body["timeout"]; hasTimeout {
		t.Errorf("clear timeout = %v, want omitted", requests[1].body["timeout"])
	}
}

// TestMatrixAudioMessageDownloads covers an unencrypted m.audio voice note
// (and an audio m.file): the transport downloads it into IncomingMessage.Audio.
func TestMatrixAudioMessageDownloads(t *testing.T) {
	payload := []byte("ogg-opus-voice")
	adapter := newMediaAdapter(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/media/download/example.org/voice1") {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(payload)
	}))
	adapter.onMessage(context.Background(), audioEvent(&event.MessageEventContent{
		MsgType: event.MsgAudio,
		Body:    "voice.ogg",
		URL:     "mxc://example.org/voice1",
		Info:    &event.FileInfo{MimeType: "audio/ogg", Size: len(payload)},
	}))
	evt := nextEvent(t, adapter)
	if evt.Message == nil || evt.Message.Audio == nil {
		t.Fatalf("event = %+v, want audio", evt)
	}
	got := evt.Message.Audio
	if string(got.Data) != string(payload) || got.MIMEType != "audio/ogg" || got.FileName != "voice.ogg" || got.TooLarge {
		t.Fatalf("audio = %+v, want the downloaded bytes and declared metadata", got)
	}
	if evt.Message.Text != "" || evt.Message.Command != nil {
		t.Errorf("audio message text/command = %q/%+v, want empty", evt.Message.Text, evt.Message.Command)
	}

	// An m.file carrying an audio MIME is a voice/audio message too.
	adapter2 := newMediaAdapter(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	adapter2.onMessage(context.Background(), audioEvent(&event.MessageEventContent{
		MsgType: event.MsgFile,
		Body:    "clip.mp3",
		URL:     "mxc://example.org/clip1",
		Info:    &event.FileInfo{MimeType: "audio/mpeg", Size: len(payload)},
	}))
	evt2 := nextEvent(t, adapter2)
	if evt2.Message == nil || evt2.Message.Audio == nil || evt2.Message.Audio.MIMEType != "audio/mpeg" || string(evt2.Message.Audio.Data) != string(payload) {
		t.Fatalf("m.file audio = %+v", evt2.Message)
	}
}

// TestMatrixEncryptedAudioDownload covers E2EE media: the encrypted file is
// downloaded and decrypted before it reaches the handler.
func TestMatrixEncryptedAudioDownload(t *testing.T) {
	plaintext := []byte("encrypted-opus-voice")
	enc := attachment.NewEncryptedFile()
	ciphertext := enc.Encrypt(plaintext)
	// Round-trip through JSON like a real Matrix event, so the decoded key
	// cache and the hash are loaded from the event content.
	raw, err := json.Marshal(enc)
	if err != nil {
		t.Fatalf("marshal encrypted file: %v", err)
	}
	var wire attachment.EncryptedFile
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("unmarshal encrypted file: %v", err)
	}
	adapter := newMediaAdapter(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/media/download/example.org/enc1") {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(ciphertext)
	}))
	adapter.onMessage(context.Background(), audioEvent(&event.MessageEventContent{
		MsgType: event.MsgAudio,
		Body:    "voice.ogg",
		File: &event.EncryptedFileInfo{
			EncryptedFile: wire,
			URL:           "mxc://example.org/enc1",
		},
		Info: &event.FileInfo{MimeType: "audio/ogg", Size: len(ciphertext)},
	}))
	evt := nextEvent(t, adapter)
	if evt.Message == nil || evt.Message.Audio == nil {
		t.Fatalf("event = %+v, want decrypted audio", evt)
	}
	if got := evt.Message.Audio; string(got.Data) != string(plaintext) || got.TooLarge {
		t.Fatalf("audio = %+v, want plaintext %q", got, plaintext)
	}
}

// TestMatrixAudioLimitsAndFallbacks covers: a non-audio m.file stays a text
// message, an oversized attachment is not downloaded, and a failed download
// still emits an audio message with empty Data.
func TestMatrixAudioLimitsAndFallbacks(t *testing.T) {
	t.Run("non-audio file stays text", func(t *testing.T) {
		adapter := newMediaAdapter(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Fatal("non-audio file must not be downloaded")
		}))
		adapter.onMessage(context.Background(), audioEvent(&event.MessageEventContent{
			MsgType: event.MsgFile,
			Body:    "photo.png",
			URL:     "mxc://example.org/photo1",
			Info:    &event.FileInfo{MimeType: "image/png"},
		}))
		evt := nextEvent(t, adapter)
		if evt.Message.Audio != nil || evt.Message.Text != "photo.png" {
			t.Fatalf("message = %+v, want text without audio", evt.Message)
		}
	})
	t.Run("too large", func(t *testing.T) {
		var hits atomic.Int32
		adapter := newMediaAdapter(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			http.NotFound(w, r)
		}))
		adapter.onMessage(context.Background(), audioEvent(&event.MessageEventContent{
			MsgType: event.MsgAudio,
			Body:    "big.ogg",
			URL:     "mxc://example.org/big1",
			Info:    &event.FileInfo{MimeType: "audio/ogg", Size: unibot.MaxIncomingAudioBytes + 1},
		}))
		evt := nextEvent(t, adapter)
		if evt.Message.Audio == nil || !evt.Message.Audio.TooLarge || len(evt.Message.Audio.Data) != 0 {
			t.Fatalf("audio = %+v, want TooLarge", evt.Message.Audio)
		}
		if hits.Load() != 0 {
			t.Errorf("oversized audio triggered %d downloads, want 0", hits.Load())
		}
	})
	t.Run("download failed", func(t *testing.T) {
		adapter := newMediaAdapter(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "gone", http.StatusNotFound)
		}))
		adapter.onMessage(context.Background(), audioEvent(&event.MessageEventContent{
			MsgType: event.MsgAudio,
			Body:    "missing.ogg",
			URL:     "mxc://example.org/missing1",
			Info:    &event.FileInfo{MimeType: "audio/ogg", Size: 10},
		}))
		evt := nextEvent(t, adapter)
		got := evt.Message.Audio
		if got == nil || got.TooLarge || len(got.Data) != 0 {
			t.Fatalf("audio = %+v, want an audio without data", got)
		}
	})
}

// The fallback body of a long Cyrillic edit must stay valid UTF-8, otherwise
// encryption fails and the message is never updated.
func TestEditContentKeepsValidUTF8(t *testing.T) {
	for _, prefix := range []string{"", "a"} {
		content, err := editContent("$event", unibot.Message{Text: prefix + strings.Repeat("щ", 100)})
		if err != nil {
			t.Fatalf("editContent: %v", err)
		}
		if !utf8.ValidString(content.Body) {
			t.Errorf("prefix %q: body is not valid UTF-8: %q", prefix, content.Body)
		}
	}
}
