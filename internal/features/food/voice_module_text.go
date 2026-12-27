package food

// Text fence protocol of the cross-module assistant screens: the gateway may
// ignore OpenAI function tools, so reminders/craft/profile tools are called
// with fenced ```tool blocks executed by the server through voiceModules.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

const textModuleToolErrorNote = "Не получилось выполнить действие: ассистент прислал вызов инструмента в непонятном виде. Ничего не изменено — попробуйте ещё раз."

// textModuleEmptyRetryNote is the ephemeral follow-up sent once when the
// module model ends a turn with reasoning only (no text or tool call).
const textModuleEmptyRetryNote = "Твой предыдущий ответ пришёл пустым. Ответь пользователю коротко по-русски текстом; если нужно действие или данные, вызови инструмент блоком ```tool."

type textToolCall struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func parseTextToolCall(payload string) (textToolCall, error) {
	raw := strings.TrimSpace(payload)
	if raw == "" {
		return textToolCall{}, errors.New("пустой блок tool")
	}
	var out textToolCall
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return textToolCall{}, fmt.Errorf("блок tool не читается: %w", err)
	}
	if dec.More() {
		return textToolCall{}, errors.New("блок tool не читается: лишние данные после JSON")
	}
	out.Name = strings.TrimSpace(out.Name)
	if out.Name == "" {
		return textToolCall{}, errors.New("в блоке tool нет name")
	}
	if len(out.Arguments) == 0 {
		out.Arguments = json.RawMessage(`{}`)
	}
	if !json.Valid(out.Arguments) {
		return textToolCall{}, errors.New("arguments в блоке tool — не JSON")
	}
	return out, nil
}

// nativeModuleToolBlocks converts structured OpenAI tool calls emitted
// despite the text protocol into the same ```tool blocks the loop executes.
func nativeModuleToolBlocks(calls []voiceRoundToolCall) []textBlock {
	var out []textBlock
	for _, tc := range calls {
		args := tc.Arguments
		if len(bytes.TrimSpace(args)) == 0 || !json.Valid(args) {
			args = json.RawMessage(`{}`)
		}
		raw, err := json.Marshal(textToolCall{Name: tc.Name, Arguments: args})
		if err != nil {
			raw, _ = json.Marshal(map[string]any{"name": tc.Name, "arguments": map[string]any{}})
		}
		out = append(out, textBlock{Kind: textBlockTool, Payload: string(raw)})
	}
	return out
}

func (s *Service) runModuleTextDialogTurn(ctx context.Context, conv *voiceConversation, userText, runID string, emit func(VoiceDialogEvent)) error {
	finish := func() error {
		emit(VoiceDialogEvent{Type: EventRunFinished, ThreadID: conv.id, RunID: runID})
		conv.touch(s.now())
		return nil
	}
	emitNote := func(ans *textAnswer, note string) {
		text := ans.visible
		if strings.TrimSpace(text) != "" {
			if !strings.HasSuffix(text, "\n") {
				note = "\n\n" + note
			}
			text += note
		} else {
			text = note
			if !ans.textStarted {
				emit(VoiceDialogEvent{Type: EventTextStart, MessageID: ans.messageID, RunID: runID})
				ans.textStarted = true
			}
		}
		ans.visible = text
		emit(VoiceDialogEvent{Type: EventTextContent, MessageID: ans.messageID, Delta: note, RunID: runID})
	}
	endText := func(ans *textAnswer) {
		if ans.textStarted {
			emit(VoiceDialogEvent{Type: EventTextEnd, MessageID: ans.messageID, RunID: runID})
		}
	}

	var extra []agent.Message
	var reads readGuard
	toolRounds := 0
	emptyRetries := 0
	for {
		if ctx.Err() != nil {
			emitRunError(emit, ctx.Err())
			return ctx.Err()
		}
		messages := conv.textHistory(nil)
		messages = append(messages, extra...)
		ans, err := s.collectTextDialogAnswer(ctx, messages, runID, emit)
		if err != nil {
			if ans != nil {
				endTextSoft(ans, emit)
			}
			if ctx.Err() != nil {
				emitRunError(emit, ctx.Err())
				return ctx.Err()
			}
			emitRunError(emit, err)
			return err
		}
		var toolBlocks []textBlock
		badBlock := false
		for _, b := range ans.blocks {
			if b.Kind == textBlockTool {
				toolBlocks = append(toolBlocks, b)
			} else {
				badBlock = true
			}
		}
		toolBlocks = append(toolBlocks, nativeModuleToolBlocks(ans.toolCalls)...)
		empty := strings.TrimSpace(ans.visible) == "" && len(ans.blocks) == 0 && len(ans.toolCalls) == 0 && !ans.unterminated()
		if empty {
			if emptyRetries == 0 {
				emptyRetries++
				extra = append(extra, agent.Message{Role: "user", Content: textModuleEmptyRetryNote})
				continue
			}
			endText(ans)
			err := voiceErr(VoiceAgentDis)
			emitRunError(emit, err)
			return err
		}
		if ans.unterminated() || badBlock {
			emitNote(ans, textModuleToolErrorNote)
			endText(ans)
			conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
			return finish()
		}
		if len(toolBlocks) > 0 {
			if toolRounds >= TextToolMaxRounds {
				emitNote(ans, textModuleToolErrorNote)
				endText(ans)
				conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
				return finish()
			}
			endText(ans)
			conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
			result := s.executeModuleToolBlocks(ctx, conv, userText, toolBlocks, &reads, runID, emit)
			extra = append(extra, agent.Message{Role: "user", Content: result})
			toolRounds++
			continue
		}
		endText(ans)
		conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
		return finish()
	}
}

func (s *Service) executeModuleToolBlocks(ctx context.Context, conv *voiceConversation, userText string, blocks []textBlock, reads *readGuard, runID string, emit func(VoiceDialogEvent)) string {
	call := &voiceToolCall{
		svc: s, conv: conv, userText: userText,
		screen: conv.screen, week: conv.week,
		userID: conv.userID, workspace: conv.workspace,
	}
	allowed := make(map[string]bool, len(conv.tools))
	for _, tool := range conv.tools {
		allowed[tool.Name] = true
	}
	var parts []string
	executed := blocks
	if len(executed) > textToolMaxBlocksPerAnswer {
		parts = append(parts, fmt.Sprintf("[tool] Блоков больше %d — выполнила только первые.", textToolMaxBlocksPerAnswer))
		executed = executed[:textToolMaxBlocksPerAnswer]
	}
	for _, b := range executed {
		if ctx.Err() != nil {
			break
		}
		tc, err := parseTextToolCall(b.Payload)
		if err != nil {
			parts = append(parts, "[tool] "+compactVoiceResult(map[string]any{"error": err.Error()}))
			continue
		}
		if !allowed[tc.Name] {
			parts = append(parts, fmt.Sprintf("[%s] %s", tc.Name, compactVoiceResult(map[string]any{"error": "инструмент недоступен в этом разделе"})))
			continue
		}
		readOnly := s.readOnlyTool(ctx, conv, tc.Name)
		if readOnly && reads.repeated(tc.Name, tc.Arguments) {
			parts = append(parts, fmt.Sprintf("[%s] %s", tc.Name, repeatedReadNote))
			continue
		}
		id := uuid.NewString()
		emit(VoiceDialogEvent{Type: EventToolCallStart, ToolCallID: id, ToolName: tc.Name, RunID: runID})
		result, _, runErr := s.runVoiceTool(ctx, call, tc.Name, tc.Arguments)
		emit(VoiceDialogEvent{Type: EventToolCallEnd, ToolCallID: id, ToolName: tc.Name, RunID: runID})
		reads.ran(readOnly, tc.Name, tc.Arguments, result, runErr)
		if runErr != nil {
			result = compactVoiceResult(map[string]any{"error": runErr.Error()})
		}
		result = cutToolResult(result)
		parts = append(parts, fmt.Sprintf("[%s] %s", tc.Name, result))
	}
	joined := strings.Join(parts, "\n")
	if len([]rune(joined)) > textToolResultMaxRunes {
		joined = truncRunes(joined, textToolResultMaxRunes) + "\n[результат обрезан]"
	}
	return "Результаты инструментов из блоков tool (пользователь их не видит; бери данные и id только отсюда и из контекста, ничего не выдумывай):\n" +
		joined +
		"\nТеперь ответь пользователю по-русски или вызови следующий инструмент блоком ```tool.]"
}
