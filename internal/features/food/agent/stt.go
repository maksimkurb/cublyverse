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

// STT calls POST {base}/v1/audio/transcriptions.
type STT struct{ b base }

// NewSTT builds a speech-to-text client.
func NewSTT(cfg Config) *STT { return &STT{b: newBase(cfg)} }

// Configured reports whether the endpoint has an address and a model.
func (c *STT) Configured() bool { return c.b.configured() }

// Transcribe sends audio (for example webm/opus as recorded by the browser)
// and returns the recognised text. The language is fixed to Russian.
func (c *STT) Transcribe(ctx context.Context, audio []byte, mimeType string) (string, error) {
	if !c.Configured() {
		return "", ErrNotConfigured
	}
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
