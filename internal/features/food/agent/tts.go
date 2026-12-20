package agent

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// TTSFormat is the PCM shape of a synthesised stream.
type TTSFormat struct {
	Rate     int
	Width    int // bytes per sample
	Channels int
}

// TTS speaks the Wyoming text-to-speech protocol over TCP
// (tcp://host:port): synthesize in, audio-start, audio-chunk… and
// audio-stop out. Chunks are handed to the caller as they arrive, so playback
// can start before the sentence is finished.
type TTS struct {
	addr    string
	voice   string
	timeout time.Duration
}

// DefaultTTSTimeout bounds one synthesis (connection to the last chunk).
const DefaultTTSTimeout = 60 * time.Second

// NewTTS builds a client; an empty address leaves it unconfigured.
func NewTTS(baseURL, voice string, timeout time.Duration) *TTS {
	if timeout <= 0 {
		timeout = DefaultTTSTimeout
	}
	return &TTS{
		addr:    strings.TrimPrefix(strings.TrimRight(strings.TrimSpace(baseURL), "/"), "tcp://"),
		voice:   strings.TrimSpace(voice),
		timeout: timeout,
	}
}

// Configured reports whether the endpoint has an address.
func (t *TTS) Configured() bool { return t != nil && t.addr != "" }

// Synthesize renders text. onFormat is called once before the first chunk;
// onAudio gets every PCM chunk in order. An error from a callback stops the
// synthesis.
func (t *TTS) Synthesize(ctx context.Context, text string, onFormat func(TTSFormat) error, onAudio func([]byte) error) error {
	if !t.Configured() {
		return ErrNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	dialer := net.Dialer{Timeout: t.timeout}
	conn, err := dialer.DialContext(ctx, "tcp", t.addr)
	if err != nil {
		return errors.New("agent synthesize: connect failed")
	}
	defer conn.Close()
	// The context ends the blocked read.
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(t.timeout))

	w := bufio.NewWriter(conn)
	data := map[string]any{"text": text}
	if t.voice != "" {
		data["voice"] = map[string]any{"name": t.voice}
	}
	if err := writeWyomingEvent(w, "synthesize", data, nil); err != nil {
		return errors.New("agent synthesize: request failed")
	}
	if err := w.Flush(); err != nil {
		return errors.New("agent synthesize: request failed")
	}

	br := bufio.NewReader(conn)
	started := false
	for {
		typ, event, payload, err := readWyomingFrame(br)
		if err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("agent synthesize: %w", ctx.Err())
			}
			return errors.New("agent synthesize: connection lost")
		}
		switch typ {
		case "audio-start":
			format := TTSFormat{Rate: intField(event, "rate", 24000), Width: intField(event, "width", 2), Channels: intField(event, "channels", 1)}
			if format.Width != 2 {
				return errors.New("agent synthesize: unsupported sample width")
			}
			started = true
			if err := onFormat(format); err != nil {
				return err
			}
		case "audio-chunk":
			if !started {
				return errors.New("agent synthesize: chunk before start")
			}
			if len(payload) > 0 {
				if err := onAudio(payload); err != nil {
					return err
				}
			}
		case "audio-stop":
			return nil
		case "error":
			return errors.New("agent synthesize: server error")
		}
	}
}

func intField(data map[string]any, key string, fallback int) int {
	if v, ok := data[key].(float64); ok && v > 0 {
		return int(v)
	}
	return fallback
}
