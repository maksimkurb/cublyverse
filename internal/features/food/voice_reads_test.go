package food_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// toolMessages returns the tool results of one recorded request, in order.
func toolMessages(r agent.ChatRequest) []string {
	var out []string
	for _, m := range r.Messages {
		if m.Role == "tool" {
			out = append(out, m.Content)
		}
	}
	return out
}

// clientResults returns the TOOL_CALL_RESULT payloads by call id.
func clientResults(events []food.VoiceDialogEvent) map[string]string {
	out := map[string]string{}
	for _, e := range events {
		if e.Type == food.EventToolCallResult {
			out[e.ToolCallID] = e.Result
		}
	}
	return out
}

func TestVoiceDialogRepeatedReadRunsOnce(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		toolDelta("c1", "food_pantry_list", `{"limit":50}`),
		toolDelta("c2", "food_pantry_list", `{ "limit" : 50 }`),
		toolDelta("c3", "food_pantry_list", `{"limit":50}`),
		{{Content: "Дома пусто."}},
		// The next turn reads afresh.
		toolDelta("c4", "food_pantry_list", `{"limit":50}`),
		{{Content: "По-прежнему пусто."}},
	}}
	f := dialogFixture(t, chat)
	id := openDialog(t, f, "home")
	ctx := context.Background()
	var events []food.VoiceDialogEvent
	emit := func(e food.VoiceDialogEvent) { events = append(events, e) }
	if err := f.food.VoiceDialogText(ctx, f.owner, id, "что дома?", emit); err != nil {
		t.Fatalf("turn: %v", err)
	}
	results := toolMessages(chat.request(3))
	if len(results) != 3 || !strings.Contains(results[0], `"items"`) {
		t.Fatalf("tool results = %v", results)
	}
	for _, repeat := range results[1:] {
		if !strings.Contains(repeat, `"repeated":true`) || strings.Contains(repeat, `"items"`) {
			t.Errorf("repeated read = %s, want the short note", repeat)
		}
	}
	got := clientResults(events)
	if len(got) != 3 || !strings.Contains(got["c1"], `"items"`) {
		t.Fatalf("client results = %v, want one per step", got)
	}
	for _, call := range []string{"c2", "c3"} {
		if got[call] != `{"repeated":true,"error":"repeated_call"}` {
			t.Errorf("client result %s = %s", call, got[call])
		}
	}
	if err := f.food.VoiceDialogText(ctx, f.owner, id, "а сейчас?", emit); err != nil {
		t.Fatalf("second turn: %v", err)
	}
	if last := clientResults(events)["c4"]; !strings.Contains(last, `"items"`) {
		t.Errorf("new turn read = %s, want a fresh result", last)
	}
}

func TestVoiceDialogWriteAllowsReadingAgain(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		toolDelta("c1", "food_pantry_list", `{}`),
		toolDelta("w1", "food_recipe_quick", `{"title":"Каша","ingredients":["овсянка"]}`),
		toolDelta("c2", "food_pantry_list", `{}`),
		toolDelta("w2", "food_recipe_quick", `{"title":"Каша","ingredients":["овсянка"]}`),
		{{Content: "Готово."}},
	}}
	f := dialogFixture(t, chat)
	id := openDialog(t, f, "home")
	var events []food.VoiceDialogEvent
	err := f.food.VoiceDialogText(context.Background(), f.owner, id, "запиши кашу", func(e food.VoiceDialogEvent) { events = append(events, e) })
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	got := clientResults(events)
	if !strings.Contains(got["c2"], `"items"`) {
		t.Errorf("read after a write = %s, want it executed", got["c2"])
	}
	// The same write twice is executed twice.
	for _, call := range []string{"w1", "w2"} {
		if !strings.Contains(got[call], `"recipe_id"`) {
			t.Errorf("write %s = %s, want it executed", call, got[call])
		}
	}
}

// A long list used to reach the model cut in the middle of the JSON, so it
// asked for it again.
func TestVoiceDialogLongReadReachesModelWhole(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		toolDelta("c1", "food_pantry_list", `{"limit":100}`),
		{{Content: "Много всего."}},
	}}
	f := dialogFixture(t, chat)
	ctx := context.Background()
	for i := range 80 {
		if _, err := f.food.AddPantryItem(ctx, f.owner, f.space, food.PantryInput{Name: fmt.Sprintf("Домашняя заготовка номер %d", i)}); err != nil {
			t.Fatalf("add pantry item: %v", err)
		}
	}
	id := openDialog(t, f, "home")
	if err := f.food.VoiceDialogText(ctx, f.owner, id, "что дома?", func(food.VoiceDialogEvent) {}); err != nil {
		t.Fatalf("turn: %v", err)
	}
	results := toolMessages(chat.request(1))
	var list struct {
		Items     []map[string]any `json:"items"`
		Total     int              `json:"total"`
		Truncated bool             `json:"truncated"`
	}
	if len(results) != 1 {
		t.Fatalf("tool results = %d", len(results))
	}
	if err := json.Unmarshal([]byte(results[0]), &list); err != nil {
		t.Fatalf("model got broken JSON: %v", err)
	}
	if len(list.Items) <= 20 || list.Total != 80 || !list.Truncated {
		t.Errorf("items = %d, total = %d, truncated = %v", len(list.Items), list.Total, list.Truncated)
	}
}

// readingVoiceModules tells reads from writes like the real module bridge.
type readingVoiceModules struct{ fakeVoiceModules }

func (f *readingVoiceModules) ReadOnlyTool(_ context.Context, name string) bool {
	return name == "todo_lists"
}

func TestVoiceDialogModuleRepeatedReads(t *testing.T) {
	read := "```tool\n{\"name\":\"todo_lists\",\"arguments\":{}}\n```"
	write := "```tool\n{\"name\":\"todo_add\",\"arguments\":{}}\n```"
	for _, tt := range []struct {
		protocol string
		rounds   [][]agent.StreamDelta
	}{
		{food.VoiceToolsOpenAI, [][]agent.StreamDelta{
			toolDelta("c1", "todo_lists", `{}`), toolDelta("c2", "todo_lists", `{}`),
			toolDelta("w1", "todo_add", `{}`), toolDelta("w2", "todo_add", `{}`),
			toolDelta("c3", "todo_lists", `{}`), {{Content: "Готово."}},
		}},
		{food.VoiceToolsText, [][]agent.StreamDelta{
			{{Content: read}}, {{Content: read}}, {{Content: write + "\n" + write + "\n" + read}}, {{Content: "Готово."}},
		}},
	} {
		t.Run(tt.protocol, func(t *testing.T) {
			chat := &dialogFakeChat{rounds: tt.rounds}
			modules := &readingVoiceModules{fakeVoiceModules{
				tools: []agent.Tool{
					{Name: "todo_lists", Parameters: json.RawMessage(`{"type":"object"}`)},
					{Name: "todo_add", Parameters: json.RawMessage(`{"type":"object"}`)},
				},
				result: `{"ok":true}`,
			}}
			f, space := moduleDialogFixture(t, chat, modules, tt.protocol)
			ctx := context.Background()
			id, err := f.food.OpenVoiceDialog(ctx, f.owner, space, food.VoiceScreenReminders, "", "", nil)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			var events []food.VoiceDialogEvent
			if err := f.food.VoiceDialogText(ctx, f.owner, id, "список дел", func(e food.VoiceDialogEvent) { events = append(events, e) }); err != nil {
				t.Fatalf("turn: %v", err)
			}
			var ran []string
			for _, c := range modules.calls {
				ran = append(ran, c.Name)
			}
			want := []string{"todo_lists", "todo_add", "todo_add", "todo_lists"}
			if !slices.Equal(ran, want) {
				t.Errorf("executed = %v, want %v", ran, want)
			}
			// Every step the client saw start also ended.
			open := 0
			for _, e := range events {
				switch e.Type {
				case food.EventToolCallStart:
					open++
				case food.EventToolCallEnd:
					open--
				}
			}
			if open != 0 {
				t.Errorf("unbalanced tool steps: %v", eventTypes(events))
			}
		})
	}
}

// The model reads for itself first and shows the same data afterwards: the
// tool runs once, and the chat still gets the data for the card.
func TestAssistantChatShowsAnEarlierRead(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		toolDelta("c1", "food_pantry_list", `{"show":false}`),
		toolDelta("c2", "food_pantry_list", `{"show":true}`),
		{{Content: "Вот что дома."}},
	}}
	f := dialogFixture(t, chat)
	var events []food.VoiceDialogEvent
	err := f.food.AssistantChatTurn(context.Background(), f.owner, food.AssistantChatInput{
		ThreadID: "thread-show-0001", Screen: "home", WorkspaceID: f.space, Week: f.monday,
		Text: "что дома?", ClientTools: []agent.Tool{{Name: food.PresentToolName}},
	}, func(e food.VoiceDialogEvent) { events = append(events, e) })
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	got := clientResults(events)
	if !strings.Contains(got["c1"], `"items"`) || got["c2"] != got["c1"] {
		t.Errorf("client results = %v, want the same data twice", got)
	}
	if results := toolMessages(chat.request(2)); len(results) != 2 || !strings.Contains(results[1], `"repeated":true`) {
		t.Errorf("model results = %v, want a note instead of a second run", results)
	}
	for _, tool := range chat.request(0).Tools {
		if tool.Name == "food_pantry_list" && !strings.Contains(string(tool.Parameters), `"show"`) {
			t.Error("the web chat does not offer the show argument")
		}
	}
}
