package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	secretText = "SECRET-USER-TEXT-борщ"
	secretKey  = "sk-test-key-123"
	secretAns  = "SECRET-MODEL-ANSWER"
)

func TestSTTAndChatNeverLogTexts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secretKey {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/v1/audio/transcriptions":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("multipart: %v", err)
				return
			}
			if r.FormValue("model") != "stt-m" || r.FormValue("language") != "ru" {
				t.Errorf("form = %v", r.MultipartForm.Value)
			}
			f, _, err := r.FormFile("file")
			if err != nil {
				t.Errorf("file: %v", err)
				return
			}
			b, _ := io.ReadAll(f)
			if string(b) != "audio-bytes" {
				t.Errorf("audio = %q", b)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"text": " " + secretAns + " "})
		case "/v1/chat/completions":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["model"] != "agent-m" || req["tool_choice"] == nil || req["tools"] == nil {
				t.Errorf("request = %v", req)
			}
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":null,"tool_calls":[{"function":{"name":"submit_proposal","arguments":"{\"reply\":\"`+secretAns+`\"}"}}]}}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	stt := NewSTT(Config{BaseURL: srv.URL + "/", APIKey: secretKey, Model: "stt-m", Timeout: time.Second, Logger: logger})
	text, err := stt.Transcribe(context.Background(), []byte("audio-bytes"), "audio/webm;codecs=opus")
	if err != nil || text != secretAns {
		t.Fatalf("Transcribe = %q, %v", text, err)
	}
	chat := NewChat(Config{BaseURL: srv.URL, APIKey: secretKey, Model: "agent-m", Timeout: time.Second, Logger: logger})
	resp, err := chat.Complete(context.Background(), ChatRequest{
		Messages:  []Message{{Role: "user", Content: secretText}},
		Tools:     []Tool{{Name: "submit_proposal"}},
		ForceTool: true,
	})
	if err != nil || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "submit_proposal" ||
		!strings.Contains(string(resp.ToolCalls[0].Arguments), secretAns) {
		t.Fatalf("Complete = %+v, %v", resp, err)
	}

	for _, s := range []string{secretText, secretKey, secretAns, "audio-bytes"} {
		if strings.Contains(logs.String(), s) {
			t.Errorf("log contains %q:\n%s", s, logs.String())
		}
	}
	if logs.Len() == 0 {
		t.Error("expected duration/status log lines")
	}
}

func TestErrorsCarryNoBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, secretAns)
	}))
	defer srv.Close()
	chat := NewChat(Config{BaseURL: srv.URL, Model: "m", Logger: slog.New(slog.DiscardHandler)})
	_, err := chat.Complete(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: secretText}}})
	var se *StatusError
	if !errors.As(err, &se) || se.Status != 502 || strings.Contains(err.Error(), secretAns) {
		t.Fatalf("err = %v", err)
	}
}

func TestTimeouts(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	logger := slog.New(slog.DiscardHandler)

	start := time.Now()
	_, err := NewSTT(Config{BaseURL: srv.URL, Model: "m", Timeout: 50 * time.Millisecond, Logger: logger}).
		Transcribe(context.Background(), []byte("x"), "audio/webm")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stt err = %v", err)
	}
	_, err = NewChat(Config{BaseURL: srv.URL, Model: "m", Timeout: 50 * time.Millisecond, Logger: logger}).
		Complete(context.Background(), ChatRequest{})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("chat err = %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("timeouts not respected: %v", time.Since(start))
	}
}

// TestChatProfilePrefix: a Hermes profile prefixes every chat path with
// /p/<profile> (multiplexed secondary profiles on one gateway).
func TestChatProfilePrefix(t *testing.T) {
	var path, delPath, delMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			delPath, delMethod = r.URL.Path, r.Method
			_, _ = io.WriteString(w, `{"deleted":true}`)
			return
		}
		path = r.URL.Path
		w.Header().Set("X-Hermes-Session-Id", "sess-1")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()
	chat := NewChat(Config{BaseURL: srv.URL, Profile: "food", Model: "m", Timeout: time.Second})
	resp, err := chat.Complete(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err != nil || resp.Content != "ok" {
		t.Fatalf("Complete = %+v, %v", resp, err)
	}
	if path != "/p/food/v1/chat/completions" {
		t.Fatalf("path = %q, want /p/food/v1/chat/completions", path)
	}
	if resp.SessionID != "sess-1" {
		t.Fatalf("SessionID = %q, want sess-1", resp.SessionID)
	}
	if err := chat.DeleteSession(context.Background(), resp.SessionID); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if delMethod != http.MethodDelete || delPath != "/p/food/api/sessions/sess-1" {
		t.Fatalf("delete = %s %q, want DELETE /p/food/api/sessions/sess-1", delMethod, delPath)
	}
}

func TestNotConfigured(t *testing.T) {
	if _, err := NewChat(Config{}).Complete(context.Background(), ChatRequest{}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v", err)
	}
	if _, err := NewSTT(Config{BaseURL: "http://x"}).Transcribe(context.Background(), nil, ""); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v", err)
	}
}

// TestClientToolsSupport: Hermes (tools run on the server) does not pass
// client tools through; a plain provider without /v1/capabilities does; an
// inconclusive answer is unknown.
func TestClientToolsSupport(t *testing.T) {
	tests := []struct {
		name          string
		status        int
		body          string
		wantSupported bool
		wantKnown     bool
	}{
		{"hermes server runtime", 200, `{"runtime":{"mode":"server_agent","tool_execution":"server"}}`, false, true},
		{"client execution", 200, `{"runtime":{"tool_execution":"client"}}`, true, true},
		{"plain provider 404", 404, `not found`, true, true},
		{"method not allowed", 405, ``, true, true},
		{"auth failure", 401, ``, false, false},
		{"server error", 500, ``, false, false},
		{"unrelated json", 200, `{"models":[]}`, false, false},
		{"bad json", 200, `nope`, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var path string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path = r.URL.Path
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			chat := NewChat(Config{BaseURL: srv.URL, Profile: "food", Model: "m", Timeout: time.Second})
			supported, known := chat.ClientToolsSupport(context.Background())
			if supported != tc.wantSupported || known != tc.wantKnown {
				t.Fatalf("got supported=%v known=%v, want %v/%v", supported, known, tc.wantSupported, tc.wantKnown)
			}
			if path != "/p/food/v1/capabilities" {
				t.Fatalf("path = %q", path)
			}
		})
	}
	// Unreachable endpoint: unknown, not a crash.
	dead := NewChat(Config{BaseURL: "http://127.0.0.1:1", Model: "m", Timeout: 300 * time.Millisecond})
	if s, k := dead.ClientToolsSupport(context.Background()); s || k {
		t.Fatalf("unreachable: supported=%v known=%v", s, k)
	}
}

// TestClientToolsProxyDetected: where the Hermes client-tools-proxy plugin
// answers /v1/proxy/capabilities, the client reports tools as supported and
// sends chat calls (also under the profile prefix) to its chat route; a
// server without it keeps /v1/chat/completions.
func TestClientToolsProxyDetected(t *testing.T) {
	for name, tc := range map[string]struct {
		profile, caps, wantCaps, wantChat string
	}{
		"proxy":         {"", `{"client_tools":true}`, "/v1/proxy/capabilities", "/v1/proxy/chat/completions"},
		"proxy profile": {"food", `{"client_tools":true}`, "/p/food/v1/proxy/capabilities", "/p/food/v1/proxy/chat/completions"},
		"no proxy":      {"", "", "/v1/proxy/capabilities", "/v1/chat/completions"},
		"proxy says no": {"", `{"client_tools":false}`, "/v1/proxy/capabilities", "/v1/chat/completions"},
	} {
		t.Run(name, func(t *testing.T) {
			var capsPath, chatPath string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/v1/proxy/capabilities"):
					capsPath = r.URL.Path
					if tc.caps == "" {
						http.NotFound(w, r)
						return
					}
					_, _ = io.WriteString(w, tc.caps)
				case strings.HasSuffix(r.URL.Path, "/v1/capabilities"):
					_, _ = io.WriteString(w, `{"runtime":{"tool_execution":"server"}}`)
				default:
					chatPath = r.URL.Path
					_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
				}
			}))
			defer srv.Close()
			chat := NewChat(Config{BaseURL: srv.URL, Profile: tc.profile, Model: "m", Timeout: time.Second})
			supported, known := chat.ClientToolsSupport(context.Background())
			wantProxy := strings.Contains(tc.caps, `true`)
			if supported != wantProxy && wantProxy || known != true {
				t.Fatalf("ClientToolsSupport = %v, %v", supported, known)
			}
			if !wantProxy && supported {
				t.Fatalf("plain Hermes reported client tools as supported")
			}
			if capsPath != tc.wantCaps {
				t.Fatalf("capabilities path = %q, want %q", capsPath, tc.wantCaps)
			}
			if _, err := chat.Complete(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}); err != nil {
				t.Fatal(err)
			}
			if chatPath != tc.wantChat {
				t.Fatalf("chat path = %q, want %q", chatPath, tc.wantChat)
			}
		})
	}
}

func TestChatFinishReasonAndReasoning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"length","message":{"content":"","reasoning_content":"думаю"}}]}`))
	}))
	defer srv.Close()
	chat := NewChat(Config{BaseURL: srv.URL, Model: "m", Timeout: 5 * time.Second, Logger: discardLogger()})
	resp, err := chat.Complete(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if resp.FinishReason != "length" || resp.Reasoning != "думаю" {
		t.Fatalf("response = %+v, want finish_reason length and reasoning", resp)
	}

	streamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer streamSrv.Close()
	deltas, err := NewChat(Config{BaseURL: streamSrv.URL, Model: "m", Timeout: 5 * time.Second, Logger: discardLogger()}).StreamComplete(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatalf("StreamComplete: %v", err)
	}
	gotFinish := ""
	for d := range deltas {
		if d.FinishReason != "" {
			gotFinish = d.FinishReason
		}
	}
	if gotFinish != "length" {
		t.Fatalf("stream finish reason = %q, want length", gotFinish)
	}
}
