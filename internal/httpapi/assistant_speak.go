package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// assistantSpeakBodyMax bounds the JSON body of POST /assistant/speak.
const assistantSpeakBodyMax = 8 << 10

// assistantSpeak serves POST /assistant/speak: the phrase is synthesised and
// the raw PCM16LE is streamed back chunk by chunk, so playback starts at the
// first chunk. The format is in the X-Audio-* headers.
func (h *handlers) assistantSpeak(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.dictationPrincipal(w, r)
	if !ok {
		return
	}
	var in struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, assistantSpeakBodyMax)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Некорректный запрос.")
		return
	}
	flusher, _ := w.(http.Flusher)
	wrote := false
	err := h.deps.Food.Speak(r.Context(), principal, in.Text,
		func(f agent.TTSFormat) error {
			hd := w.Header()
			hd.Set("Content-Type", "application/octet-stream")
			hd.Set("Cache-Control", "no-store")
			hd.Set("X-Accel-Buffering", "no")
			hd.Set("X-Audio-Rate", strconv.Itoa(f.Rate))
			hd.Set("X-Audio-Channels", strconv.Itoa(f.Channels))
			w.WriteHeader(http.StatusOK)
			wrote = true
			if flusher != nil {
				flusher.Flush()
			}
			return nil
		},
		func(pcm []byte) error {
			if _, err := w.Write(pcm); err != nil {
				return err
			}
			if flusher != nil {
				flusher.Flush()
			}
			return nil
		})
	if err == nil || wrote {
		// Once the audio has started the status is sent; a late failure just
		// ends the stream and the client plays what it has.
		return
	}
	code, message := voiceInternalError(err)
	status := http.StatusBadGateway
	switch code {
	case food.VoiceDisabled:
		status = http.StatusServiceUnavailable
	case food.VoiceRateLimit:
		status = http.StatusTooManyRequests
	case "invalid":
		status = http.StatusBadRequest
	}
	writeError(w, status, code, message)
}
