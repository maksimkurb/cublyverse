package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	unibot "github.com/maksimkurb/cublyverse/unibot"
	interactionmemory "github.com/maksimkurb/cublyverse/unibot/interaction/memory"
)

func adapterFor(t *testing.T, handler http.HandlerFunc) *Adapter {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	adapter, err := New(Config{
		Token: "test-token", BaseURL: server.URL,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, interactionmemory.New())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return adapter
}

func videoPath(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "in.mp4")
	if err := os.WriteFile(p, []byte("mp4-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSendVideoUpload(t *testing.T) {
	for _, tt := range []struct {
		name, answer string
		want         unibot.VideoFile
	}{
		{name: "video", answer: `"video":{"file_id":"f1"}`, want: unibot.VideoFile{ID: "f1", Kind: unibot.VideoKindVideo}},
		{name: "animation", answer: `"animation":{"file_id":"f2"}`, want: unibot.VideoFile{ID: "f2", Kind: unibot.VideoKindAnimation}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var fields map[string][]string
			var content, filename string
			adapter := adapterFor(t, func(w http.ResponseWriter, r *http.Request) {
				if path.Base(r.URL.Path) != "sendVideo" {
					t.Errorf("method = %s", r.URL.Path)
				}
				if err := r.ParseMultipartForm(1 << 20); err != nil {
					t.Errorf("parse form: %v", err)
					return
				}
				fields = r.MultipartForm.Value
				file, header, err := r.FormFile("video")
				if err != nil {
					t.Errorf("form file: %v", err)
					return
				}
				data, _ := io.ReadAll(file)
				content, filename = string(data), header.Filename
				_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":7,`+tt.answer+`}}`)
			})
			sent, file, err := adapter.SendVideo(context.Background(), privateAddress(), unibot.Video{
				Path: videoPath(t), Width: 720, Height: 1280, Duration: 61400 * time.Millisecond,
				CaptionHTML: "<b>cap</b>", Silent: true,
			})
			if err != nil {
				t.Fatalf("SendVideo: %v", err)
			}
			if file != tt.want || sent.RemoteMessageID != "7" || sent.ConversationID != "42" {
				t.Fatalf("sent = %+v file = %+v", sent, file)
			}
			want := map[string][]string{
				"chat_id": {"42"}, "supports_streaming": {"true"}, "caption": {"<b>cap</b>"}, "parse_mode": {"HTML"},
				"width": {"720"}, "height": {"1280"}, "duration": {"61"}, "disable_notification": {"true"},
			}
			if !reflect.DeepEqual(fields, want) || content != "mp4-bytes" || filename != "video.mp4" {
				t.Fatalf("fields = %v content = %q filename = %q", fields, content, filename)
			}
		})
	}
}

func TestSendVideoRetriesFloodControl(t *testing.T) {
	var calls atomic.Int32
	adapter := adapterFor(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if calls.Add(1) == 1 {
			_, _ = io.WriteString(w, `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":1}}`)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":1,"video":{"file_id":"f"}}}`)
	})
	if _, _, err := adapter.SendVideo(context.Background(), privateAddress(), unibot.Video{Path: videoPath(t)}); err != nil {
		t.Fatalf("SendVideo: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}
}

func TestSendVideoLongFloodWaitFails(t *testing.T) {
	var calls atomic.Int32
	adapter := adapterFor(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":31}}`)
	})
	_, _, err := adapter.SendVideo(context.Background(), privateAddress(), unibot.Video{Path: videoPath(t)})
	if err == nil || calls.Load() != 1 {
		t.Fatalf("err = %v calls = %d", err, calls.Load())
	}
}

func TestVideoErrors(t *testing.T) {
	stored := unibot.Video{File: unibot.VideoFile{ID: "f", Kind: unibot.VideoKindVideo}}
	for _, tt := range []struct {
		description string
		video       unibot.Video
		want        error
	}{
		{"Bad Request: wrong file identifier/HTTP URL specified", stored, unibot.ErrStaleFile},
		{"Forbidden: bot was blocked by the user", stored, unibot.ErrChatUnavailable},
		{"Forbidden: bot can't initiate conversation with a user", stored, unibot.ErrChatUnavailable},
		{"Bad Request: chat not found", stored, unibot.ErrChatUnavailable},
	} {
		adapter := adapterFor(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"`+tt.description+`"}`)
		})
		_, _, err := adapter.SendVideo(context.Background(), privateAddress(), tt.video)
		if !errors.Is(err, tt.want) {
			t.Errorf("%q: err = %v, want %v", tt.description, err, tt.want)
		}
		if _, err = adapter.AnswerMentionVideo(context.Background(), "q", tt.video); !errors.Is(err, tt.want) {
			t.Errorf("%q answer: err = %v, want %v", tt.description, err, tt.want)
		}
	}
}

func TestMentionAnswersAndReplace(t *testing.T) {
	api := newFakeBotAPI(t)
	adapter := newTestAdapter(t, api, nil)
	ctx := context.Background()
	preview := map[string]any{"is_disabled": true}

	if _, err := adapter.AnswerMention(ctx, "q1", unibot.Message{Text: "loading\nhttps://example.com"}); err != nil {
		t.Fatalf("AnswerMention: %v", err)
	}
	want := map[string]any{"guest_query_id": "q1", "result": map[string]any{
		"type": "article", "id": "1", "title": "loading",
		"input_message_content": map[string]any{"message_text": "loading\nhttps://example.com", "link_preview_options": preview},
	}}
	if got := api.waitForCall(t, "answerGuestQuery").body; !reflect.DeepEqual(got, want) {
		t.Fatalf("answer = %v", got)
	}

	for _, tt := range []struct {
		kind             unibot.VideoKind
		resultType, name string
	}{
		{unibot.VideoKindVideo, "video", "video_file_id"},
		{unibot.VideoKindAnimation, "mpeg4_gif", "mpeg4_file_id"},
	} {
		video := unibot.Video{File: unibot.VideoFile{ID: "f", Kind: tt.kind}, CaptionHTML: "c"}
		if _, err := adapter.AnswerMentionVideo(ctx, "q2", video); err != nil {
			t.Fatalf("AnswerMentionVideo: %v", err)
		}
		got := api.waitForCall(t, "answerGuestQuery").body["result"].(map[string]any)
		if got["type"] != tt.resultType || got[tt.name] != "f" || got["caption"] != "c" || got["parse_mode"] != "HTML" {
			t.Fatalf("result = %v", got)
		}
		if err := adapter.ReplaceWithVideo(ctx, unibot.SentMessage{InlineMessageID: "in"}, video); err != nil {
			t.Fatalf("ReplaceWithVideo: %v", err)
		}
		edit := api.waitForCall(t, "editMessageMedia").body
		media := edit["media"].(map[string]any)
		if edit["inline_message_id"] != "in" || edit["chat_id"] != nil || media["type"] != string(tt.kind) || media["media"] != "f" {
			t.Fatalf("edit = %v", edit)
		}
	}
}

func TestVideoByURL(t *testing.T) {
	api := newFakeBotAPI(t)
	adapter := newTestAdapter(t, api, nil)
	ctx := context.Background()
	const link = "https://v.example.com/a.mp4?sig=secret"
	video := unibot.Video{URL: link, CaptionHTML: "c", Silent: true}

	if err := adapter.ReplaceWithVideo(ctx, unibot.SentMessage{InlineMessageID: "in"}, video); err != nil {
		t.Fatalf("ReplaceWithVideo: %v", err)
	}
	want := map[string]any{"inline_message_id": "in", "media": map[string]any{
		"type": "video", "media": link, "caption": "c", "parse_mode": "HTML", "supports_streaming": true,
	}}
	if got := api.waitForCall(t, "editMessageMedia").body; !reflect.DeepEqual(got, want) {
		t.Fatalf("edit = %v", got)
	}

	var sent map[string]any
	upload := adapterFor(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&sent)
		_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":3,"video":{"file_id":"f"}}}`)
	})
	_, file, err := upload.SendVideo(ctx, privateAddress(), video)
	if err != nil || file.ID != "f" {
		t.Fatalf("SendVideo = %+v, %v", file, err)
	}
	if sent["video"] != link || sent["disable_notification"] != true || sent["width"] != nil || sent["duration"] != nil {
		t.Fatalf("payload = %v", sent)
	}

	for description, rejected := range map[string]bool{
		"Bad Request: failed to get HTTP URL content":           true,
		"Bad Request: wrong file identifier/HTTP URL specified": true,
		"Bad Request: wrong type of the web page content":       true,
		"Bad Request: WEBPAGE_CURL_FAILED " + link:              true,
		"Bad Request: message to edit not found":                false,
		"Forbidden: bot was blocked by the user":                false,
		"Too Many Requests: retry later":                        false,
	} {
		failing := adapterFor(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"`+description+`"}`)
		})
		err := failing.ReplaceWithVideo(ctx, unibot.SentMessage{InlineMessageID: "in"}, video)
		if errors.Is(err, unibot.ErrURLRejected) != rejected || errors.Is(err, unibot.ErrStaleFile) {
			t.Errorf("%q: err = %v, want rejected %v", description, err, rejected)
		}
		if strings.Contains(err.Error(), "secret") {
			t.Errorf("the error carries the address: %v", err)
		}
	}
}
