package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// foodVoice serves POST /workspaces/{id}/food/voice as server-sent events.
// It is registered on apiMux (inside the session middleware) before the
// generated handler, like food_stream, and excluded from the strict codegen
// (api/oapi-codegen.yaml).
//
// The body is JSON with either audio_base64 (+mime) or text, plus the screen
// context. The answer streams `transcript`, then `proposal` or `reply`, or a
// single `error {code}` event. A foreign space or a space of another mini-app
// answers 404; a personal access token never reaches it (the middleware
// answers 403 for unmapped paths).
func (h *handlers) foodVoice(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.principalID(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, codeUnauthorized, msgLoginRequired)
		return
	}
	if h.deps.Food == nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "Внутренняя ошибка сервера")
		return
	}
	workspaceID := r.PathValue("id")

	var body struct {
		AudioBase64 *string `json:"audio_base64"`
		Mime        string  `json:"mime"`
		Text        *string `json:"text"`
		Screen      string  `json:"screen"`
		Week        string  `json:"week"`
		RecipeID    string  `json:"recipe_id"`
		Step        *int    `json:"step"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 6<<20)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Некорректный запрос")
		return
	}
	in := food.VoiceInput{
		Mime: body.Mime, Screen: body.Screen, Week: body.Week,
		RecipeID: body.RecipeID, Step: body.Step,
	}
	if body.Text != nil {
		in.Text = *body.Text
	}
	if body.AudioBase64 != nil {
		raw := strings.TrimSpace(*body.AudioBase64)
		audio, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			if audio, err = base64.URLEncoding.DecodeString(raw); err != nil {
				writeError(w, http.StatusBadRequest, codeBadRequest, "Некорректный запрос")
				return
			}
		}
		in.Audio = audio
	}

	outcome, err := h.deps.Food.Voice(r.Context(), principal, workspaceID, in)
	if err != nil {
		var verr *food.VoiceError
		switch {
		case errors.As(err, &verr):
			writeVoiceEvents(w, []voiceEvent{{Type: "error", Payload: map[string]string{"code": verr.Code}}})
			return
		case errors.Is(err, workspace.ErrNotFound):
			writeError(w, http.StatusNotFound, codeNotFound, msgWorkspaceNotFound)
			return
		}
		var invalid *food.ValidationError
		if errors.As(err, &invalid) {
			writeError(w, http.StatusBadRequest, codeBadRequest, invalid.Message)
			return
		}
		writeError(w, http.StatusInternalServerError, codeInternal, "Внутренняя ошибка сервера")
		return
	}

	events := []voiceEvent{{Type: "transcript", Payload: map[string]string{"text": outcome.Transcript}}}
	switch {
	case outcome.Proposal != nil:
		events = append(events, voiceEvent{Type: "proposal", Payload: proposalToAPI(*outcome.Proposal)})
	default:
		events = append(events, voiceEvent{Type: "reply", Payload: map[string]string{"text": outcome.Reply}})
	}
	writeVoiceEvents(w, events)
}

// voiceEvent is one SSE frame of the voice answer.
type voiceEvent struct {
	Type    string
	Payload any
}

// writeVoiceEvents answers with a text/event-stream of named events.
func writeVoiceEvents(w http.ResponseWriter, events []voiceEvent) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	for _, e := range events {
		raw, err := json.Marshal(e.Payload)
		if err != nil {
			continue
		}
		_, _ = w.Write([]byte("event: " + e.Type + "\n"))
		_, _ = w.Write([]byte("data: " + string(raw) + "\n\n"))
		flush(w)
	}
}
