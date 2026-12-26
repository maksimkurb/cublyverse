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

// dialogHome is the pantry of the proposal fixture as «name qty» lines.
func dialogHome(t *testing.T, f *proposalFixture) []string {
	t.Helper()
	rows, err := f.food.ListPantry(context.Background(), f.owner, f.space)
	if err != nil {
		t.Fatalf("list pantry: %v", err)
	}
	out := []string{}
	for _, r := range rows {
		line := r.Name
		if r.Qty != nil {
			line += fmt.Sprintf(" %g", *r.Qty)
		}
		out = append(out, line)
	}
	slices.Sort(out)
	return out
}

func toolResults(events []food.VoiceDialogEvent) []string {
	var out []string
	for _, e := range events {
		if e.Type == food.EventToolCallResult {
			out = append(out, e.Result)
		}
	}
	return out
}

// The tool writes «Дома» at once: no proposal, the full result reaches the
// client, and an echoed call does not add twice.
func TestVoiceDialogPantryUpdateTool(t *testing.T) {
	args := `{"mode":"merge","items":[{"name":"бананы","qty":2,"unit":"pcs","change":"add"}]}`
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		toolDelta("call_1", "food_pantry_update", args),
		toolDelta("call_2", "food_pantry_update", args),
		{{Content: "Записала."}},
	}}
	f := dialogFixture(t, chat)
	convID := openDialog(t, f, "home")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	var events []food.VoiceDialogEvent
	if err := f.food.VoiceDialogText(context.Background(), f.owner, convID, "купили два банана", func(e food.VoiceDialogEvent) { events = append(events, e) }); err != nil {
		t.Fatalf("turn: %v", err)
	}
	if got := dialogHome(t, f); !slices.Equal(got, []string{"бананы 2"}) {
		t.Fatalf("home = %q", got)
	}
	if proposalCount(t, f) != 0 || findDialogProposal(events) != nil {
		t.Error("the update must not be a proposal")
	}
	results := toolResults(events)
	if len(results) != 2 {
		t.Fatalf("results = %q", results)
	}
	var res food.PantrySyncResult
	if err := json.Unmarshal([]byte(results[0]), &res); err != nil {
		t.Fatalf("result %q: %v", results[0], err)
	}
	if res.BatchID == "" || res.AddedCount != 1 || len(res.Added) != 1 {
		t.Errorf("result = %+v", res)
	}
	if !strings.Contains(results[1], `"error"`) {
		t.Errorf("echoed call result = %q, want an error", results[1])
	}
	names := []string{}
	for _, tool := range chat.request(0).Tools {
		names = append(names, tool.Name)
	}
	if !slices.Contains(names, "food_pantry_update") {
		t.Errorf("tools = %v", names)
	}
	if system := chat.request(0).Messages[0].Content; !strings.Contains(system, "food_pantry_update") || strings.Contains(system, "pantry.level") {
		t.Errorf("system prompt = %q", system)
	}
}

// 80 products in one call: the result is not cut by the 8000 byte bound of
// the read tools.
func TestVoiceDialogPantryUpdateLongList(t *testing.T) {
	var list []map[string]any
	for i := range 80 {
		list = append(list, map[string]any{"name": fmt.Sprintf("продукт из холодильника %c%c", 'а'+i/10, 'а'+i%10), "qty": 2, "unit": "pcs"})
	}
	args, err := json.Marshal(map[string]any{"mode": "replace", "location": "fridge", "items": list})
	if err != nil {
		t.Fatal(err)
	}
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		toolDelta("call_1", "food_pantry_update", string(args)),
		{{Content: "Записала."}},
	}}
	f := dialogFixture(t, chat)
	convID := openDialog(t, f, "chat")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	var events []food.VoiceDialogEvent
	text := "в холодильнике: " + strings.Repeat("молоко, ", 200)
	if err := f.food.VoiceDialogText(context.Background(), f.owner, convID, text, func(e food.VoiceDialogEvent) { events = append(events, e) }); err != nil {
		t.Fatalf("turn: %v", err)
	}
	var res food.PantrySyncResult
	if err := json.Unmarshal([]byte(toolResults(events)[0]), &res); err != nil {
		t.Fatalf("result: %v", err)
	}
	if res.AddedCount != 80 || len(res.Added) != 80 {
		t.Fatalf("added = %d/%d", res.AddedCount, len(res.Added))
	}
}

// In the text protocol the ```pantry block runs the same tool: the block is
// hidden, the result reaches the client as a tool result, and the model
// answers from it.
func TestVoiceTextDialogPantryBlock(t *testing.T) {
	block := "```pantry\n{\"mode\":\"merge\",\"items\":[{\"name\":\"бананы\",\"qty\":2,\"unit\":\"pcs\"}]}\n```"
	for _, tc := range []struct {
		name   string
		answer []agent.StreamDelta
		want   string
	}{
		{"with an answer", []agent.StreamDelta{{Content: "Записала."}}, "Записала."},
		// The card shows the change: an empty answer must not turn into a
		// «nothing was recorded» note.
		{"with an empty answer", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{contentDeltas(block), tc.answer}}
			f := textDialogFixture(t, chat)
			convID := openDialog(t, f, "home")
			defer f.food.CloseVoiceDialog(f.owner, convID)
			var events []food.VoiceDialogEvent
			if err := f.food.VoiceDialogText(context.Background(), f.owner, convID, "у нас два банана", func(e food.VoiceDialogEvent) { events = append(events, e) }); err != nil {
				t.Fatalf("turn: %v", err)
			}
			if got := dialogHome(t, f); !slices.Equal(got, []string{"бананы 2"}) {
				t.Fatalf("home = %q", got)
			}
			if got := visibleText(events); got != tc.want {
				t.Errorf("visible = %q, want %q", got, tc.want)
			}
			if results := toolResults(events); len(results) != 1 || !strings.Contains(results[0], `"batch_id"`) {
				t.Errorf("results = %q", results)
			}
			if system := chat.request(0).Messages[0].Content; !strings.Contains(system, "```pantry") {
				t.Errorf("system prompt = %q", system)
			}
			if types := eventTypes(events); types[len(types)-1] != "RUN_FINISHED" {
				t.Errorf("events = %v", types)
			}
		})
	}
}
