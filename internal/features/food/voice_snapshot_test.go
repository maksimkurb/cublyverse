package food

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// testContext builds a snapshot of the requested size: pantry rows of about
// a hundred characters and candidate slots with per items each.
func testContext(pantry, slots, per int) voiceContext {
	c := voiceContext{
		Screen: "week", Week: "2026-12-14", Speaker: "хозяин",
		Plan: []voicePlanEntry{{Day: "2026-12-14", Slot: "dinner", Title: "Гречка", Servings: 2, Status: "planned"}},
		Shopping: []voiceShoppingRow{
			{ProductKey: "name:молоко", Name: "молоко"},
			{ProductKey: "name:хлеб", Name: "хлеб"},
		},
		Prefs: voicePrefs{Meals: Meals{Days: [][]string{{"dinner"}, {"dinner"}, {"dinner"}, {"dinner"}, {"dinner"}, {"dinner"}, {"dinner"}}}},
	}
	for i := 0; i < pantry; i++ {
		c.Pantry = append(c.Pantry, voicePantryRow{
			Name:  fmt.Sprintf("продукт %04d с длинным названием для веса", i),
			Level: "have", Location: "pantry",
		})
	}
	for s := 0; s < slots; s++ {
		slot := voiceSlotCandidates{Day: "2026-12-14", Slot: "dinner"}
		for i := 0; i < per; i++ {
			slot.Items = append(slot.Items, voiceCandidate{
				RecipeID: fmt.Sprintf("00000000-0000-0000-0000-%012d", s*10+i),
				Title:    fmt.Sprintf("Кандидат %d с описанием почему он подходит семье", i),
				Reasons:  []string{"есть кабачок, срок до пт", "быстро и нежирно"},
			})
		}
		c.Candidates = append(c.Candidates, slot)
	}
	return c
}

// TestVoiceSnapshotRenderOrder trims the snapshot to the token budget in the
// documented order: planner candidates first (three per slot, then one, then
// none), then the at-home rows. The plan, shopping and settings are never cut.
func TestVoiceSnapshotRenderOrder(t *testing.T) {
	render := func(pantry, slots, per int) (map[string]any, int) {
		t.Helper()
		raw, err := testContext(pantry, slots, per).render()
		if err != nil {
			t.Fatal(err)
		}
		tokens := voiceTokenEstimate([]byte(raw))
		var decoded map[string]any
		if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
			t.Fatal(err)
		}
		return decoded, tokens
	}

	// A moderately oversized snapshot loses candidates but keeps the pantry.
	decoded, tokens := render(300, 30, 3)
	if tokens > VoiceSnapshotTokenBudget {
		t.Fatalf("tokens = %d, want within the budget", tokens)
	}
	for _, slot := range decoded["candidates"].([]any) {
		if len(slot.(map[string]any)["items"].([]any)) != 1 {
			t.Fatalf("candidates per slot != 1 after the first trim")
		}
	}
	if len(decoded["pantry"].([]any)) != 300 {
		t.Error("pantry trimmed too early")
	}

	// A hugely oversized snapshot drops candidates and then the pantry.
	decoded, tokens = render(2000, 30, 3)
	if tokens > VoiceSnapshotTokenBudget {
		t.Fatalf("tokens = %d, want within the budget", tokens)
	}
	if cands, _ := decoded["candidates"].([]any); len(cands) != 0 {
		t.Errorf("candidates = %d slots, want none", len(cands))
	}
	if len(decoded["pantry"].([]any)) >= 2000 {
		t.Error("pantry not trimmed")
	}
	if len(decoded["shopping"].([]any)) != 2 || len(decoded["plan"].([]any)) != 1 {
		t.Error("shopping or plan were cut: they never are")
	}
	if strings.Contains(string(mustJSON(t, decoded)), "notify") {
		t.Error("notify settings travel to the agent")
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestParseVoiceAnswer rejects anything but exactly one submit_proposal call
// with known fields.
func TestParseVoiceAnswer(t *testing.T) {
	call := func(name, args string) agent.ChatResponse {
		return agent.ChatResponse{ToolCalls: []agent.ToolCall{{Name: name, Arguments: json.RawMessage(args)}}}
	}
	op := `{"op":"shop.add","week":"2026-12-14","name":"молоко"}`
	for _, tc := range []struct {
		name   string
		answer agent.ChatResponse
		ok     bool
		ops    int
	}{
		{"none", agent.ChatResponse{}, false, 0},
		{"wrong tool", call("cook_dinner", `{}`), false, 0},
		{"two calls", agent.ChatResponse{ToolCalls: []agent.ToolCall{
			{Name: "submit_proposal", Arguments: json.RawMessage(`{"reply":"a"}`)},
			{Name: "submit_proposal", Arguments: json.RawMessage(`{"reply":"b"}`)},
		}}, false, 0},
		{"bad json", call("submit_proposal", `{oops`), false, 0},
		{"unknown field", call("submit_proposal", `{"reply":"x","frobnicate":1}`), false, 0},
		{"empty verdict", call("submit_proposal", `{"reply":"","ops":[],"memories":[]}`), true, 0},
		{"reply only", call("submit_proposal", `{"reply":"йогурт"}`), true, 0},
		{"op", call("submit_proposal", `{"reply":"x","ops":[`+op+`]}`), true, 1},
	} {
		reply, ops, memories, err := parseVoiceAnswer(tc.answer)
		if tc.ok && err != nil {
			t.Errorf("%s: err = %v, want parsed", tc.name, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("%s: parsed %+v, want an error", tc.name, ops)
		}
		if tc.ok {
			if len(ops) != tc.ops {
				t.Errorf("%s: ops = %d, want %d", tc.name, len(ops), tc.ops)
			}
			if memories == nil {
				t.Errorf("%s: memories is nil, want an empty slice", tc.name)
			}
			if tc.name == "reply only" && reply != "йогурт" {
				t.Errorf("reply = %q", reply)
			}
		}
	}
}

// The prompt must teach the screen intent matrix and the clarify-don't-guess
// rule: the snapshot carries screen, but only the prompt makes the agent use it.
func TestVoiceSystemPromptScreenIntent(t *testing.T) {
	for _, want := range []string{
		`screen "home"`, "что приготовить из этого?",
		`screen "shop"`, "надо купить",
		`screen "week"`, "что на ужин",
		`screen "catalog"`, `"cook"`,
		"уточняющий вопрос", "пустые ops",
	} {
		if !strings.Contains(voiceSystemPrompt, want) {
			t.Errorf("voiceSystemPrompt missing %q", want)
		}
	}
}
