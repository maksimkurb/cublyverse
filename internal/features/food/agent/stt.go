package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
)

// STT calls POST {base}/v1/audio/transcriptions (protocol "openai") or
// speaks the Wyoming protocol over TCP (protocol "wyoming", BaseURL
// tcp://host:port; the model is optional there and defaults internally so
// Configured() stays BaseURL+Model).
type STT struct {
	b    base
	addr string // Wyoming TCP target host:port; empty for the HTTP protocol.
}

// NewSTT builds a speech-to-text client.
func NewSTT(cfg Config) *STT {
	stt := &STT{b: newBase(cfg)}
	if cfg.Protocol == "wyoming" {
		stt.addr = strings.TrimPrefix(strings.TrimRight(cfg.BaseURL, "/"), "tcp://")
		if stt.b.cfg.Model == "" {
			stt.b.cfg.Model = "wyoming"
		}
	}
	return stt
}

// Configured reports whether the endpoint has an address and a model.
func (c *STT) Configured() bool { return c.b.configured() }

// Transcribe sends audio (for example webm/opus as recorded by the browser)
// and returns the recognised text. The language is fixed to Russian.
func (c *STT) Transcribe(ctx context.Context, audio []byte, mimeType string) (string, error) {
	if !c.Configured() {
		return "", ErrNotConfigured
	}
	if c.addr != "" {
		return c.wyomingTranscribe(ctx, audio, mimeType)
	}
	return c.transcribeOpenAI(ctx, audio, mimeType)
}

// TranscribeUtterance recognises one complete utterance (the PCM of one
// silence-delimited segment, streaming voice v2) and returns its text. For
// Wyoming it runs one connection (audio-start, chunks, audio-stop, final
// transcript) under the caller's context — the per-segment inference budget
// is the STT timeout: the Wyoming idle deadline (max(Timeout, 60 s),
// refreshed by writes and events) bounds the wait for the final transcript
// after audio-stop; the OpenAI client applies its configured Timeout to the
// call. An empty result is returned as "" without an error so the caller
// can skip the segment.
func (c *STT) TranscribeUtterance(ctx context.Context, format AudioFormat, pcm []byte) (string, error) {
	if !c.Configured() {
		return "", ErrNotConfigured
	}
	if c.addr != "" {
		return c.transcribeUtteranceStream(ctx, format, pcm)
	}
	return c.transcribeOpenAI(ctx, encodeWAV(format, pcm), "audio/wav")
}

// TranscribeStream recognises streamed PCM frames: partials arrive on
// events while frames are still coming, the final transcript last. The
// Wyoming client streams both ways; the OpenAI HTTP client cannot, so it
// buffers the frames and emits one final event (graceful degradation: the
// caller still gets a transcript, just no partials).
func (c *STT) TranscribeStream(ctx context.Context, format AudioFormat, frames <-chan []byte, events chan<- TranscriptEvent) error {
	if !c.Configured() {
		return ErrNotConfigured
	}
	// The producer owns the channel: closing it on return lets consumers
	// drain buffered events deterministically instead of racing done.
	defer close(events)
	if c.addr != "" {
		return c.wyomingStream(ctx, format, frames, events)
	}
	var pcm []byte
	for {
		select {
		case frame, ok := <-frames:
			if !ok {
				text, err := c.transcribeOpenAI(ctx, encodeWAV(format, pcm), "audio/wav")
				if err != nil {
					return err
				}
				return sendTranscript(ctx, events, TranscriptEvent{Text: text, Final: true})
			}
			pcm = append(pcm, frame...)
		case <-ctx.Done():
			return fmt.Errorf("agent transcribe: %w", ctx.Err())
		}
	}
}

func (c *STT) transcribeOpenAI(ctx context.Context, audio []byte, mimeType string) (string, error) {
	if mimeType == "" {
		mimeType = "audio/webm"
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range map[string]string{"model": c.b.cfg.Model, "language": "ru", "response_format": "json"} {
		if err := w.WriteField(k, v); err != nil {
			return "", fmt.Errorf("agent transcribe: %w", err)
		}
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="file"; filename="audio`+extension(mimeType)+`"`)
	h.Set("Content-Type", mimeType)
	part, err := w.CreatePart(h)
	if err != nil {
		return "", fmt.Errorf("agent transcribe: %w", err)
	}
	if _, err := part.Write(audio); err != nil {
		return "", fmt.Errorf("agent transcribe: %w", err)
	}
	if err := w.Close(); err != nil {
		return "", fmt.Errorf("agent transcribe: %w", err)
	}
	req, err := http.NewRequest(http.MethodPost, c.b.cfg.BaseURL+"/v1/audio/transcriptions", &buf)
	if err != nil {
		return "", errors.New("agent transcribe: bad endpoint address")
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	body, err := c.b.do(ctx, "transcribe", req)
	if err != nil {
		return "", err
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", errors.New("agent transcribe: answer is not JSON")
	}
	return strings.TrimSpace(out.Text), nil
}

// extension maps a MIME type to a file suffix some servers use to sniff the codec.
func extension(mimeType string) string {
	mimeType, _, _ = strings.Cut(mimeType, ";")
	switch strings.TrimSpace(mimeType) {
	case "audio/webm":
		return ".webm"
	case "audio/ogg":
		return ".ogg"
	case "audio/mp4":
		return ".m4a"
	case "audio/mpeg":
		return ".mp3"
	case "audio/wav", "audio/x-wav":
		return ".wav"
	}
	return ""
}
