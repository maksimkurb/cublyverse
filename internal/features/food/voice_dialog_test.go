package food_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// dialogFakeChat is a scripted streaming chat for the voice dialog tests:
// each round is a fixed delta sequence; requests are recorded.
type dialogFakeChat struct {
	mu        sync.Mutex
	rounds    [][]agent.StreamDelta
	requests  []agent.ChatRequest
	complete  agent.ChatResponse
	completeE error
}

func (f *dialogFakeChat) Configured() bool { return true }

func (f *dialogFakeChat) Complete(_ context.Context, r agent.ChatRequest) (agent.ChatResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r)
	if f.completeE != nil {
		return agent.ChatResponse{}, f.completeE
	}
	return f.complete, nil
}

func (f *dialogFakeChat) StreamComplete(_ context.Context, r agent.ChatRequest) (<-chan agent.StreamDelta, error) {
	f.mu.Lock()
	f.requests = append(f.requests, r)
	var round []agent.StreamDelta
	if len(f.rounds) > 0 {
		round = f.rounds[0]
		f.rounds = f.rounds[1:]
	}
	f.mu.Unlock()
	out := make(chan agent.StreamDelta, len(round))
	for _, d := range round {
		out <- d
	}
	close(out)
	return out, nil
}

func (f *dialogFakeChat) request(i int) agent.ChatRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[i]
}

func (f *dialogFakeChat) requestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func toolDelta(id, name, args string) []agent.StreamDelta {
	return []agent.StreamDelta{{ToolIndex: 0, ToolID: id, ToolName: name, ToolArgsDelta: args}}
}

func dialogFixture(t *testing.T, chat *dialogFakeChat) *proposalFixture {
	t.Helper()
	f := newProposalFixture(t)
	stt := &utteranceSTT{texts: []string{"кончилось молоко", "а ещё хлеб"}}
	// The tool-loop tests exercise the OpenAI tools protocol explicitly; the
	// text protocol is the service default (see the text tests below).
	f.food = food.New(f.st, f.workspaces, food.WithVoice(stt, chat), food.WithVoiceToolsProtocol(food.VoiceToolsOpenAI))
	return f
}

// textDialogFixture is dialogFixture without a protocol option: the text
// protocol is the default.
func textDialogFixture(t *testing.T, chat *dialogFakeChat) *proposalFixture {
	t.Helper()
	f := newProposalFixture(t)
	stt := &utteranceSTT{texts: []string{"кончилось молоко", "а ещё хлеб"}}
	f.food = food.New(f.st, f.workspaces, food.WithVoice(stt, chat))
	return f
}

func openDialog(t *testing.T, f *proposalFixture, screen string) string {
	t.Helper()
	id, err := f.food.OpenVoiceDialog(context.Background(), f.owner, f.space, screen, f.monday, "", nil)
	if err != nil {
		t.Fatalf("OpenVoiceDialog: %v", err)
	}
	return id
}

func eventTypes(events []food.VoiceDialogEvent) []string {
	out := make([]string, 0, len(events))
	for _, e := range events {
		out = append(out, e.Type)
	}
	return out
}

// TestVoiceDialogToolLoopAndHistory: a tool round then a text round, and
// the history (user turn, tool call + result, assistant text) is resent
// on the next user turn.
func TestVoiceDialogToolLoopAndHistory(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		toolDelta("call_1", "food_pantry_list", `{}`),
		{{Content: "Дома "}, {Content: "молока нет."}},
		{{Content: "Хлеб тоже кончился, добавила бы?"}},
	}}
	f := dialogFixture(t, chat)
	convID := openDialog(t, f, "home")
	var events []food.VoiceDialogEvent
	emit := func(e food.VoiceDialogEvent) { events = append(events, e) }
	ctx := context.Background()
	if err := f.food.VoiceDialogText(ctx, f.owner, convID, "что дома?", emit); err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	types := eventTypes(events)
	joined := strings.Join(types, ",")
	for _, want := range []string{"CUSTOM", "RUN_STARTED", "TOOL_CALL_START", "TOOL_CALL_END", "TEXT_MESSAGE_CONTENT", "RUN_FINISHED"} {
		if !strings.Contains(joined, want) {
			t.Errorf("events = %v, want %s among them", types, want)
		}
	}
	if types[len(types)-1] != "RUN_FINISHED" {
		t.Errorf("last event = %s, want RUN_FINISHED", types[len(types)-1])
	}
	// Round 2 of turn 1 must carry the tool call and its result.
	round2 := chat.request(1)
	var toolMsg *agent.Message
	for i := range round2.Messages {
		if round2.Messages[i].Role == "tool" {
			toolMsg = &round2.Messages[i]
		}
	}
	if toolMsg == nil || toolMsg.ToolCallID != "call_1" {
		t.Fatalf("round 2 messages = %+v, want a tool result for call_1", round2.Messages)
	}
	calls := chat.requestCount()
	if err := f.food.VoiceDialogText(ctx, f.owner, convID, "а ещё хлеб?", emit); err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	last := chat.request(calls)
	var contents []string
	for _, m := range last.Messages {
		contents = append(contents, m.Role+":"+m.Content)
	}
	joinedMsgs := strings.Join(contents, "|")
	if !strings.Contains(joinedMsgs, "user:что дома?") || !strings.Contains(joinedMsgs, "молока нет") {
		t.Errorf("turn 2 history = %v, want turn 1 user+assistant carried over", contents)
	}
	// System prompt + per-screen tools are stable across requests.
	first := chat.request(0)
	if len(first.Tools) == 0 {
		t.Fatal("no tools offered")
	}
	if len(first.Tools) != len(last.Tools) || first.Messages[0].Content != last.Messages[0].Content {
		t.Errorf("tools/system changed between requests: %d vs %d tools", len(first.Tools), len(last.Tools))
	}
	f.food.CloseVoiceDialog(f.owner, convID)
}

// TestVoiceDialogProposeAndEditedAccept: food_propose stores a pending
// proposal and writes nothing; accepting with an edited quantity applies
// the edit and rejects the original.
func TestVoiceDialogProposeAndEditedAccept(t *testing.T) {
	args, _ := json.Marshal(map[string]any{
		"explanation": "Добавлю молоко.",
		"ops":         []any{map[string]any{"op": "shop.add", "week": "2026-12-14", "name": "молоко", "qty": 2}},
	})
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		toolDelta("call_1", "food_propose", string(args)),
		{{Content: "Нажми «Принять»."}},
	}}
	f := dialogFixture(t, chat)
	convID := openDialog(t, f, "shop")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	var events []food.VoiceDialogEvent
	err := f.food.VoiceDialogText(context.Background(), f.owner, convID, "надо купить молоко", func(e food.VoiceDialogEvent) { events = append(events, e) })
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	var proposal *food.Proposal
	for _, e := range events {
		if e.Type == food.EventCustom && e.Name == food.CustomProposal {
			p := e.Value.(food.Proposal)
			proposal = &p
		}
	}
	if proposal == nil {
		t.Fatalf("no proposal event in %v", eventTypes(events))
	}
	if proposalCount(t, f) != 1 {
		t.Fatalf("proposals = %d, want 1 pending", proposalCount(t, f))
	}
	// Nothing written before accept.
	list, err := f.food.ShoppingList(context.Background(), f.owner, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range list.Lines {
		if strings.EqualFold(l.Name, "молоко") && l.Manual != nil {
			t.Errorf("shopping already contains the proposed manual line: %+v", l)
		}
	}
	// Accept with an edited quantity.
	edited := []food.ProposalOp{{Op: food.OpShopAdd, Week: pStr(f.monday), Name: pStr("молоко"), Qty: floatp(5)}}
	applied, err := f.food.ResolveVoiceProposal(context.Background(), f.owner, f.space, proposal.ID, edited, []food.ProposalMemory{})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	// The card keeps its id and shows what was accepted.
	if applied.ID != proposal.ID || applied.Status != "applied" || !applied.CanUndo {
		t.Errorf("applied = %+v, want the same proposal applied with undo", applied)
	}
	stored, err := f.food.GetProposal(context.Background(), f.owner, f.space, proposal.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Ops) != 1 || stored.Ops[0].Qty == nil || *stored.Ops[0].Qty != 5 {
		t.Errorf("stored ops = %+v, want the accepted quantity", stored.Ops)
	}
	if proposalCount(t, f) != 1 {
		t.Errorf("proposals = %d, want 1", proposalCount(t, f))
	}
	list, err = f.food.ShoppingList(context.Background(), f.owner, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, l := range list.Lines {
		if l.Name == "молоко" && l.Qty != nil && *l.Qty == 5 {
			found = true
		}
	}
	if !found {
		t.Errorf("shopping after edited accept = %+v, want молоко qty 5", list.Lines)
	}
}

// TestVoiceDialogInvalidProposeCorrected: a food_propose with an unknown
// recipe is rejected as a tool result the model can correct; nothing is
// stored and the turn still finishes with text.
func TestVoiceDialogInvalidProposeCorrected(t *testing.T) {
	args, _ := json.Marshal(map[string]any{
		"explanation": "Поставлю блюдо.",
		"ops":         []any{map[string]any{"op": "plan.set", "day": "2026-12-14", "slot": "dinner", "recipe_id": "00000000-0000-0000-0000-000000000099"}},
	})
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		toolDelta("call_1", "food_propose", string(args)),
		{{Content: "Такого рецепта нет, уточните."}},
	}}
	f := dialogFixture(t, chat)
	convID := openDialog(t, f, "week")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	var events []food.VoiceDialogEvent
	err := f.food.VoiceDialogText(context.Background(), f.owner, convID, "поставь что-нибудь на ужин", func(e food.VoiceDialogEvent) { events = append(events, e) })
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	if proposalCount(t, f) != 0 {
		t.Fatalf("proposals = %d, want 0 (invalid ops wrote nothing)", proposalCount(t, f))
	}
	round2 := chat.request(1)
	var toolContent string
	for _, m := range round2.Messages {
		if m.Role == "tool" {
			toolContent = m.Content
		}
	}
	if !strings.Contains(toolContent, "error") {
		t.Errorf("tool result = %q, want an error the model can correct", toolContent)
	}
	if types := eventTypes(events); types[len(types)-1] != "RUN_FINISHED" {
		t.Errorf("events = %v, want RUN_FINISHED last", types)
	}
}

// TestVoiceDialogHistoryTTL: after 10 idle minutes the history resets.
func TestVoiceDialogHistoryTTL(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		{{Content: "Привет."}},
		{{Content: "Снова привет."}},
	}}
	f := newProposalFixture(t)
	stt := &utteranceSTT{texts: []string{"привет"}}
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	f.food = food.New(f.st, f.workspaces,
		food.WithVoice(stt, chat),
		food.WithVoiceToolsProtocol(food.VoiceToolsOpenAI),
		food.WithClock(func() time.Time { return now }))
	convID := openDialog(t, f, "home")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	ctx := context.Background()
	noop := func(food.VoiceDialogEvent) {}
	if err := f.food.VoiceDialogText(ctx, f.owner, convID, "первая реплика", noop); err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	now = now.Add(11 * time.Minute)
	if err := f.food.VoiceDialogText(ctx, f.owner, convID, "вторая реплика", noop); err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	last := chat.request(chat.requestCount() - 1)
	for _, m := range last.Messages {
		if strings.Contains(m.Content, "первая реплика") {
			t.Errorf("history survived the TTL: %+v", last.Messages)
		}
	}
	if len(last.Messages) != 2 {
		t.Errorf("messages after TTL = %d, want system+user", len(last.Messages))
	}
}

// TestVoiceDialogAudioTurn: a spoken turn is segmented, partials stream,
// the transcript becomes the user turn.
func TestVoiceDialogAudioTurn(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		{{Content: "Записала."}},
	}}
	f := dialogFixture(t, chat)
	convID := openDialog(t, f, "home")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	var events []food.VoiceDialogEvent
	err := f.food.VoiceDialogAudio(context.Background(), f.owner, convID, voiceFrames(5, 5, 4), func(e food.VoiceDialogEvent) { events = append(events, e) })
	if err != nil {
		t.Fatalf("audio turn: %v", err)
	}
	var sawFinal string
	for _, e := range events {
		if e.Type == food.EventCustom && e.Name == food.CustomTranscriptFinal {
			sawFinal = e.Value.(map[string]string)["text"]
		}
	}
	if sawFinal != "кончилось молоко а ещё хлеб" {
		t.Errorf("transcript_final = %q, events = %v", sawFinal, eventTypes(events))
	}
	if types := eventTypes(events); types[len(types)-1] != "RUN_FINISHED" {
		t.Errorf("events = %v, want RUN_FINISHED last", types)
	}
}

func contentDeltas(chunks ...string) []agent.StreamDelta {
	out := make([]agent.StreamDelta, 0, len(chunks))
	for _, c := range chunks {
		out = append(out, agent.StreamDelta{Content: c})
	}
	return out
}

func visibleText(events []food.VoiceDialogEvent) string {
	var b strings.Builder
	for _, e := range events {
		if e.Type == food.EventTextContent {
			b.WriteString(e.Delta)
		}
	}
	return b.String()
}

func findDialogProposal(events []food.VoiceDialogEvent) *food.Proposal {
	for _, e := range events {
		if e.Type == food.EventCustom && e.Name == food.CustomProposal {
			p := e.Value.(food.Proposal)
			return &p
		}
	}
	return nil
}

// TestVoiceTextDialogPlainAnswer: text mode (the default) sends no tools,
// puts the snapshot into the system prompt, and a plain answer just streams.
func TestVoiceTextDialogPlainAnswer(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		contentDeltas("Дома ", "молока ", "нет."),
	}}
	f := textDialogFixture(t, chat)
	convID := openDialog(t, f, "home")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	var events []food.VoiceDialogEvent
	if err := f.food.VoiceDialogText(context.Background(), f.owner, convID, "что дома?", func(e food.VoiceDialogEvent) { events = append(events, e) }); err != nil {
		t.Fatalf("turn: %v", err)
	}
	if got := visibleText(events); got != "Дома молока нет." {
		t.Errorf("visible = %q, want the plain answer", got)
	}
	if types := eventTypes(events); types[len(types)-1] != "RUN_FINISHED" {
		t.Errorf("events = %v, want RUN_FINISHED last", types)
	}
	if proposalCount(t, f) != 0 {
		t.Errorf("proposals = %d, want 0", proposalCount(t, f))
	}
	req := chat.request(0)
	if len(req.Tools) != 0 {
		t.Errorf("tools offered in text mode: %v", req.Tools)
	}
	system := req.Messages[0].Content
	if !strings.Contains(system, "```proposal") || !strings.Contains(system, "Снимок экрана") {
		t.Errorf("system prompt = %q, want proposal instructions and the snapshot", system)
	}
	// The text protocol advertises its fenced tools (Hermes ignores OpenAI
	// tools): search criteria, regenerate, whole-week proposal allowance and
	// the household planner_instructions — and no longer claims tool-lessness.
	for _, want := range []string{"```search", "```regenerate", "exclude_ingredients", "fiber_min", "planner_instructions"} {
		if !strings.Contains(system, want) {
			t.Errorf("system prompt does not mention %q", want)
		}
	}
	if strings.Contains(system, "Инструментов у тебя нет") {
		t.Error("system prompt still says the model has no tools")
	}
}

// TestVoiceTextDialogProposal: answer text plus a fenced proposal split
// across chunks (inside the opening fence) creates a pending proposal,
// writes nothing, and never shows the block.
func TestVoiceTextDialogProposal(t *testing.T) {
	answer := "Добавлю молоко.\n```proposal\n{\"ops\":[{\"op\":\"shop.add\",\"week\":\"2026-12-14\",\"name\":\"молоко\",\"qty\":2}],\"memories\":[]}\n```"
	// Split inside the opening fence and inside the JSON.
	cut1 := strings.Index(answer, "```prop") + len("```prop")
	cut2 := strings.Index(answer, "\"name\"")
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		contentDeltas(answer[:cut1], answer[cut1:cut2], answer[cut2:]),
	}}
	f := textDialogFixture(t, chat)
	convID := openDialog(t, f, "shop")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	var events []food.VoiceDialogEvent
	if err := f.food.VoiceDialogText(context.Background(), f.owner, convID, "надо купить молоко", func(e food.VoiceDialogEvent) { events = append(events, e) }); err != nil {
		t.Fatalf("turn: %v", err)
	}
	visible := visibleText(events)
	if strings.Contains(visible, "ops") || strings.Contains(visible, "proposal") || strings.Contains(visible, "```") {
		t.Errorf("visible leaked the proposal block: %q", visible)
	}
	if !strings.Contains(visible, "Добавлю молоко.") {
		t.Errorf("visible = %q, want the answer text", visible)
	}
	proposal := findDialogProposal(events)
	if proposal == nil {
		t.Fatalf("no proposal event in %v", eventTypes(events))
	}
	if len(proposal.Ops) != 1 || proposal.Ops[0].Op != food.OpShopAdd {
		t.Errorf("proposal ops = %+v, want one shop.add", proposal.Ops)
	}
	if proposalCount(t, f) != 1 {
		t.Fatalf("proposals = %d, want 1 pending", proposalCount(t, f))
	}
	list, err := f.food.ShoppingList(context.Background(), f.owner, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range list.Lines {
		if strings.EqualFold(l.Name, "молоко") && l.Manual != nil {
			t.Errorf("shopping already contains the proposed line: %+v", l)
		}
	}
}

// TestVoiceTextDialogInvalidThenCorrected: a validly fenced but invalid
// proposal gets one correction round with the exact validation error, and
// the corrected block creates the proposal.
func TestVoiceTextDialogInvalidThenCorrected(t *testing.T) {
	bad := "Поставлю блюдо.\n```proposal\n{\"ops\":[{\"op\":\"plan.set\",\"day\":\"2026-12-14\",\"slot\":\"dinner\",\"recipe_id\":\"00000000-0000-0000-0000-000000000099\"}]}\n```"
	good := "Хорошо, поставлю другое.\n```proposal\n{\"ops\":[{\"op\":\"shop.add\",\"week\":\"2026-12-14\",\"name\":\"молоко\"}]}\n```"
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		contentDeltas(bad),
		contentDeltas(good),
	}}
	f := textDialogFixture(t, chat)
	convID := openDialog(t, f, "week")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	var events []food.VoiceDialogEvent
	if err := f.food.VoiceDialogText(context.Background(), f.owner, convID, "поставь что-нибудь на ужин", func(e food.VoiceDialogEvent) { events = append(events, e) }); err != nil {
		t.Fatalf("turn: %v", err)
	}
	if chat.requestCount() != 2 {
		t.Fatalf("requests = %d, want the answer plus one correction round", chat.requestCount())
	}
	second := chat.request(1)
	var correction string
	for _, m := range second.Messages {
		if strings.Contains(m.Content, "отклонён") {
			correction = m.Content
		}
	}
	if !strings.Contains(correction, "рецепт не найден") {
		t.Errorf("correction message %q does not carry the exact validation error", correction)
	}
	proposal := findDialogProposal(events)
	if proposal == nil || len(proposal.Ops) != 1 || proposal.Ops[0].Op != food.OpShopAdd {
		t.Fatalf("proposal = %+v, want the corrected shop.add", proposal)
	}
	if proposalCount(t, f) != 1 {
		t.Errorf("proposals = %d, want 1 (the corrected one)", proposalCount(t, f))
	}
	if strings.Contains(visibleText(events), "Не получилось оформить предложение") {
		t.Errorf("error note shown after a successful correction: %q", visibleText(events))
	}
}

// TestVoiceTextDialogUnterminatedBlock: an unclosed block is filtered out
// and replaced by a visible Russian error note; nothing is stored.
func TestVoiceTextDialogUnterminatedBlock(t *testing.T) {
	answer := "Добавлю.\n```proposal\n{\"ops\":[{\"op\":\"shop.add\",\"name\":\"молоко\""
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{contentDeltas(answer)}}
	f := textDialogFixture(t, chat)
	convID := openDialog(t, f, "shop")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	var events []food.VoiceDialogEvent
	if err := f.food.VoiceDialogText(context.Background(), f.owner, convID, "надо купить молоко", func(e food.VoiceDialogEvent) { events = append(events, e) }); err != nil {
		t.Fatalf("turn: %v", err)
	}
	visible := visibleText(events)
	if !strings.Contains(visible, "Не получилось оформить предложение") {
		t.Errorf("visible = %q, want the Russian error note", visible)
	}
	if strings.Contains(visible, "ops") || strings.Contains(visible, "shop.add") {
		t.Errorf("visible leaked raw proposal JSON: %q", visible)
	}
	if proposalCount(t, f) != 0 {
		t.Errorf("proposals = %d, want 0", proposalCount(t, f))
	}
	if types := eventTypes(events); types[len(types)-1] != "RUN_FINISHED" {
		t.Errorf("events = %v, want RUN_FINISHED last", types)
	}
}

// TestVoiceTextDialogMalformedBlock: a closed block with broken JSON shows
// the error note without a correction round.
func TestVoiceTextDialogMalformedBlock(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		contentDeltas("Добавлю.\n```proposal\n{oops}\n```"),
	}}
	f := textDialogFixture(t, chat)
	convID := openDialog(t, f, "shop")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	var events []food.VoiceDialogEvent
	if err := f.food.VoiceDialogText(context.Background(), f.owner, convID, "надо купить молоко", func(e food.VoiceDialogEvent) { events = append(events, e) }); err != nil {
		t.Fatalf("turn: %v", err)
	}
	if !strings.Contains(visibleText(events), "Не получилось оформить предложение") {
		t.Errorf("visible = %q, want the Russian error note", visibleText(events))
	}
	if chat.requestCount() != 1 {
		t.Errorf("requests = %d, want 1 (no correction round for malformed JSON)", chat.requestCount())
	}
	if proposalCount(t, f) != 0 {
		t.Errorf("proposals = %d, want 0", proposalCount(t, f))
	}
}

// TestVoiceTextDialogSnapshotRefresh: a changed snapshot arrives once as an
// ephemeral user message (not in the system prompt, not resent afterwards).
func TestVoiceTextDialogSnapshotRefresh(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		contentDeltas("Хорошо."),
		contentDeltas("Записала."),
		contentDeltas("Ещё записала."),
	}}
	f := textDialogFixture(t, chat)
	convID := openDialog(t, f, "home")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	ctx := context.Background()
	noop := func(food.VoiceDialogEvent) {}
	if err := f.food.VoiceDialogText(ctx, f.owner, convID, "привет", noop); err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	if _, err := f.food.AddPantryItem(ctx, f.owner, f.space, food.PantryInput{Name: "маркергречка"}); err != nil {
		t.Fatalf("add pantry marker: %v", err)
	}
	if err := f.food.VoiceDialogText(ctx, f.owner, convID, "а теперь?", noop); err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	second := chat.request(1)
	if strings.Contains(second.Messages[0].Content, "маркергречка") {
		t.Error("system prompt changed mid-dialog (prefix cache broken)")
	}
	found := false
	for _, m := range second.Messages {
		if m.Role == "user" && strings.Contains(m.Content, "Актуальный снимок") && strings.Contains(m.Content, "маркергречка") {
			found = true
		}
	}
	if !found {
		t.Errorf("turn 2 messages = %+v, want the ephemeral snapshot refresh", second.Messages)
	}
	if err := f.food.VoiceDialogText(ctx, f.owner, convID, "третья", noop); err != nil {
		t.Fatalf("turn 3: %v", err)
	}
	third := chat.request(2)
	for _, m := range third.Messages {
		if strings.Contains(m.Content, "Актуальный снимок") {
			t.Errorf("snapshot refresh resent as history: %+v", third.Messages)
		}
	}
}

// TestVoiceDialogPerUserCap: a user keeps up to MaxVoiceDialogsPerUser
// dialogs; one more evicts the least recently used instead of failing (a
// socket that died silently must not block the next connect).
func TestVoiceDialogPerUserCap(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{{{Content: "Привет."}}, {{Content: "Да."}}, {{Content: "Ок."}}}}
	f := dialogFixture(t, chat)
	ctx := context.Background()
	first := openDialog(t, f, "home")
	ids := []string{first}
	for i := 1; i < food.MaxVoiceDialogsPerUser; i++ {
		ids = append(ids, openDialog(t, f, "home"))
	}
	// Use the first dialog so the second becomes the least recently used.
	if err := f.food.VoiceDialogText(ctx, f.owner, first, "привет", func(food.VoiceDialogEvent) {}); err != nil {
		t.Fatalf("turn: %v", err)
	}
	extra := openDialog(t, f, "home")
	if err := f.food.VoiceDialogText(ctx, f.owner, ids[1], "ещё", func(food.VoiceDialogEvent) {}); err == nil {
		t.Error("least recently used dialog still open, want evicted")
	}
	for _, id := range []string{first, extra} {
		if err := f.food.VoiceDialogText(ctx, f.owner, id, "ещё", func(food.VoiceDialogEvent) {}); err != nil {
			t.Errorf("dialog %s evicted unexpectedly: %v", id, err)
		}
	}
}

// probingChat is a dialogFakeChat that answers the auto-protocol probe.
type probingChat struct {
	*dialogFakeChat
	mu        sync.Mutex
	supported bool
	known     bool
	probes    int
}

func (p *probingChat) ClientToolsSupport(context.Context) (bool, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.probes++
	return p.supported, p.known
}

// TestVoiceDialogAutoProtocol: auto uses OpenAI tools where the endpoint
// passes them through, the text protocol where it does not or where the
// probe is inconclusive, and caches only a conclusive answer.
func TestVoiceDialogAutoProtocol(t *testing.T) {
	tests := []struct {
		name      string
		supported bool
		known     bool
		wantTools bool
	}{
		{"plain provider", true, true, true},
		{"hermes", false, true, false},
		{"unknown", false, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &dialogFakeChat{rounds: [][]agent.StreamDelta{{{Content: "Привет."}}, {{Content: "Снова."}}}}
			chat := &probingChat{dialogFakeChat: fake, supported: tc.supported, known: tc.known}
			f := newProposalFixture(t)
			stt := &utteranceSTT{texts: []string{"привет"}}
			f.food = food.New(f.st, f.workspaces, food.WithVoice(stt, chat), food.WithVoiceToolsProtocol(food.VoiceToolsAuto))
			convID := openDialog(t, f, "home")
			defer f.food.CloseVoiceDialog(f.owner, convID)
			noop := func(food.VoiceDialogEvent) {}
			ctx := context.Background()
			if err := f.food.VoiceDialogText(ctx, f.owner, convID, "первая", noop); err != nil {
				t.Fatalf("turn 1: %v", err)
			}
			if err := f.food.VoiceDialogText(ctx, f.owner, convID, "вторая", noop); err != nil {
				t.Fatalf("turn 2: %v", err)
			}
			if got := len(fake.request(0).Tools) > 0; got != tc.wantTools {
				t.Fatalf("tools sent = %v, want %v", got, tc.wantTools)
			}
			chat.mu.Lock()
			probes := chat.probes
			chat.mu.Unlock()
			if tc.known && probes != 1 {
				t.Fatalf("conclusive answer must be cached: %d probes", probes)
			}
			if !tc.known && probes < 2 {
				t.Fatalf("inconclusive answer must be retried: %d probes", probes)
			}
		})
	}
}

// TestVoiceDialogRegenerateDayToolLoop: on the week screen the agent
// searches recipes by criteria, rebuilds a disliked day with
// food_plan_regenerate_day and the person sees the proposal card; nothing
// is written until it is accepted.
func TestVoiceDialogRegenerateDayToolLoop(t *testing.T) {
	monday, friday := upcomingPlanDates()
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		toolDelta("call_1", "food_recipe_search", `{"dish_type":"main","exclude_ingredients":["рыба"]}`),
		toolDelta("call_2", "food_plan_regenerate_day", `{"day":"`+friday+`"}`),
		{{Content: "Переделала пятницу, посмотрите карточку."}},
	}}
	f := dialogFixture(t, chat)
	convID := openDialog(t, f, "week")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	var events []food.VoiceDialogEvent
	emit := func(e food.VoiceDialogEvent) { events = append(events, e) }
	ctx := context.Background()
	if err := f.food.VoiceDialogText(ctx, f.owner, convID, "мне не нравятся два супа подряд, переделай пятницу", emit); err != nil {
		t.Fatalf("turn: %v", err)
	}
	// The week screen offers the regenerate tool and the extended search.
	tools := chat.request(0).Tools
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
	}
	if !names["food_plan_regenerate_day"] {
		t.Fatalf("week tools = %v, want food_plan_regenerate_day", names)
	}
	// The search round carried the criteria through to a service result.
	var searchResult string
	for _, m := range chat.request(1).Messages {
		if m.Role == "tool" && m.ToolCallID == "call_1" {
			searchResult = m.Content
		}
	}
	if !strings.Contains(searchResult, "Гречка") {
		t.Fatalf("search tool result = %q, want the fixture recipe", searchResult)
	}
	var proposal *food.Proposal
	for _, e := range events {
		if e.Type == food.EventCustom && e.Name == food.CustomProposal {
			if p, ok := e.Value.(food.Proposal); ok {
				proposal = &p
			}
		}
	}
	if proposal == nil {
		t.Fatalf("no proposal event in %v", eventTypes(events))
	}
	if len(proposal.Ops) == 0 {
		t.Fatalf("proposal ops empty: %+v", proposal.Ops)
	}
	for _, op := range proposal.Ops {
		if op.Op != food.OpPlanSet || op.Day == nil || *op.Day != friday {
			t.Fatalf("regen op = %+v, want plan.set for %s", op, friday)
		}
	}
	// Nothing written before accept.
	plan, err := f.food.WeekPlan(ctx, f.owner, f.space, monday)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range plan.Entries {
		if e.Day == friday {
			t.Fatalf("plan written before accept: %+v", e)
		}
	}
	// Accept: the rebuilt day lands.
	if _, err := f.food.ResolveVoiceProposal(ctx, f.owner, f.space, proposal.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	plan, err = f.food.WeekPlan(ctx, f.owner, f.space, monday)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range plan.Entries {
		if e.Day == friday {
			found = true
		}
	}
	if !found {
		t.Fatalf("rebuilt day missing after accept: %+v", plan.Entries)
	}
}

// TestVoiceTextDialogSearchThenProposal: the full text-protocol loop a
// Hermes (tool-ignoring) gateway needs: a ```search block runs the criteria
// search server-side, compact results come back as an ephemeral message,
// and the model ends with a ```proposal card built from a search-result id.
// Nothing is written until the card is accepted, and the tool results do
// not leak into the stored history.
func TestVoiceTextDialogSearchThenProposal(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		contentDeltas("Поищу без рыбы.\n```search\n{\"queries\":[{\"dish_type\":\"main\",\"exclude_ingredients\":[\"рыба\"]},{\"query\":\"гречка\"}]}\n```"),
		contentDeltas("Нашла вариант, предлагаю.\n```proposal\n{\"ops\":[{\"op\":\"plan.set\",\"day\":\"2026-12-14\",\"slot\":\"dinner\",\"recipe_id\":\"FIXTURE_RECIPE\"}]}\n```"),
		contentDeltas("Хорошо."),
	}}
	f := textDialogFixture(t, chat)
	// Patch the fake's second round with the real fixture recipe id (the
	// rounds were scripted before the fixture existed).
	chat.mu.Lock()
	chat.rounds[1] = contentDeltas(strings.Replace(chat.rounds[1][0].Content, "FIXTURE_RECIPE", f.recipe, 1))
	chat.mu.Unlock()
	convID := openDialog(t, f, "week")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	var events []food.VoiceDialogEvent
	emit := func(e food.VoiceDialogEvent) { events = append(events, e) }
	ctx := context.Background()
	if err := f.food.VoiceDialogText(ctx, f.owner, convID, "мне не нравятся супы на этой неделе, убери рыбу и что-нибудь посытнее на ужин в понедельник", emit); err != nil {
		t.Fatalf("turn: %v", err)
	}
	// Progress rides the existing tool events; the search block itself is
	// never user-visible.
	var toolName string
	for _, e := range events {
		if e.Type == food.EventToolCallStart && e.ToolName == "food_recipe_search" {
			toolName = e.ToolName
		}
	}
	if toolName == "" {
		t.Fatalf("no food_recipe_search TOOL_CALL_START in %v", eventTypes(events))
	}
	visible := visibleText(events)
	for _, leak := range []string{"search", "queries", "exclude_ingredients", "```"} {
		if strings.Contains(visible, leak) {
			t.Errorf("visible leaked the search block (%q): %q", leak, visible)
		}
	}
	if !strings.Contains(visible, "Поищу без рыбы.") || !strings.Contains(visible, "Нашла вариант") {
		t.Errorf("visible = %q, want both answer texts", visible)
	}
	if types := eventTypes(events); types[len(types)-1] != "RUN_FINISHED" {
		t.Errorf("last event = %s, want RUN_FINISHED", types[len(types)-1])
	}
	// The week-screen prompt routes «Что изменить?»-style complaints through
	// search into a proposal card.
	if system := chat.request(0).Messages[0].Content; !strings.Contains(system, "Что изменить?") {
		t.Errorf("week system prompt does not mention «Что изменить?»")
	}
	// Round 2 carried the compact search results (id + title) ephemerally.
	var toolResult string
	for _, m := range chat.request(1).Messages {
		if strings.Contains(m.Content, "Результаты инструментов") {
			toolResult = m.Content
		}
	}
	if !strings.Contains(toolResult, f.recipe) || !strings.Contains(toolResult, "Гречка") {
		t.Fatalf("tool result message %q does not carry the search hit", toolResult)
	}
	// The proposal card uses the search-result id; nothing written yet.
	p := findDialogProposal(events)
	if p == nil {
		t.Fatalf("no proposal event in %v", eventTypes(events))
	}
	if len(p.Ops) != 1 || p.Ops[0].Op != food.OpPlanSet || p.Ops[0].RecipeID == nil || *p.Ops[0].RecipeID != f.recipe {
		t.Fatalf("proposal ops = %+v, want one plan.set of the search hit", p.Ops)
	}
	plan, err := f.food.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range plan.Entries {
		if e.Day == "2026-12-14" && e.Slot == "dinner" {
			t.Fatalf("plan written before accept: %+v", e)
		}
	}
	if _, err := f.food.ResolveVoiceProposal(ctx, f.owner, f.space, p.ID, nil, nil); err != nil {
		t.Fatalf("accept: %v", err)
	}
	plan, err = f.food.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range plan.Entries {
		if e.Day == "2026-12-14" && e.Slot == "dinner" && e.RecipeID != nil && *e.RecipeID == f.recipe {
			found = true
		}
	}
	if !found {
		t.Fatalf("accepted proposal missing from the plan: %+v", plan.Entries)
	}
	// Tool results are ephemeral: the next turn's history must not resend them.
	if err := f.food.VoiceDialogText(ctx, f.owner, convID, "спасибо", emit); err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	for _, m := range chat.request(2).Messages {
		if strings.Contains(m.Content, "Результаты инструментов") {
			t.Errorf("tool result resent as history: %q", m.Content)
		}
	}
}

// TestVoiceTextDialogRegenerateBlock: a ```regenerate block rebuilds a
// disliked day through the same handle as the OpenAI tool and shows the
// proposal card while the model explains in text.
func TestVoiceTextDialogRegenerateBlock(t *testing.T) {
	monday, friday := upcomingPlanDates()
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		contentDeltas("Перестрою пятницу.\n```regenerate\n{\"day\":\"" + friday + "\"}\n```"),
		contentDeltas("Готово, посмотрите карточку."),
	}}
	f := textDialogFixture(t, chat)
	convID := openDialog(t, f, "week")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	var events []food.VoiceDialogEvent
	emit := func(e food.VoiceDialogEvent) { events = append(events, e) }
	ctx := context.Background()
	if err := f.food.VoiceDialogText(ctx, f.owner, convID, "мне не нравятся два супа подряд, переделай пятницу", emit); err != nil {
		t.Fatalf("turn: %v", err)
	}
	sawTool := false
	for _, e := range events {
		if e.Type == food.EventToolCallStart && e.ToolName == "food_plan_regenerate_day" {
			sawTool = true
		}
	}
	if !sawTool {
		t.Fatalf("no food_plan_regenerate_day TOOL_CALL_START in %v", eventTypes(events))
	}
	if strings.Contains(visibleText(events), "regenerate") || strings.Contains(visibleText(events), "```") {
		t.Errorf("visible leaked the regenerate block: %q", visibleText(events))
	}
	p := findDialogProposal(events)
	if p == nil || len(p.Ops) == 0 {
		t.Fatalf("proposal = %+v, want the rebuilt day card", p)
	}
	for _, op := range p.Ops {
		if op.Op != food.OpPlanSet || op.Day == nil || *op.Day != friday {
			t.Fatalf("regen op = %+v, want plan.set for %s", op, friday)
		}
	}
	if _, err := f.food.ResolveVoiceProposal(ctx, f.owner, f.space, p.ID, nil, nil); err != nil {
		t.Fatalf("accept: %v", err)
	}
	plan, err := f.food.WeekPlan(ctx, f.owner, f.space, monday)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range plan.Entries {
		if e.Day == friday {
			found = true
		}
	}
	if !found {
		t.Fatalf("rebuilt day missing after accept: %+v", plan.Entries)
	}
}

// TestVoiceTextDialogMalformedSearchCorrected: a broken ```search block
// comes back to the model as a tool error (never as raw JSON to the user)
// and the turn still finishes cleanly when the model answers in text.
func TestVoiceTextDialogMalformedSearchCorrected(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{
		contentDeltas("Поищу.\n```search\n{oops}\n```"),
		contentDeltas("Не получилось уточнить поиск, какой суп вы не любите?"),
	}}
	f := textDialogFixture(t, chat)
	convID := openDialog(t, f, "week")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	var events []food.VoiceDialogEvent
	if err := f.food.VoiceDialogText(context.Background(), f.owner, convID, "переделай ужины", func(e food.VoiceDialogEvent) { events = append(events, e) }); err != nil {
		t.Fatalf("turn: %v", err)
	}
	visible := visibleText(events)
	if strings.Contains(visible, "oops") || strings.Contains(visible, "```") {
		t.Errorf("visible leaked the malformed block: %q", visible)
	}
	if !strings.Contains(visible, "какой суп вы не любите?") {
		t.Errorf("visible = %q, want the corrected text answer", visible)
	}
	var toolResult string
	for _, m := range chat.request(1).Messages {
		if strings.Contains(m.Content, "Результаты инструментов") {
			toolResult = m.Content
		}
	}
	if !strings.Contains(toolResult, "search") || !strings.Contains(toolResult, "error") {
		t.Errorf("tool result %q does not carry the search error for correction", toolResult)
	}
	if proposalCount(t, f) != 0 {
		t.Errorf("proposals = %d, want 0", proposalCount(t, f))
	}
	if types := eventTypes(events); types[len(types)-1] != "RUN_FINISHED" {
		t.Errorf("last event = %s, want RUN_FINISHED", types[len(types)-1])
	}
}

// TestVoiceDialogToken: a LiveKit room dialog mints an unguessable token that
// maps back to its conversation and becomes invalid on close.
func TestVoiceDialogToken(t *testing.T) {
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{{{Content: "Хорошо."}}}}
	f := textDialogFixture(t, chat)
	ctx := context.Background()
	sess, err := f.food.OpenLiveKitVoiceDialog(ctx, f.owner, f.space, "shop", f.monday, "", nil)
	if err != nil {
		t.Fatalf("OpenLiveKitVoiceDialog: %v", err)
	}
	if len(sess.Token) < 32 || sess.ID == "" || sess.Screen != "shop" || sess.Week != f.monday {
		t.Fatalf("session = %+v", sess)
	}
	got, ok := f.food.VoiceDialogByToken(sess.Token)
	if !ok || got.ID != sess.ID || got.UserID != f.owner || got.WorkspaceID != f.space {
		t.Fatalf("VoiceDialogByToken = %+v, %v; want %+v", got, ok, sess)
	}
	if _, ok := f.food.VoiceDialogByToken(sess.Token + "x"); ok {
		t.Fatal("unknown token resolved")
	}
	f.food.CloseVoiceDialog(f.owner, sess.ID)
	if _, ok := f.food.VoiceDialogByToken(sess.Token); ok {
		t.Fatal("token still resolves after close")
	}
}

// TestVoiceTextDialogPendingRevision: a follow-up spoken correction sees the
// pending proposal in its ephemeral context, creates a corrected proposal and
// supersedes the old card (old proposal rejected, proposal_resolved emitted).
func TestVoiceTextDialogPendingRevision(t *testing.T) {
	first := "Добавлю молоко.\n```proposal\n{\"ops\":[{\"op\":\"shop.add\",\"week\":\"2026-12-14\",\"name\":\"молоко\",\"qty\":2}]}\n```"
	second := "Тогда хлеб.\n```proposal\n{\"ops\":[{\"op\":\"shop.add\",\"week\":\"2026-12-14\",\"name\":\"хлеб\"}]}\n```"
	chat := &dialogFakeChat{rounds: [][]agent.StreamDelta{contentDeltas(first), contentDeltas(second)}}
	f := textDialogFixture(t, chat)
	convID := openDialog(t, f, "shop")
	defer f.food.CloseVoiceDialog(f.owner, convID)
	ctx := context.Background()
	var events []food.VoiceDialogEvent
	emit := func(e food.VoiceDialogEvent) { events = append(events, e) }
	if err := f.food.VoiceDialogText(ctx, f.owner, convID, "надо купить молоко", emit); err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	old := findDialogProposal(events)
	if old == nil {
		t.Fatal("first turn created no proposal")
	}
	events = nil
	if err := f.food.VoiceDialogText(ctx, f.owner, convID, "нет, убери молоко и добавь хлеб", emit); err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	req := chat.request(1)
	var pendingNote string
	for _, m := range req.Messages {
		if strings.Contains(m.Content, "непринятые предложения") {
			pendingNote = m.Content
		}
	}
	if !strings.Contains(pendingNote, old.ID) || !strings.Contains(pendingNote, "молоко") {
		t.Errorf("turn 2 model request lacks pending proposal context: %q", pendingNote)
	}
	storedOld, err := f.food.GetProposal(ctx, f.owner, f.space, old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if storedOld.Status != "rejected" {
		t.Errorf("superseded proposal status = %q, want rejected", storedOld.Status)
	}
	var newProposal *food.Proposal
	sawResolved := false
	for _, e := range events {
		if e.Type == food.EventCustom && e.Name == food.CustomProposalResolved {
			if v, ok := e.Value.(map[string]any); ok && v["proposal_id"] == old.ID && v["status"] == "superseded" {
				sawResolved = true
			}
		}
		if e.Type == food.EventCustom && e.Name == food.CustomProposal {
			p := e.Value.(food.Proposal)
			newProposal = &p
		}
	}
	if !sawResolved {
		t.Errorf("events %v lack proposal_resolved(superseded) for the old card", eventTypes(events))
	}
	if newProposal == nil || newProposal.ID == old.ID || len(newProposal.Ops) != 1 || newProposal.Ops[0].Name == nil || *newProposal.Ops[0].Name != "хлеб" {
		t.Fatalf("new proposal = %+v, want хлеб", newProposal)
	}
	var pending int
	if err := f.st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM food_proposals WHERE status = 'pending'`).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != 1 {
		t.Errorf("pending proposals = %d, want 1 (the corrected card)", pending)
	}
}
