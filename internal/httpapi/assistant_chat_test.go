package httpapi

import (
	"bufio"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
)

func TestAguiStreamMapsServiceEvents(t *testing.T) {
	rec := httptest.NewRecorder()
	s := &aguiStream{w: rec, runID: "run-1", threadID: "thread-1"}
	for _, ev := range []food.VoiceDialogEvent{
		{Type: food.EventRunStarted},
		{Type: food.EventCustom, Name: food.CustomTranscriptFinal, Value: map[string]string{"text": "привет"}},
		{Type: food.EventCustom, Name: food.CustomReasoning, Value: map[string]string{"delta": "думаю"}},
		{Type: food.EventToolCallStart, ToolCallID: "c1", ToolName: "present"},
		{Type: food.EventToolCallStart, ToolCallID: "c1", ToolName: "present"},
		{Type: food.EventCustom, Name: food.CustomReasoning, Value: map[string]string{"delta": "No reasoning available."}},
		{Type: food.EventToolCallEnd, ToolCallID: "c1", ToolArgs: `{"_type":"Card"}`},
		{Type: food.EventToolCallResult, ToolCallID: "c1", Result: `{"ok":true}`},
		{Type: food.EventTextStart, MessageID: "m1"},
		{Type: food.EventTextContent, MessageID: "m1", Delta: "Готово"},
		{Type: food.EventTextEnd, MessageID: "m1"},
		{Type: food.EventRunFinished},
	} {
		s.emit(ev)
	}
	var types []string
	var started, text map[string]any
	sc := bufio.NewScanner(rec.Body)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
			t.Fatalf("bad event %q: %v", line, err)
		}
		types = append(types, ev["type"].(string))
		switch ev["type"] {
		case "RUN_STARTED":
			started = ev
		case "TEXT_MESSAGE_START":
			text = ev
		}
	}
	want := "RUN_STARTED,REASONING_START,REASONING_MESSAGE_START,REASONING_MESSAGE_CONTENT," +
		"REASONING_MESSAGE_END,REASONING_END,TOOL_CALL_START,TOOL_CALL_ARGS,TOOL_CALL_END,TOOL_CALL_RESULT," +
		"TEXT_MESSAGE_START,TEXT_MESSAGE_CONTENT,TEXT_MESSAGE_END,RUN_FINISHED"
	if got := strings.Join(types, ","); got != want {
		t.Fatalf("events =\n%s\nwant\n%s", got, want)
	}
	if started["threadId"] != "thread-1" || started["runId"] != "run-1" {
		t.Errorf("RUN_STARTED = %v, want the client's thread and run ids", started)
	}
	if text["role"] != "assistant" {
		t.Errorf("TEXT_MESSAGE_START = %v, want role assistant", text)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("content type = %q", ct)
	}
}

func TestAguiStreamProposalBecomesToolCall(t *testing.T) {
	rec := httptest.NewRecorder()
	s := &aguiStream{w: rec, runID: "r", threadID: "t"}
	s.emit(food.VoiceDialogEvent{Type: food.EventCustom, Name: food.CustomProposal, Value: food.Proposal{ID: "p1", Explanation: "Добавлю молоко"}})
	body := rec.Body.String()
	for _, want := range []string{`"toolCallName":"food_proposal"`, "TOOL_CALL_ARGS", "TOOL_CALL_END", "TOOL_CALL_RESULT", "Добавлю молоко"} {
		if !strings.Contains(body, want) {
			t.Errorf("stream lacks %q:\n%s", want, body)
		}
	}
}

func TestAguiMessageText(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`"привет"`, "привет"},
		{`[{"type":"text","text":"а"},{"type":"binary"},{"type":"text","text":"б"}]`, "аб"},
		{`null`, ""},
	} {
		if got := aguiMessageText(json.RawMessage(c.in)); got != c.want {
			t.Errorf("aguiMessageText(%s) = %q, want %q", c.in, got, c.want)
		}
	}
}
