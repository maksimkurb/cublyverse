package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// voiceErrorStage maps a voice error code to the pipeline stage that
// failed, so the client can say what died: recognition, the agent
// (including invalid agent answers) or the request gates.
func voiceErrorStage(code string) string {
	switch code {
	case food.VoiceSTTFailed, food.VoiceTooLong:
		return "transcribe"
	case food.VoiceAgentFail, food.VoiceAgentDis:
		return "agent"
	default:
		return "validation"
	}
}

// voiceStreamOverallTimeout bounds one whole streaming voice request
// (audio in + agent answer) independently of the per-call STT idle and
// agent timeouts inside it. 900 s (15 min) is a hard safety bound, not a
// speaking limit: streaming voice v2 has no duration cap — requests end by
// the client (2 s pause auto-stop or the stop button), and this only stops
// a stuck stream. The matching audio cap is food.VoiceStreamMaxAudioBytes.
const voiceStreamOverallTimeout = 900 * time.Second

// foodVoiceStream serves POST /workspaces/{id}/food/voice/stream: raw
// PCM16LE mono 16 kHz frames in (Content-Type audio/L16; rate=16000;
// channels=1), application/x-ndjson events out (partial, transcript,
// reply_delta, done {outcome}, error {code}). Registered on apiMux like
// foodVoice and excluded from the strict codegen.
//
// The audio pump runs concurrently with the service: partials flow back
// while the client is still talking. Exceeding the audio cap cancels the
// service context with food.ErrVoiceTooLong. Validation failures that
// happen before the first event (foreign space, bad context) answer with
// the usual HTTP statuses; everything after commits to the NDJSON stream.
func (h *handlers) foodVoiceStream(w http.ResponseWriter, r *http.Request) {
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
	q := r.URL.Query()
	in := food.VoiceStreamInput{
		Screen: q.Get("screen"), Week: q.Get("week"), RecipeID: q.Get("recipe_id"),
	}
	if raw := q.Get("step"); raw != "" {
		step, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, codeBadRequest, "Некорректный шаг")
			return
		}
		in.Step = &step
	}

	// Full duplex is required for live partials: without it the HTTP
	// server drains the unread request body before writing response
	// headers, so the first partial could never reach a client that is
	// still uploading (deadlock until the upload ends).
	_ = http.NewResponseController(w).EnableFullDuplex()

	parent, cancelCause := context.WithCancelCause(r.Context())
	defer cancelCause(context.Canceled)
	ctx, stop := context.WithTimeoutCause(parent, voiceStreamOverallTimeout, context.DeadlineExceeded)
	defer stop()

	frames := make(chan []byte, 4)
	go func() {
		defer close(frames)
		buf := make([]byte, 32<<10)
		total := 0
		for {
			n, err := r.Body.Read(buf)
			if n > 0 {
				total += n
				if total > food.VoiceStreamMaxAudioBytes {
					cancelCause(food.ErrVoiceTooLong)
					return
				}
				frame := append([]byte(nil), buf[:n]...)
				select {
				case frames <- frame:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	in.Frames = frames

	events := make(chan food.VoiceStreamEvent, 16)
	type result struct {
		outcome food.VoiceOutcome
		err     error
	}
	results := make(chan result, 1)
	go func() {
		outcome, err := h.deps.Food.VoiceStream(ctx, principal, workspaceID, in, func(ev food.VoiceStreamEvent) {
			select {
			case events <- ev:
			case <-ctx.Done():
			}
		})
		results <- result{outcome: outcome, err: err}
	}()

	committed := false
	commit := func() {
		if committed {
			return
		}
		committed = true
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
	}
	writeLine := func(v any) {
		raw, err := json.Marshal(v)
		if err != nil {
			return
		}
		_, _ = w.Write(append(raw, '\n'))
		flush(w)
	}

	writeEvent := func(ev food.VoiceStreamEvent) {
		commit()
		if ev.Kind == "tool" {
			writeLine(map[string]string{"type": "tool", "name": ev.Name, "args": ev.Text})
		} else {
			writeLine(map[string]string{"type": ev.Kind, "text": ev.Text})
		}
	}

	for {
		select {
		case ev := <-events:
			writeEvent(ev)
		case res := <-results:
			// Every event was queued before the result, and select picks a ready
			// case at random: write what is still queued first.
			for len(events) > 0 {
				writeEvent(<-events)
			}
			if res.err != nil {
				var verr *food.VoiceError
				var invalid *food.ValidationError
				switch {
				case !committed && errors.Is(res.err, workspace.ErrNotFound):
					writeError(w, http.StatusNotFound, codeNotFound, msgWorkspaceNotFound)
					return
				case !committed && errors.As(res.err, &invalid):
					writeError(w, http.StatusBadRequest, codeBadRequest, invalid.Message)
					return
				case errors.As(res.err, &verr):
					commit()
					writeLine(map[string]string{"type": "error", "stage": voiceErrorStage(verr.Code), "code": verr.Code})
					return
				default:
					if !committed {
						writeError(w, http.StatusInternalServerError, codeInternal, "Внутренняя ошибка сервера")
						return
					}
					writeLine(map[string]string{"type": "error", "stage": "agent", "code": food.VoiceAgentFail})
					return
				}
			}
			commit()
			outcome := map[string]any{"transcript": res.outcome.Transcript, "reply": res.outcome.Reply}
			if res.outcome.Proposal != nil {
				outcome["proposal"] = proposalToAPI(*res.outcome.Proposal)
			}
			writeLine(map[string]any{"type": "done", "outcome": outcome})
			return
		case <-r.Context().Done():
			cancelCause(r.Context().Err())
			return
		}
	}
}
