package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeWyomingServer is a hand-rolled Wyoming peer: it decodes the framed
// events itself (independently of the client reader), reassembles the PCM
// payloads and answers with scripted transcript events. mode selects the
// answer: "ok" partial+final, "error" an error event, "slow" silence.
func fakeWyomingServer(t *testing.T, mode string) (addr string, pcmCh chan []byte, formatCh chan AudioFormat) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	pcmCh = make(chan []byte, 1)
	formatCh = make(chan AudioFormat, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		var pcm []byte
		for {
			header, data, payload, err := readManual(br)
			if err != nil {
				return
			}
			switch header.Type {
			case "audio-start":
				formatCh <- AudioFormat{
					Rate:     int(data["rate"].(float64)),
					Width:    int(data["width"].(float64)),
					Channels: int(data["channels"].(float64)),
				}
			case "audio-chunk":
				pcm = append(pcm, payload...)
			case "audio-stop":
				pcmCh <- append([]byte(nil), pcm...)
				if mode == "error" {
					writeManual(conn, "error", map[string]any{"text": "boom"}, nil, false)
					return
				}
				if mode == "slow" {
					time.Sleep(2 * time.Second)
					return
				}
				if mode == "delayed" {
					// Silence longer than a one-shot budget, then answer:
					// the streaming idle deadline must outlive it.
					time.Sleep(400 * time.Millisecond)
				}
				writeManual(conn, "transcript-chunk", map[string]any{"text": "борщ"}, nil, false)
				writeManual(conn, "transcript", map[string]any{"text": "борщ со сметаной"}, nil, false)
				writeManual(conn, "transcript-stop", nil, nil, false)
				return
			}
		}
	}()
	return ln.Addr().String(), pcmCh, formatCh
}

// readManual decodes one framed event the slow way: JSON line, data bytes,
// payload bytes; inline data merges under the data bytes.
func readManual(br *bufio.Reader) (wyomingHeader, map[string]any, []byte, error) {
	line, err := br.ReadBytes('\n')
	if err != nil {
		return wyomingHeader{}, nil, nil, err
	}
	var header wyomingHeader
	if err := json.Unmarshal(line, &header); err != nil {
		return header, nil, nil, err
	}
	data := map[string]any{}
	if len(header.Data) > 0 {
		_ = json.Unmarshal(header.Data, &data)
	}
	if header.DataLength > 0 {
		raw := make([]byte, header.DataLength)
		if _, err := io.ReadFull(br, raw); err != nil {
			return header, nil, nil, err
		}
		var fromBytes map[string]any
		if err := json.Unmarshal(raw, &fromBytes); err == nil {
			for k, v := range fromBytes {
				data[k] = v
			}
		}
	}
	var payload []byte
	if header.PayloadLength > 0 {
		payload = make([]byte, header.PayloadLength)
		if _, err := io.ReadFull(br, payload); err != nil {
			return header, nil, nil, err
		}
	}
	return header, data, payload, nil
}

func writeManual(conn net.Conn, typ string, data map[string]any, payload []byte, inline bool) {
	header := wyomingHeader{Type: typ, Version: wyomingVersion, PayloadLength: len(payload)}
	var dataJSON []byte
	if len(data) > 0 {
		dataJSON, _ = json.Marshal(data)
		header.DataLength = len(dataJSON)
		if inline {
			header.Data = dataJSON
		}
	}
	line, _ := json.Marshal(header)
	_, _ = conn.Write(append(line, '\n'))
	_, _ = conn.Write(dataJSON)
	_, _ = conn.Write(payload)
}

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func wyomingClient(addr string, timeout time.Duration) *STT {
	return NewSTT(Config{BaseURL: "tcp://" + addr, Protocol: "wyoming", Timeout: timeout, Logger: discardLogger()})
}

func TestWyomingTranscribeFrames(t *testing.T) {
	addr, pcmCh, formatCh := fakeWyomingServer(t, "ok")
	pcm := make([]byte, 40000)
	for i := range pcm {
		pcm[i] = byte(i % 251)
	}
	wav := encodeWAV(AudioFormat{Rate: 16000, Width: 2, Channels: 1}, pcm)
	text, err := wyomingClient(addr, 5*time.Second).Transcribe(context.Background(), wav, "audio/wav")
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}
	if text != "борщ со сметаной" {
		t.Fatalf("text = %q, want the final transcript", text)
	}
	select {
	case format := <-formatCh:
		if format != (AudioFormat{Rate: 16000, Width: 2, Channels: 1}) {
			t.Errorf("audio-start format = %+v", format)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no audio-start seen")
	}
	select {
	case got := <-pcmCh:
		if len(got) != len(pcm) {
			t.Fatalf("reassembled PCM = %d bytes, want %d", len(got), len(pcm))
		}
		for i := range pcm {
			if got[i] != pcm[i] {
				t.Fatalf("PCM mismatch at %d", i)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no audio-stop seen")
	}
}

func TestWyomingTranscribeErrorEvent(t *testing.T) {
	addr, _, _ := fakeWyomingServer(t, "error")
	_, err := wyomingClient(addr, 5*time.Second).Transcribe(context.Background(), []byte{1, 2, 3, 4}, "audio/wav")
	if err == nil {
		t.Fatal("an error event must fail the transcription")
	}
	if strings.Contains(err.Error(), "boom") {
		t.Fatalf("error leaks server text: %v", err)
	}
}

func TestWyomingTranscribeTimeout(t *testing.T) {
	addr, _, _ := fakeWyomingServer(t, "slow")
	start := time.Now()
	wav := encodeWAV(AudioFormat{Rate: 16000, Width: 2, Channels: 1}, make([]byte, 6400))
	_, err := wyomingClient(addr, 150*time.Millisecond).Transcribe(context.Background(), wav, "audio/wav")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("timeout not respected: %v", time.Since(start))
	}
}

func TestWyomingStreamPartialsBeforeFinal(t *testing.T) {
	addr, _, _ := fakeWyomingServer(t, "ok")
	frames := make(chan []byte, 2)
	events := make(chan TranscriptEvent, 8)
	done := make(chan error, 1)
	go func() {
		done <- wyomingClient(addr, 5*time.Second).TranscribeStream(
			context.Background(), AudioFormat{Rate: 16000, Width: 2, Channels: 1}, frames, events)
	}()
	frames <- []byte{1, 2, 3, 4}
	frames <- []byte{5, 6, 7, 8}
	close(frames)
	var kinds []string
	var joined string
	// The producer closes events on return: drain until closed, then the
	// done result (selecting on both races the buffered final event).
	for ev := range events {
		if ev.Final {
			kinds = append(kinds, "final")
		} else {
			kinds = append(kinds, "partial")
		}
		joined += ev.Text
	}
	if err := <-done; err != nil {
		t.Fatalf("TranscribeStream: %v", err)
	}
	if len(kinds) != 2 || kinds[0] != "partial" || kinds[1] != "final" {
		t.Fatalf("events = %v, want partial then final", kinds)
	}
	if !strings.Contains(joined, "борщ") {
		t.Fatalf("event texts = %q", joined)
	}
}

// TranscribeUtterance recognises one complete segment over one connection
// and returns the final transcript (streaming voice v2 segmentation).
func TestWyomingTranscribeUtterance(t *testing.T) {
	addr, pcmCh, _ := fakeWyomingServer(t, "ok")
	pcm := make([]byte, 6400)
	for i := range pcm {
		pcm[i] = byte(i % 251)
	}
	text, err := wyomingClient(addr, 5*time.Second).TranscribeUtterance(
		context.Background(), AudioFormat{Rate: 16000, Width: 2, Channels: 1}, pcm)
	if err != nil {
		t.Fatalf("TranscribeUtterance: %v", err)
	}
	if text != "борщ со сметаной" {
		t.Fatalf("text = %q, want the final transcript", text)
	}
	select {
	case got := <-pcmCh:
		if len(got) != len(pcm) {
			t.Fatalf("reassembled PCM = %d bytes, want %d", len(got), len(pcm))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no audio-stop seen")
	}
}

func TestStreamIdleTimeoutFloor(t *testing.T) {
	cases := []struct {
		cfg  Config
		want time.Duration
	}{
		{Config{Timeout: 10 * time.Second}, 60 * time.Second},
		{Config{Timeout: 45 * time.Second}, 60 * time.Second},
		{Config{Timeout: 90 * time.Second}, 90 * time.Second},
		{Config{Timeout: 10 * time.Second, StreamIdleTimeout: 150 * time.Millisecond}, 150 * time.Millisecond},
		{Config{}, 60 * time.Second},
	}
	for _, tc := range cases {
		if got := newBase(tc.cfg).streamIdleTimeout(); got != tc.want {
			t.Errorf("cfg %+v idle = %v, want %v", tc.cfg, got, tc.want)
		}
	}
}

// A streaming utterance whose first server event arrives after the
// one-shot timeout still completes when the idle deadline is generous;
// with a tiny idle deadline the same silence kills the stream.
func TestWyomingStreamIdleDeadline(t *testing.T) {
	run := func(t *testing.T, mode string, idle time.Duration) (string, error) {
		t.Helper()
		addr, _, _ := fakeWyomingServer(t, mode)
		client := NewSTT(Config{BaseURL: "tcp://" + addr, Protocol: "wyoming", Timeout: 100 * time.Millisecond, StreamIdleTimeout: idle, Logger: discardLogger()})
		frames := make(chan []byte, 2)
		events := make(chan TranscriptEvent, 8)
		done := make(chan error, 1)
		go func() {
			done <- client.TranscribeStream(context.Background(), AudioFormat{Rate: 16000, Width: 2, Channels: 1}, frames, events)
		}()
		frames <- []byte{1, 2, 3, 4}
		close(frames)
		var final string
		for ev := range events {
			if ev.Final {
				final = ev.Text
			}
		}
		err := <-done
		return final, err
	}

	final, err := run(t, "delayed", 1500*time.Millisecond)
	if err != nil || final != "борщ со сметаной" {
		t.Fatalf("survives silence within idle: final=%q err=%v", final, err)
	}

	start := time.Now()
	if _, err := run(t, "slow", 150*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("silence beyond idle: err = %v, want deadline exceeded", err)
	}
	if time.Since(start) > 1500*time.Millisecond {
		t.Fatalf("idle deadline not respected: %v", time.Since(start))
	}
}

func TestStreamCompleteDeltas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req["stream"] != true {
			t.Errorf("stream flag = %v, want true", req["stream"])
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for _, delta := range []string{`{"reply": "При`, `вет", "ops": []}`} {
			chunk, _ := json.Marshal(map[string]any{
				"choices": []any{map[string]any{"delta": map[string]any{"content": delta}}},
			})
			fmt.Fprintf(w, "data: %s\n\n", chunk)
			if flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()
	chat := NewChat(Config{BaseURL: srv.URL, Model: "m", Timeout: 5 * time.Second, Logger: discardLogger()})
	deltas, err := chat.StreamComplete(context.Background(), ChatRequest{
		Messages: []Message{{Role: "user", Content: "hi"}}, JSONMode: true,
	})
	if err != nil {
		t.Fatalf("StreamComplete: %v", err)
	}
	var got string
	for d := range deltas {
		got += d.Content
	}
	if got != `{"reply": "Привет", "ops": []}` {
		t.Fatalf("accumulated = %q", got)
	}
}

// Reasoning (both spellings) and tool-call fragments arrive as typed
// deltas; tool name/args accumulate by index across chunks.
func TestStreamCompleteReasoningAndTools(t *testing.T) {
	chunks := []map[string]any{
		{"delta": map[string]any{"reasoning_content": "думаю: "}},
		{"delta": map[string]any{"reasoning": "проверяю память"}},
		{"delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "function": map[string]any{"name": "food", "arguments": `{"q":`}}}}},
		{"delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "function": map[string]any{"arguments": `"борщ"}`}}}}},
		{"delta": map[string]any{"content": `{"reply": "ок"}`}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for _, delta := range chunks {
			chunk, _ := json.Marshal(map[string]any{"choices": []any{delta}})
			fmt.Fprintf(w, "data: %s\n\n", chunk)
			if flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()
	chat := NewChat(Config{BaseURL: srv.URL, Model: "m", Timeout: 5 * time.Second, Logger: discardLogger()})
	deltas, err := chat.StreamComplete(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatalf("StreamComplete: %v", err)
	}
	var reasoning, content string
	var toolNames []string
	args := map[int]string{}
	for d := range deltas {
		reasoning += d.Reasoning
		content += d.Content
		if d.ToolName != "" || d.ToolArgsDelta != "" {
			toolNames = append(toolNames, d.ToolName)
			args[d.ToolIndex] += d.ToolArgsDelta
		}
	}
	if reasoning != "думаю: проверяю память" {
		t.Fatalf("reasoning = %q", reasoning)
	}
	if content != `{"reply": "ок"}` {
		t.Fatalf("content = %q", content)
	}
	if len(toolNames) == 0 || toolNames[0] != "food" {
		t.Fatalf("tool names = %v, want first fragment carrying the name", toolNames)
	}
	if args[0] != `{"q":"борщ"}` {
		t.Fatalf("accumulated args = %q", args[0])
	}
}

func TestStreamCompleteNotConfigured(t *testing.T) {
	if _, err := NewChat(Config{}).StreamComplete(context.Background(), ChatRequest{}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v, want ErrNotConfigured", err)
	}
}
