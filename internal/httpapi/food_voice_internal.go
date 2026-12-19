package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Internal voice dialog bridge used by the LiveKit worker. The browser never
// calls these routes: it speaks the LiveKit data protocol, and the worker
// (authenticated with the per-dialog token minted into the LiveKit dispatch
// metadata) runs turns and proposal resolution server-side.

const voiceInternalMaxBodyBytes = 128 << 10

type voiceInternalTurnRequest struct {
	Text string `json:"text"`
}

type voiceInternalResolveRequest struct {
	ProposalID string                `json:"proposal_id"`
	Action     string                `json:"action"`
	Ops        []food.ProposalOp     `json:"ops"`
	Memories   []food.ProposalMemory `json:"memories"`
}

func (h *handlers) voiceInternalSession(w http.ResponseWriter, r *http.Request) (food.VoiceDialogSession, bool) {
	if h.deps.Food == nil {
		writeInternalJSON(w, http.StatusInternalServerError, map[string]any{"code": "internal", "message": "Внутренняя ошибка сервера"})
		return food.VoiceDialogSession{}, false
	}
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	token := ""
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		token = strings.TrimSpace(auth[len("Bearer "):])
	}
	sess, ok := h.deps.Food.VoiceDialogByToken(token)
	if !ok {
		writeInternalJSON(w, http.StatusUnauthorized, map[string]any{"code": "unauthorized", "message": "Голосовая сессия не найдена или истекла."})
		return food.VoiceDialogSession{}, false
	}
	return sess, true
}

func writeInternalJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// foodVoiceInternalTurn streams one dialog turn as NDJSON AG-UI events.
func (h *handlers) foodVoiceInternalTurn(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.voiceInternalSession(w, r)
	if !ok {
		return
	}
	var req voiceInternalTurnRequest
	body := http.MaxBytesReader(w, r.Body, voiceInternalMaxBodyBytes)
	if err := json.NewDecoder(body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeInternalJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid", "message": "Некорректный запрос."})
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		writeInternalJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid", "message": "Нет текста просьбы."})
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	terminal := false
	emit := func(ev food.VoiceDialogEvent) {
		if ev.Type == food.EventRunFinished || ev.Type == food.EventRunError {
			terminal = true
		}
		if err := enc.Encode(voiceDialogEventToWire(ev)); err != nil {
			return
		}
		_ = rc.Flush()
	}
	err := h.deps.Food.VoiceDialogText(r.Context(), sess.UserID, sess.ID, req.Text, emit)
	if err != nil && !terminal && r.Context().Err() == nil {
		code, message := voiceInternalError(err)
		_ = enc.Encode(map[string]any{"type": food.EventRunError, "code": code, "message": message})
		_ = rc.Flush()
	}
}

func (h *handlers) foodVoiceInternalResolve(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.voiceInternalSession(w, r)
	if !ok {
		return
	}
	var req voiceInternalResolveRequest
	body := http.MaxBytesReader(w, r.Body, voiceInternalMaxBodyBytes)
	if err := json.NewDecoder(body).Decode(&req); err != nil {
		writeInternalJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid", "message": "Некорректный запрос."})
		return
	}
	if strings.TrimSpace(req.ProposalID) == "" {
		writeInternalJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid", "message": "Не указано предложение."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	var (
		proposal food.Proposal
		err      error
	)
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "", "accept":
		proposal, err = h.deps.Food.ResolveVoiceProposal(ctx, sess.UserID, sess.WorkspaceID, req.ProposalID, req.Ops, req.Memories)
	case "reject":
		proposal, err = h.deps.Food.RejectProposal(ctx, sess.UserID, sess.WorkspaceID, req.ProposalID)
	default:
		writeInternalJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid", "message": "Неизвестное действие с предложением."})
		return
	}
	if err != nil {
		status, code, message := voiceInternalProposalError(err)
		writeInternalJSON(w, status, map[string]any{"code": code, "message": message})
		return
	}
	h.deps.Food.NoteVoiceProposalResolution(sess.UserID, sess.ID, req.ProposalID, proposal.Status)
	writeInternalJSON(w, http.StatusOK, map[string]any{
		"proposal_id": req.ProposalID,
		"status":      proposal.Status,
	})
}

func (h *handlers) foodVoiceInternalClose(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.voiceInternalSession(w, r)
	if !ok {
		return
	}
	h.deps.Food.CloseVoiceDialog(sess.UserID, sess.ID)
	w.WriteHeader(http.StatusNoContent)
}

func voiceInternalError(err error) (string, string) {
	var verr *food.VoiceError
	if errors.As(err, &verr) {
		return verr.Code, voiceInternalErrorText(verr.Code)
	}
	var invalid *food.ValidationError
	if errors.As(err, &invalid) {
		return "invalid", invalid.Message
	}
	if errors.Is(err, workspace.ErrNotFound) {
		return "not_found", "Голосовая сессия не найдена."
	}
	return "agent_failed", "Ассистент недоступен. Попробуйте позже."
}

func voiceInternalErrorText(code string) string {
	switch code {
	case food.VoiceDisabled:
		return "Голос не настроен на сервере."
	case food.VoiceSTTFailed:
		return "Не удалось распознать речь. Запишите заново или введите текст."
	case food.VoiceAgentFail:
		return "Ассистент недоступен. Попробуйте позже."
	case food.VoiceAgentDis:
		return "Ассистент ответил непонятно. Попробуйте переформулировать."
	case food.VoiceTooLong:
		return "Запись слишком длинная. Запишите короче."
	case food.VoiceRateLimit:
		return "Слишком много голосовых запросов. Подождите немного."
	default:
		return "Голос не сработал. Попробуйте ещё раз."
	}
}

func voiceInternalProposalError(err error) (int, string, string) {
	var verr *food.VoiceError
	if errors.As(err, &verr) {
		return http.StatusBadRequest, verr.Code, voiceInternalErrorText(verr.Code)
	}
	var invalid *food.ValidationError
	if errors.As(err, &invalid) {
		return http.StatusBadRequest, "invalid", invalid.Message
	}
	if errors.Is(err, workspace.ErrNotFound) {
		return http.StatusNotFound, "not_found", "Предложение не найдено."
	}
	return http.StatusInternalServerError, "internal", "Не удалось обработать предложение."
}

// voiceDialogEventToWire maps a service event to its AG-UI-subset JSON
// shape (field names follow the AG-UI spec); the LiveKit worker forwards
// these objects unchanged to the browser over a data channel.
func voiceDialogEventToWire(ev food.VoiceDialogEvent) map[string]any {
	out := map[string]any{"type": ev.Type}
	if ev.ThreadID != "" {
		out["threadId"] = ev.ThreadID
	}
	if ev.RunID != "" {
		out["runId"] = ev.RunID
	}
	if ev.MessageID != "" {
		out["messageId"] = ev.MessageID
	}
	switch ev.Type {
	case food.EventTextContent:
		out["delta"] = ev.Delta
	case food.EventToolCallStart:
		out["toolCallId"] = ev.ToolCallID
		out["toolCallName"] = ev.ToolName
	case food.EventToolCallEnd:
		out["toolCallId"] = ev.ToolCallID
	case food.EventCustom:
		out["name"] = ev.Name
		out["value"] = voiceCustomValue(ev)
	case food.EventRunError:
		out["message"] = ev.Message
		if ev.Code != "" {
			out["code"] = ev.Code
		}
	}
	return out
}

func voiceCustomValue(ev food.VoiceDialogEvent) any {
	if ev.Name == food.CustomProposal {
		if p, ok := ev.Value.(food.Proposal); ok {
			return proposalToAPI(p)
		}
	}
	return ev.Value
}
