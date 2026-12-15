package agent_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// TestStreamCompleteToolsAndDeltas pins the streaming request shape the
// voice dialog relies on: `stream:true`, the OpenAI tools payload, the
// conversation history (assistant tool calls + tool results), and the
// typed deltas (reasoning_content, content, tool fragments with ids).
func TestStreamCompleteToolsAndDeltas(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		for _, line := range []string{
			`data: {"choices":[{"delta":{"reasoning_content":"думаю"}}]}`,
			`data: {"choices":[{"delta":{"content":"Привет"}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"food_pantry_list","arguments":"{"}}]}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"}"}}]}}]}`,
			`data: [DONE]`,
		} {
			_, _ = w.Write([]byte(line + "\n\n"))
			flusher.Flush()
		}
	}))
	defer srv.Close()

	chat := agent.NewChat(agent.Config{BaseURL: srv.URL, Model: "m", APIKey: "secret"})
	deltas, err := chat.StreamComplete(context.Background(), agent.ChatRequest{
		Messages: []agent.Message{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: "что дома?"},
			{Role: "assistant", ToolCalls: []agent.MessageToolCall{
				{ID: "call_0", Type: "function", Function: agent.MessageToolFunction{Name: "food_pantry_list", Arguments: "{}"}},
			}},
			{Role: "tool", ToolCallID: "call_0", Content: `{"items":[]}`},
		},
		Tools: []agent.Tool{{Name: "food_pantry_list", Description: "rows", Parameters: json.RawMessage(`{"type":"object"}`)}},
	})
	if err != nil {
		t.Fatalf("StreamComplete: %v", err)
	}
	var got []agent.StreamDelta
	for d := range deltas {
		got = append(got, d)
	}
	if len(got) != 4 {
		t.Fatalf("deltas = %+v, want 4", got)
	}
	if got[0].Reasoning != "думаю" || got[1].Content != "Привет" {
		t.Errorf("deltas = %+v, want reasoning then content", got)
	}
	if got[2].ToolID != "call_1" || got[2].ToolName != "food_pantry_list" || got[2].ToolArgsDelta != "{" || got[3].ToolArgsDelta != "}" {
		t.Errorf("tool deltas = %+v, want id/name/args fragments", got[2:])
	}
	if gotBody["stream"] != true {
		t.Errorf("stream = %v, want true", gotBody["stream"])
	}
	tools, _ := gotBody["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %v, want one tool", gotBody["tools"])
	}
	fn, _ := tools[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "food_pantry_list" {
		t.Errorf("tool name = %v", fn["name"])
	}
	msgs, _ := gotBody["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("messages = %v, want the full history", gotBody["messages"])
	}
	toolMsg, _ := msgs[3].(map[string]any)
	if toolMsg["role"] != "tool" || toolMsg["tool_call_id"] != "call_0" {
		t.Errorf("tool message = %v, want role tool with tool_call_id", toolMsg)
	}
}
