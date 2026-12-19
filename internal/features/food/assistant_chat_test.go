package food_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// TestAssistantChatTurnFrontendToolAndThread: the model calls the frontend
// tool `present`, the server acknowledges it (no server tool runs) and emits
// its arguments and result; the same thread id continues the conversation.
func TestAssistantChatTurnFrontendToolAndThread(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		toolDelta("call_p", "present", `{"_type":"Card","title":"Привет"}`),
		{{Content: "Показала."}},
		{{Content: "Ещё раз."}},
	}}
	f := dialogFixture(t, chat)
	ctx := context.Background()
	present := agent.Tool{Name: "present", Description: "show UI", Parameters: json.RawMessage(`{"type":"object"}`)}
	var events []food.VoiceDialogEvent
	emit := func(e food.VoiceDialogEvent) { events = append(events, e) }

	in := food.AssistantChatInput{
		ThreadID: "thread-abc12345", Screen: "home", WorkspaceID: f.space, Week: f.monday,
		Text: "покажи карточку", ClientTools: []agent.Tool{present},
	}
	if err := f.food.AssistantChatTurn(ctx, f.owner, in, emit); err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	var end, result *food.VoiceDialogEvent
	for i := range events {
		switch events[i].Type {
		case food.EventToolCallEnd:
			end = &events[i]
		case food.EventToolCallResult:
			result = &events[i]
		}
	}
	if end == nil || !strings.Contains(end.ToolArgs, `"Card"`) {
		t.Fatalf("TOOL_CALL_END = %+v, want the present arguments", end)
	}
	if result == nil || result.ToolCallID != "call_p" || !strings.Contains(result.Result, `"ok":true`) {
		t.Fatalf("TOOL_CALL_RESULT = %+v, want an acknowledgement", result)
	}
	offered := map[string]bool{}
	for _, tool := range chat.request(0).Tools {
		offered[tool.Name] = true
	}
	if !offered["present"] {
		t.Errorf("model tools = %v, want the frontend tool present", offered)
	}

	// Same thread id: history is kept.
	in.Text = "ещё раз"
	calls := chat.requestCount()
	if err := f.food.AssistantChatTurn(ctx, f.owner, in, emit); err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	var contents []string
	for _, m := range chat.request(calls).Messages {
		contents = append(contents, m.Role+":"+m.Content)
	}
	if !strings.Contains(strings.Join(contents, "|"), "user:покажи карточку") {
		t.Errorf("turn 2 history = %v, want turn 1 carried over", contents)
	}

	// Another user cannot take over the thread.
	other := food.AssistantChatInput{ThreadID: in.ThreadID, Screen: "home", WorkspaceID: f.space, Week: f.monday, Text: "привет"}
	if err := f.food.AssistantChatTurn(ctx, "someone-else", other, emit); err == nil {
		t.Error("a foreign user ran a turn in someone else's thread")
	}
	// A bad thread id is refused.
	in.ThreadID = "x"
	if err := f.food.AssistantChatTurn(ctx, f.owner, in, emit); err == nil {
		t.Error("a malformed thread id was accepted")
	}
}
