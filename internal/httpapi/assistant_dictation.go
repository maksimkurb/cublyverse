package httpapi

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
)

// assistantDictationChunkMax bounds one PCM chunk (about 16 s of audio).
const assistantDictationChunkMax = 512 << 10

// assistantDictationFinishTimeout bounds the final recognition.
const assistantDictationFinishTimeout = 3 * time.Minute

// dictationPrincipal authenticates a dictation request.
func (h *handlers) dictationPrincipal(w http.ResponseWriter, r *http.Request) (string, bool) {
	principal, ok := h.principalID(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, codeUnauthorized, msgLoginRequired)
		return "", false
	}
	if h.deps.Food == nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "Внутренняя ошибка сервера")
		return "", false
	}
	return principal, true
}

func writeDictationError(w http.ResponseWriter, err error) {
	code, message := voiceInternalError(err)
	status := http.StatusBadRequest
	switch code {
	case food.VoiceDisabled:
		status = http.StatusServiceUnavailable
	case "not_found":
		status = http.StatusNotFound
	case food.VoiceRateLimit:
		status = http.StatusTooManyRequests
	}
	writeError(w, status, code, message)
}

// assistantDictationStart serves POST /assistant/dictation: opens a live
// dictation session of the chat composer.
func (h *handlers) assistantDictationStart(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.dictationPrincipal(w, r)
	if !ok {
		return
	}
	id, err := h.deps.Food.DictationStart(r.Context(), principal)
	if err != nil {
		writeDictationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}

// assistantDictationAudio serves POST /assistant/dictation/{id}/audio: the
// raw PCM16LE mono 16 kHz chunk is appended; the answer is the live text.
func (h *handlers) assistantDictationAudio(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.dictationPrincipal(w, r)
	if !ok {
		return
	}
	pcm, err := io.ReadAll(http.MaxBytesReader(w, r.Body, assistantDictationChunkMax))
	if err != nil {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Некорректный запрос.")
		return
	}
	text, err := h.deps.Food.DictationAudio(principal, r.PathValue("id"), pcm)
	if err != nil {
		writeDictationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}

// assistantDictationFinish serves POST /assistant/dictation/{id}/finish:
// the whole recording is recognised once more and that text is final.
func (h *handlers) assistantDictationFinish(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.dictationPrincipal(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), assistantDictationFinishTimeout)
	defer cancel()
	text, err := h.deps.Food.DictationFinish(ctx, principal, r.PathValue("id"))
	if err != nil {
		writeDictationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}

// assistantDictationCancel serves DELETE /assistant/dictation/{id}.
func (h *handlers) assistantDictationCancel(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.dictationPrincipal(w, r)
	if !ok {
		return
	}
	h.deps.Food.DictationCancel(principal, r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}
