package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// assistantChatMaxBody bounds one AG-UI run request.
const assistantChatMaxBody = 1 << 20

// assistantChatTimeout bounds one whole chat turn (several model rounds).
const assistantChatTimeout = 5 * time.Minute

// aguiRunInput is the subset of the AG-UI RunAgentInput the assistant reads.
type aguiRunInput struct {
	ThreadID string `json:"threadId"`
	RunID    string `json:"runId"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Tools []struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"tools"`
	ForwardedProps struct {
		Screen      string `json:"screen"`
		WorkspaceID string `json:"workspace_id"`
		Week        string `json:"week"`
		Timezone    string `json:"timezone"`
	} `json:"forwardedProps"`
}

// aguiMessageText returns the plain text of an AG-UI message content, which
// is a string or a list of typed parts.
func aguiMessageText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return strings.TrimSpace(text)
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var sb strings.Builder
	for _, p := range parts {
		if p.Type == "text" {
			sb.WriteString(p.Text)
		}
	}
	return strings.TrimSpace(sb.String())
}

// assistantChat serves POST /assistant/chat: an AG-UI run of the shared
// assistant. The request is a RunAgentInput; the answer is the AG-UI event
// stream as text/event-stream. Registered on apiMux and excluded from the
// strict codegen like the other streaming operations.
func (h *handlers) assistantChat(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.principalID(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, codeUnauthorized, msgLoginRequired)
		return
	}
	if h.deps.Food == nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "Внутренняя ошибка сервера")
		return
	}
	var req aguiRunInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, assistantChatMaxBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Некорректный запрос.")
		return
	}
	in := food.AssistantChatInput{
		ThreadID: req.ThreadID, Screen: req.ForwardedProps.Screen,
		WorkspaceID: req.ForwardedProps.WorkspaceID, Week: req.ForwardedProps.Week,
		Timezone: req.ForwardedProps.Timezone,
	}
	last := -1
	for i, m := range req.Messages {
		if m.Role == "user" {
			last = i
		}
	}
	if last < 0 || aguiMessageText(req.Messages[last].Content) == "" {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Нет текста просьбы.")
		return
	}
	in.Text = aguiMessageText(req.Messages[last].Content)
	for _, m := range req.Messages[:last] {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		if text := aguiMessageText(m.Content); text != "" {
			in.History = append(in.History, agent.Message{Role: m.Role, Content: text})
		}
	}
	for _, t := range req.Tools {
		in.ClientTools = append(in.ClientTools, agent.Tool{Name: t.Name, Description: t.Description, Parameters: t.Parameters})
	}

	ctx, cancel := context.WithTimeout(r.Context(), assistantChatTimeout)
	defer cancel()
	sw := &aguiStream{w: w, runID: req.RunID, threadID: req.ThreadID}
	err := h.deps.Food.AssistantChatTurn(ctx, principal, in, sw.emit)
	if err == nil || sw.committed {
		if err != nil && !sw.terminal && r.Context().Err() == nil {
			code, message := voiceInternalError(err)
			sw.event(map[string]any{"type": food.EventRunError, "code": code, "message": message})
		}
		return
	}
	var invalid *food.ValidationError
	switch {
	case errors.Is(err, workspace.ErrNotFound):
		writeError(w, http.StatusNotFound, codeNotFound, msgWorkspaceNotFound)
	case errors.As(err, &invalid):
		writeError(w, http.StatusBadRequest, codeBadRequest, invalid.Message)
	default:
		code, message := voiceInternalError(err)
		sw.event(map[string]any{"type": food.EventRunStarted, "threadId": req.ThreadID, "runId": req.RunID})
		sw.event(map[string]any{"type": food.EventRunError, "code": code, "message": message})
	}
}

// aguiStream writes service events as AG-UI server-sent events. The service
// events are an AG-UI subset; this adds what a standard client needs: message
// roles, tool arguments and results, and REASONING_* instead of the voice
// CUSTOM delta.
type aguiStream struct {
	w         http.ResponseWriter
	runID     string
	threadID  string
	committed bool
	terminal  bool
	reasoning string // id of the open reasoning message, "" when none
}

func (s *aguiStream) event(v map[string]any) {
	if !s.committed {
		s.committed = true
		s.w.Header().Set("Content-Type", "text/event-stream")
		s.w.Header().Set("Cache-Control", "no-store")
		s.w.Header().Set("X-Accel-Buffering", "no")
		s.w.WriteHeader(http.StatusOK)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(s.w, "data: %s\n\n", raw)
	flush(s.w)
}

func (s *aguiStream) closeReasoning() {
	if s.reasoning == "" {
		return
	}
	s.event(map[string]any{"type": "REASONING_MESSAGE_END", "messageId": s.reasoning})
	s.event(map[string]any{"type": "REASONING_END", "messageId": s.reasoning})
	s.reasoning = ""
}

func (s *aguiStream) emit(ev food.VoiceDialogEvent) {
	switch ev.Type {
	case food.EventRunStarted:
		s.event(map[string]any{"type": ev.Type, "threadId": s.threadID, "runId": s.runID})
	case food.EventRunFinished:
		s.closeReasoning()
		s.terminal = true
		s.event(map[string]any{"type": ev.Type, "threadId": s.threadID, "runId": s.runID})
	case food.EventRunError:
		s.closeReasoning()
		s.terminal = true
		out := map[string]any{"type": ev.Type, "message": ev.Message}
		if ev.Code != "" {
			out["code"] = ev.Code
		}
		s.event(out)
	case food.EventTextStart:
		s.closeReasoning()
		s.event(map[string]any{"type": ev.Type, "messageId": ev.MessageID, "role": "assistant"})
	case food.EventTextContent:
		s.event(map[string]any{"type": ev.Type, "messageId": ev.MessageID, "delta": ev.Delta})
	case food.EventTextEnd:
		s.event(map[string]any{"type": ev.Type, "messageId": ev.MessageID})
	case food.EventToolCallStart:
		s.closeReasoning()
		s.event(map[string]any{"type": ev.Type, "toolCallId": ev.ToolCallID, "toolCallName": ev.ToolName})
	case food.EventToolCallEnd:
		if ev.ToolArgs != "" {
			s.event(map[string]any{"type": "TOOL_CALL_ARGS", "toolCallId": ev.ToolCallID, "delta": ev.ToolArgs})
		}
		s.event(map[string]any{"type": ev.Type, "toolCallId": ev.ToolCallID})
	case food.EventToolCallResult:
		s.event(map[string]any{
			"type": ev.Type, "messageId": uuid.NewString(), "toolCallId": ev.ToolCallID,
			"content": ev.Result, "role": "tool",
		})
	case food.EventCustom:
		s.custom(ev)
	}
}

func (s *aguiStream) custom(ev food.VoiceDialogEvent) {
	switch ev.Name {
	case food.CustomReasoning:
		value, _ := ev.Value.(map[string]string)
		if value["delta"] == "" {
			return
		}
		if s.reasoning == "" {
			s.reasoning = uuid.NewString()
			s.event(map[string]any{"type": "REASONING_START", "messageId": s.reasoning})
			s.event(map[string]any{"type": "REASONING_MESSAGE_START", "messageId": s.reasoning, "role": "reasoning"})
		}
		s.event(map[string]any{"type": "REASONING_MESSAGE_CONTENT", "messageId": s.reasoning, "delta": value["delta"]})
	case food.CustomTranscriptFinal, food.CustomTranscriptPartial:
		// The typed text is already in the thread.
	default:
		s.event(map[string]any{"type": food.EventCustom, "name": ev.Name, "value": voiceCustomValue(ev)})
	}
}
