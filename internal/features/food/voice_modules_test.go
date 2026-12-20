package food_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

type moduleCall struct {
	UserID, WorkspaceID, Screen, Name string
	Args                              string
}

type fakeVoiceModules struct {
	tools    []agent.Tool
	snapshot string
	result   string
	calls    []moduleCall
}

func (f *fakeVoiceModules) Tools(context.Context, string, string, string) ([]agent.Tool, error) {
	return f.tools, nil
}

func (f *fakeVoiceModules) ToolsFor(context.Context, string, []string) ([]agent.Tool, error) {
	return f.tools, nil
}

func (f *fakeVoiceModules) Snapshot(context.Context, string, string, string, string) (string, error) {
	return f.snapshot, nil
}

func (f *fakeVoiceModules) Run(_ context.Context, userID, workspaceID, screen, name string, args json.RawMessage) (string, error) {
	f.calls = append(f.calls, moduleCall{UserID: userID, WorkspaceID: workspaceID, Screen: screen, Name: name, Args: string(args)})
	return f.result, nil
}

func moduleDialogFixture(t *testing.T, chat *dialogFakeChat, modules food.VoiceModuleAssistant, protocol string) (*proposalFixture, string) {
	t.Helper()
	f := newProposalFixture(t)
	ctx := context.Background()
	remindersSpace, err := f.workspaces.Create(ctx, f.owner, workspace.AppReminders, "Напоминания")
	if err != nil {
		t.Fatalf("create reminders space: %v", err)
	}
	stt := &utteranceSTT{texts: []string{"напомни выпить таблетку"}}
	opts := []food.Option{food.WithVoice(stt, chat), food.WithVoiceModules(modules)}
	if protocol != "" {
		opts = append(opts, food.WithVoiceToolsProtocol(protocol))
	}
	f.food = food.New(f.st, f.workspaces, opts...)
	return f, remindersSpace.ID
}

func TestVoiceDialogModuleOpenAITools(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		toolDelta("call_1", "reminders_create", `{"message":"Выпить таблетку","time":"2026-12-19T21:00:00+03:00"}`),
		{{Content: "Напоминание создано."}},
	}}
	modules := &fakeVoiceModules{
		tools:    []agent.Tool{{Name: "reminders_create", Description: "Create a reminder", Parameters: json.RawMessage(`{"type":"object"}`)}},
		snapshot: `{"screen":"reminders","today":"2026-12-19"}`,
		result:   `{"id":"r1"}`,
	}
	f, space := moduleDialogFixture(t, chat, modules, food.VoiceToolsOpenAI)
	ctx := context.Background()
	id, err := f.food.OpenVoiceDialog(ctx, f.owner, space, food.VoiceScreenReminders, "", "", nil)
	if err != nil {
		t.Fatalf("open module dialog: %v", err)
	}
	defer f.food.CloseVoiceDialog(f.owner, id)
	var events []food.VoiceDialogEvent
	if err := f.food.VoiceDialogText(ctx, f.owner, id, "напомни выпить таблетку в 21:00", func(e food.VoiceDialogEvent) { events = append(events, e) }); err != nil {
		t.Fatalf("module turn: %v", err)
	}
	if len(modules.calls) != 1 {
		t.Fatalf("module calls = %+v, want 1", modules.calls)
	}
	call := modules.calls[0]
	if call.UserID != f.owner || call.WorkspaceID != space || call.Screen != food.VoiceScreenReminders || call.Name != "reminders_create" {
		t.Errorf("module call = %+v", call)
	}
	if !strings.Contains(call.Args, `"Выпить таблетку"`) {
		t.Errorf("module args = %s", call.Args)
	}
	joined := strings.Join(eventTypes(events), ",")
	if !strings.Contains(joined, "TOOL_CALL_START") || !strings.Contains(joined, "TOOL_CALL_END") || !strings.Contains(joined, "RUN_FINISHED") {
		t.Errorf("events = %v, want tool events and RUN_FINISHED", eventTypes(events))
	}
	first := chat.request(0)
	if len(first.Tools) != 2 || first.Tools[0].Name != "reminders_create" || first.Tools[1].Name != "enable_tools" {
		t.Errorf("tools = %+v, want reminders_create and enable_tools", first.Tools)
	}
	if !strings.Contains(first.Messages[0].Content, `"screen":"reminders"`) {
		t.Errorf("system prompt = %q, want module snapshot context", first.Messages[0].Content)
	}
}

func TestVoiceDialogModuleTextToolFence(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		{{Content: "Сейчас создам.\n```tool\n{\"name\":\"reminders_create\",\"arguments\":{\"message\":\"Выпить таблетку\"}}\n```"}},
		{{Content: "Готово."}},
	}}
	modules := &fakeVoiceModules{
		tools:    []agent.Tool{{Name: "reminders_create", Description: "Create a reminder", Parameters: json.RawMessage(`{"type":"object"}`)}},
		snapshot: `{"screen":"reminders","today":"2026-12-19"}`,
		result:   `{"id":"r1"}`,
	}
	f, space := moduleDialogFixture(t, chat, modules, "")
	ctx := context.Background()
	id, err := f.food.OpenVoiceDialog(ctx, f.owner, space, food.VoiceScreenReminders, "", "", nil)
	if err != nil {
		t.Fatalf("open module dialog: %v", err)
	}
	defer f.food.CloseVoiceDialog(f.owner, id)
	var events []food.VoiceDialogEvent
	if err := f.food.VoiceDialogText(ctx, f.owner, id, "напомни выпить таблетку", func(e food.VoiceDialogEvent) { events = append(events, e) }); err != nil {
		t.Fatalf("module text turn: %v", err)
	}
	if len(modules.calls) != 1 || modules.calls[0].Name != "reminders_create" {
		t.Fatalf("module calls = %+v, want reminders_create", modules.calls)
	}
	joined := strings.Join(eventTypes(events), ",")
	if !strings.Contains(joined, "TOOL_CALL_START") || !strings.Contains(joined, "RUN_FINISHED") {
		t.Errorf("events = %v, want tool events and RUN_FINISHED", eventTypes(events))
	}
	second := chat.request(1)
	foundResult := false
	for _, msg := range second.Messages {
		if msg.Role == "user" && strings.Contains(msg.Content, `"id":"r1"`) {
			foundResult = true
		}
	}
	if !foundResult {
		t.Errorf("second request messages = %+v, want tool result fed back", second.Messages)
	}
	if !strings.Contains(chat.request(0).Messages[0].Content, "```tool") {
		t.Errorf("text system prompt does not explain the tool fence")
	}
}

func TestVoiceDialogModuleWorkspaceValidation(t *testing.T) {
	chat := &dialogFakeChat{}
	modules := &fakeVoiceModules{}
	f := newProposalFixture(t)
	f.food = food.New(f.st, f.workspaces, food.WithVoice(&utteranceSTT{texts: []string{"привет"}}, chat), food.WithVoiceModules(modules), food.WithVoiceToolsProtocol(food.VoiceToolsOpenAI))
	ctx := context.Background()
	// A food space is not a reminders space.
	if _, err := f.food.OpenVoiceDialog(ctx, f.owner, f.space, food.VoiceScreenReminders, "", "", nil); err == nil {
		t.Fatal("reminders dialog in a food space succeeded")
	}
	remindersSpace, err := f.workspaces.Create(ctx, f.owner, workspace.AppReminders, "Напоминания")
	if err != nil {
		t.Fatal(err)
	}
	id, err := f.food.OpenVoiceDialog(ctx, f.owner, remindersSpace.ID, food.VoiceScreenReminders, "", "", nil)
	if err != nil {
		t.Fatalf("open reminders dialog: %v", err)
	}
	f.food.CloseVoiceDialog(f.owner, id)
	// Profile needs no workspace.
	id, err = f.food.OpenVoiceDialog(ctx, f.owner, "", food.VoiceScreenProfile, "", "", nil)
	if err != nil {
		t.Fatalf("open profile dialog: %v", err)
	}
	f.food.CloseVoiceDialog(f.owner, id)
}

func TestVoiceDialogModuleProfileTextTurnWithoutWorkspace(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		{{Content: "Здравствуйте!"}},
	}}
	modules := &fakeVoiceModules{snapshot: `{"screen":"profile"}`, result: `{}`}
	f := newProposalFixture(t)
	f.food = food.New(f.st, f.workspaces, food.WithVoice(&utteranceSTT{texts: []string{"привет"}}, chat), food.WithVoiceModules(modules))
	ctx := context.Background()
	id, err := f.food.OpenVoiceDialog(ctx, f.owner, "", food.VoiceScreenProfile, "", "", nil)
	if err != nil {
		t.Fatalf("open profile dialog: %v", err)
	}
	defer f.food.CloseVoiceDialog(f.owner, id)
	var events []food.VoiceDialogEvent
	if err := f.food.VoiceDialogText(ctx, f.owner, id, "привет", func(e food.VoiceDialogEvent) { events = append(events, e) }); err != nil {
		t.Fatalf("profile text turn: %v", err)
	}
	if !strings.Contains(strings.Join(eventTypes(events), ","), "RUN_FINISHED") {
		t.Errorf("events = %v, want RUN_FINISHED", eventTypes(events))
	}
}

// A gateway that streams reasoning and returns a structured OpenAI tool call
// (despite the text protocol) must execute the tool instead of reporting an
// empty, «непонятно» answer.
func TestVoiceDialogModuleTextNativeToolCall(t *testing.T) {
	round1 := append([]agent.StreamDelta{{Reasoning: "Проверю напоминания."}}, toolDelta("call_1", "reminders_list", `{}`)...)
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		round1,
		{{Content: "На сегодня напоминаний нет."}},
	}}
	modules := &fakeVoiceModules{
		tools:    []agent.Tool{{Name: "reminders_list", Description: "List reminders", Parameters: json.RawMessage(`{"type":"object"}`)}},
		snapshot: `{"screen":"reminders","today":"2026-12-19"}`,
		result:   `{"reminders":[]}`,
	}
	f, space := moduleDialogFixture(t, chat, modules, "")
	ctx := context.Background()
	id, err := f.food.OpenVoiceDialog(ctx, f.owner, space, food.VoiceScreenReminders, "", "", nil)
	if err != nil {
		t.Fatalf("open module dialog: %v", err)
	}
	defer f.food.CloseVoiceDialog(f.owner, id)
	var events []food.VoiceDialogEvent
	if err := f.food.VoiceDialogText(ctx, f.owner, id, "есть ли напоминания на сегодня?", func(e food.VoiceDialogEvent) { events = append(events, e) }); err != nil {
		t.Fatalf("module text turn: %v", err)
	}
	if len(modules.calls) != 1 || modules.calls[0].Name != "reminders_list" {
		t.Fatalf("module calls = %+v, want reminders_list", modules.calls)
	}
	if got := visibleText(events); got != "На сегодня напоминаний нет." {
		t.Errorf("visible = %q, want the final answer", got)
	}
	joined := strings.Join(eventTypes(events), ",")
	if !strings.Contains(joined, "TOOL_CALL_START") || !strings.Contains(joined, "TOOL_CALL_END") || !strings.Contains(joined, "RUN_FINISHED") {
		t.Errorf("events = %v, want tool events and RUN_FINISHED", eventTypes(events))
	}
	foundReasoning := false
	for _, e := range events {
		if e.Type == food.EventCustom && e.Name == food.CustomReasoning {
			foundReasoning = true
		}
	}
	if !foundReasoning {
		t.Errorf("events = %v, want reasoning streamed", eventTypes(events))
	}
}

// A reasoning-only empty answer gets one ephemeral retry before agent_invalid.
func TestVoiceDialogModuleTextEmptyReasoningRetry(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		{{Reasoning: "Думаю, что ответить."}},
		{{Content: "Здравствуйте!"}},
	}}
	modules := &fakeVoiceModules{snapshot: `{"screen":"profile"}`, result: `{}`}
	f := newProposalFixture(t)
	f.food = food.New(f.st, f.workspaces, food.WithVoice(&utteranceSTT{texts: []string{"привет"}}, chat), food.WithVoiceModules(modules))
	ctx := context.Background()
	id, err := f.food.OpenVoiceDialog(ctx, f.owner, "", food.VoiceScreenProfile, "", "", nil)
	if err != nil {
		t.Fatalf("open profile dialog: %v", err)
	}
	defer f.food.CloseVoiceDialog(f.owner, id)
	var events []food.VoiceDialogEvent
	if err := f.food.VoiceDialogText(ctx, f.owner, id, "привет", func(e food.VoiceDialogEvent) { events = append(events, e) }); err != nil {
		t.Fatalf("profile text turn: %v", err)
	}
	if got := visibleText(events); got != "Здравствуйте!" {
		t.Errorf("visible = %q, want the retried answer", got)
	}
	if chat.requestCount() != 3 {
		t.Fatalf("requests = %d, want stream + fallback + retried stream", chat.requestCount())
	}
	foundRetry := false
	for _, msg := range chat.request(2).Messages {
		if strings.Contains(msg.Content, "пришёл пустым") {
			foundRetry = true
		}
	}
	if !foundRetry {
		t.Errorf("retry request lacks the empty-answer nudge: %+v", chat.request(2).Messages)
	}
}

// Structured tool calls returned by the one-shot Complete fallback are
// executed too.
func TestVoiceDialogModuleCompleteToolCallFallback(t *testing.T) {
	chat := &dialogFakeChat{
		rounds: [][]agent.StreamDelta{
			{},
			{{Content: "Готово: напоминаний нет."}},
		},
		complete: agent.ChatResponse{ToolCalls: []agent.ToolCall{{ID: "call_1", Name: "reminders_list", Arguments: json.RawMessage(`{}`)}}},
	}
	modules := &fakeVoiceModules{
		tools:    []agent.Tool{{Name: "reminders_list", Description: "List reminders", Parameters: json.RawMessage(`{"type":"object"}`)}},
		snapshot: `{"screen":"reminders","today":"2026-12-19"}`,
		result:   `{"reminders":[]}`,
	}
	f, space := moduleDialogFixture(t, chat, modules, "")
	ctx := context.Background()
	id, err := f.food.OpenVoiceDialog(ctx, f.owner, space, food.VoiceScreenReminders, "", "", nil)
	if err != nil {
		t.Fatalf("open module dialog: %v", err)
	}
	defer f.food.CloseVoiceDialog(f.owner, id)
	var events []food.VoiceDialogEvent
	if err := f.food.VoiceDialogText(ctx, f.owner, id, "есть напоминания?", func(e food.VoiceDialogEvent) { events = append(events, e) }); err != nil {
		t.Fatalf("module turn: %v", err)
	}
	if len(modules.calls) != 1 || modules.calls[0].Name != "reminders_list" {
		t.Fatalf("module calls = %+v, want reminders_list", modules.calls)
	}
	if got := visibleText(events); got != "Готово: напоминаний нет." {
		t.Errorf("visible = %q, want the final answer", got)
	}
}

// TestVoiceModulePromptCardsOnlyForClientsThatDrawThem: the chat declares the
// frontend tool `present`, so its requests carry the cards section; a LiveKit
// voice dialog never does and keeps the plain module prompt.
func TestVoiceModulePromptCardsOnlyForClientsThatDrawThem(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		{{Content: "Первый."}},
		{{Content: "Второй."}},
	}}
	modules := &fakeVoiceModules{
		tools:    []agent.Tool{{Name: "reminders_list", Description: "List reminders", Parameters: json.RawMessage(`{"type":"object"}`)}},
		snapshot: `{"screen":"reminders"}`,
		result:   `{"reminders":[]}`,
	}
	f, space := moduleDialogFixture(t, chat, modules, food.VoiceToolsOpenAI)
	ctx := context.Background()

	// Voice: no client tools, no cards section.
	id, err := f.food.OpenVoiceDialog(ctx, f.owner, space, food.VoiceScreenReminders, "", "", nil)
	if err != nil {
		t.Fatalf("open module dialog: %v", err)
	}
	defer f.food.CloseVoiceDialog(f.owner, id)
	if err := f.food.VoiceDialogText(ctx, f.owner, id, "какие у меня напоминания", func(food.VoiceDialogEvent) {}); err != nil {
		t.Fatalf("voice turn: %v", err)
	}
	voiceSystem := chat.request(0).Messages[0].Content
	if strings.Contains(voiceSystem, "Cards in chat") || strings.Contains(voiceSystem, "InfoCard") {
		t.Errorf("voice system prompt mentions cards: %q", voiceSystem)
	}

	// Chat: the browser declares present.
	present := agent.Tool{Name: "present", Description: "show UI", Parameters: json.RawMessage(`{"type":"object"}`)}
	in := food.AssistantChatInput{
		ThreadID: "thread-cards01", Screen: food.VoiceScreenReminders, WorkspaceID: space,
		Text: "какие у меня напоминания", ClientTools: []agent.Tool{present},
	}
	if err := f.food.AssistantChatTurn(ctx, f.owner, in, func(food.VoiceDialogEvent) {}); err != nil {
		t.Fatalf("chat turn: %v", err)
	}
	system := chat.request(1).Messages[0].Content
	for _, want := range []string{
		"Cards in chat", "do NOT retell", "InfoCard", "Checklist",
		"craft_stock_check", "reminders_create", "food_recipe_get", "profile_token_create",
	} {
		if !strings.Contains(system, want) {
			t.Errorf("chat system prompt lacks %q", want)
		}
	}
	if !strings.HasPrefix(system, voiceSystem) {
		t.Errorf("the cards section must only be appended to the stable module prompt")
	}
}
