package agent

import (
	"bufio"
	"context"
	"net"
	"testing"
)

func TestTTSSynthesizeStreamsChunks(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		typ, data, _, err := readWyomingFrame(br)
		if err != nil || typ != "synthesize" || data["text"] != "привет" {
			return
		}
		w := bufio.NewWriter(conn)
		_ = writeWyomingEvent(w, "audio-start", map[string]any{"rate": 24000, "width": 2, "channels": 1}, nil)
		_ = writeWyomingEvent(w, "audio-chunk", map[string]any{"rate": 24000, "width": 2, "channels": 1}, []byte{1, 2, 3, 4})
		_ = writeWyomingEvent(w, "audio-chunk", nil, []byte{5, 6})
		_ = writeWyomingEvent(w, "audio-stop", nil, nil)
		_ = w.Flush()
	}()

	tts := NewTTS("tcp://"+ln.Addr().String(), "aidar", 0)
	var format TTSFormat
	var got []byte
	err = tts.Synthesize(context.Background(), "привет", func(f TTSFormat) error { format = f; return nil }, func(b []byte) error {
		got = append(got, b...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if format.Rate != 24000 || format.Channels != 1 || len(got) != 6 {
		t.Fatalf("format=%+v bytes=%d", format, len(got))
	}
}

func TestTTSNotConfigured(t *testing.T) {
	if err := NewTTS("", "", 0).Synthesize(context.Background(), "x", nil, nil); err != ErrNotConfigured {
		t.Fatalf("err=%v", err)
	}
}
