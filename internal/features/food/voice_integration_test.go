package food_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// TestVoiceHomeUpsertAndBuy covers the home screen: "кончилось" marks the
// at-home row out and adds a shopping line in one request.
func TestVoiceHomeUpsertAndBuy(t *testing.T) {
	stt, chat := &fakeSTT{}, &fakeChat{}
	f := voiceFixture(t, stt, chat)
	chat.Configure(voiceAnswer(t, "Записала: молоко кончилось.",
		[]food.ProposalOp{
			{Op: food.OpPantryUpsert, Name: pStr("молоко"), Level: pStr("out"), Location: pStr("fridge")},
			{Op: food.OpShopAdd, Week: pStr(f.monday), Name: pStr("молоко")},
		},
		[]food.ProposalMemory{{Text: "Молоко дома не держится", Tags: []string{"staple"}}}))
	ctx := context.Background()

	out, err := f.food.Voice(ctx, f.owner, f.space, food.VoiceInput{Text: "кончилось молоко", Screen: "home", Week: f.monday})
	if err != nil {
		t.Fatalf("Voice: %v", err)
	}
	if out.Transcript != "кончилось молоко" {
		t.Errorf("transcript = %q, want the sent text", out.Transcript)
	}
	if stt.Calls() != 0 {
		t.Errorf("STT calls = %d, want 0: text skips recognition", stt.Calls())
	}
	if out.Proposal == nil {
		t.Fatal("no proposal stored")
	}
	p := out.Proposal
	if p.Source != "voice" || p.Screen == nil || *p.Screen != "home" {
		t.Errorf("proposal = %+v, want source voice on home", p)
	}
	if p.Transcript == nil || *p.Transcript != "кончилось молоко" {
		t.Errorf("transcript = %v, want the text", p.Transcript)
	}
	if p.Explanation != "Записала: молоко кончилось." {
		t.Errorf("explanation = %q", p.Explanation)
	}
	if len(p.Ops) != 2 || len(p.Memories) != 1 {
		t.Errorf("ops = %d, memories = %d, want 2 and 1", len(p.Ops), len(p.Memories))
	}
	if rateCount(t, f, f.owner) != 1 {
		t.Errorf("rate events != 1: the attempt is counted")
	}
	// Applying stores both rows.
	if _, err := f.food.ApplyProposal(ctx, f.owner, f.space, p.ID, nil); err != nil {
		t.Fatalf("apply: %v", err)
	}
}

// TestVoiceWeekPlanSet covers the week screen: swapping a dinner for a fast
// dish with a reason remembered as a note.
func TestVoiceWeekPlanSet(t *testing.T) {
	stt, chat := &fakeSTT{}, &fakeChat{}
	f := voiceFixture(t, stt, chat)
	chat.Configure(voiceAnswer(t, "Поставила гречку на пятницу.",
		[]food.ProposalOp{
			{Op: food.OpPlanSet, Day: pStr(f.monday), Slot: pStr("dinner"), RecipeID: pStr(f.recipe)},
		},
		[]food.ProposalMemory{{Text: "жирно", Tags: []string{"fatty"}}}))
	ctx := context.Background()

	out, err := f.food.Voice(ctx, f.owner, f.space, food.VoiceInput{Text: "замени пятницу на быстрое", Screen: "week", Week: f.monday})
	if err != nil {
		t.Fatalf("Voice: %v", err)
	}
	if out.Proposal == nil || len(out.Proposal.Ops) != 1 {
		t.Fatalf("proposal = %+v, want one op", out.Proposal)
	}
	if out.Proposal.Ops[0].Op != food.OpPlanSet {
		t.Errorf("op = %q, want plan.set", out.Proposal.Ops[0].Op)
	}
}

// TestVoiceShopPlanClear covers the shopping screen: removing minced meat
// also drops the meatball dinner from the plan in one request.
func TestVoiceShopPlanClear(t *testing.T) {
	stt, chat := &fakeSTT{}, &fakeChat{}
	f := voiceFixture(t, stt, chat)
	ctx := context.Background()
	if _, err := f.food.SetPlanSlot(ctx, f.owner, f.space, f.monday, "dinner", f.recipe, nil, nil, false, nil); err != nil {
		t.Fatalf("set slot: %v", err)
	}
	chat.Configure(voiceAnswer(t, "Убрала фарш и тефтели.",
		[]food.ProposalOp{
			{Op: food.OpPlanClear, Day: pStr(f.monday), Slot: pStr("dinner"), ExpectRecipeID: pStr(f.recipe)},
			{Op: food.OpShopAdd, Week: pStr(f.monday), Name: pStr("фарш")},
		}, nil))

	out, err := f.food.Voice(ctx, f.owner, f.space, food.VoiceInput{Text: "фарш убери, тефтели не будем", Screen: "shop", Week: f.monday})
	if err != nil {
		t.Fatalf("Voice: %v", err)
	}
	if out.Proposal == nil || len(out.Proposal.Ops) != 2 {
		t.Fatalf("proposal = %+v, want two ops", out.Proposal)
	}
}

// TestVoiceAudioTranscribes covers the audio path: STT runs, its text is the
// transcript, and the audio itself is stored nowhere.
func TestVoiceAudioTranscribes(t *testing.T) {
	stt, chat := &fakeSTT{}, &fakeChat{}
	f := voiceFixture(t, stt, chat)
	chat.Configure(voiceReplyOnly(t, "Поняла."))
	ctx := context.Background()

	audio := []byte("fake-audio-bytes-voice-f9-3")
	chat.Configure(voiceAnswer(t, "Записала.",
		[]food.ProposalOp{{Op: food.OpShopAdd, Week: pStr(f.monday), Name: pStr("молоко")}}, nil))
	out, err := f.food.Voice(ctx, f.owner, f.space, food.VoiceInput{Audio: audio, Mime: "audio/webm", Screen: "home", Week: f.monday})
	if err != nil {
		t.Fatalf("Voice: %v", err)
	}
	if stt.Calls() != 1 {
		t.Fatalf("STT calls = %d, want 1", stt.Calls())
	}
	if out.Transcript != "кончилось молоко" || out.Proposal == nil {
		t.Errorf("outcome = %+v, want transcript and a proposal", out)
	}
	// The transcript is stored, the audio itself nowhere: no column of the
	// stored row may contain the recorded bytes.
	var stored string
	if err := f.st.Pool().QueryRow(ctx, `SELECT transcript || '|' || ops::text || '|' || memories::text FROM food_proposals WHERE workspace_id = $1`, f.space).Scan(&stored); err != nil {
		t.Fatalf("read proposal: %v", err)
	}
	if strings.Contains(stored, "fake-audio-bytes") {
		t.Error("recorded audio reached the database")
	}
	if !strings.Contains(stored, "кончилось молоко") {
		t.Errorf("stored = %q, want the transcript", stored)
	}
}

// TestVoiceReplyOnly covers empty ops and memories: no proposal is created.
func TestVoiceReplyOnly(t *testing.T) {
	stt, chat := &fakeSTT{}, &fakeChat{}
	f := voiceFixture(t, stt, chat)
	chat.Configure(voiceReplyOnly(t, "Чем заменить сметану? Возьми йогурт."))
	ctx := context.Background()

	out, err := f.food.Voice(ctx, f.owner, f.space, food.VoiceInput{Text: "чем заменить сметану", Screen: "cook", Week: f.monday, RecipeID: f.recipe})
	if err != nil {
		t.Fatalf("Voice: %v", err)
	}
	if out.Proposal != nil {
		t.Errorf("proposal = %+v, want none", out.Proposal)
	}
	if out.Reply == "" {
		t.Error("reply is empty")
	}
	if proposalCount(t, f) != 0 {
		t.Error("a bare reply stored a proposal")
	}
}

// TestVoiceRetriesOnceWithTheReason: a rejected first answer is resent with
// the validation reason and the corrected answer is what gets stored.
func TestVoiceRetriesOnceWithTheReason(t *testing.T) {
	stt, chat := &fakeSTT{}, &fakeChat{}
	f := voiceFixture(t, stt, chat)
	bad := `{"reply":"Добавила.","ops":[{"op":"shop.add","name":"молоко"}]}`
	good := `{"reply":"Добавила молоко.","ops":[{"op":"shop.add","week":"` + f.monday + `","name":"молоко"}]}`
	chat.Configure(agent.ChatResponse{Content: good})
	chat.answers = []agent.ChatResponse{{Content: bad}}
	ctx := context.Background()

	out, err := f.food.Voice(ctx, f.owner, f.space, food.VoiceInput{Text: "добавь молоко в покупки", Screen: "shop", Week: f.monday})
	if err != nil {
		t.Fatalf("Voice: %v", err)
	}
	if out.Proposal == nil {
		t.Fatalf("proposal = nil, want the corrected answer stored; reply %q", out.Reply)
	}
	if chat.Calls() != 2 {
		t.Fatalf("agent calls = %d, want 2 (initial + correction)", chat.Calls())
	}
	last := chat.lastUserMessage()
	if !strings.Contains(last, "нужны week и name") {
		t.Fatalf("correction prompt = %q, want the validation reason", last)
	}
}

// TestVoiceLimits covers the 30-per-hour cap and the single-flight lock.
func TestVoiceLimits(t *testing.T) {
	stt, chat := &fakeSTT{}, &fakeChat{}
	f := voiceFixture(t, stt, chat)
	chat.Configure(voiceReplyOnly(t, "Ок."))
	ctx := context.Background()
	in := food.VoiceInput{Text: "привет", Screen: "home", Week: f.monday}

	for i := 0; i < food.VoiceMaxAttemptsPerHour; i++ {
		if _, err := f.food.Voice(ctx, f.owner, f.space, in); err != nil {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	if code := voiceErrCode(t, mustVoiceErr(f.food.Voice(ctx, f.owner, f.space, in))); code != food.VoiceRateLimit {
		t.Errorf("31st attempt = %q, want rate_limited", code)
	}
	// Another member still has their own quota.
	if _, err := f.food.Voice(ctx, f.member, f.space, in); err != nil {
		t.Errorf("other member: %v, want no error", err)
	}
}

func mustVoiceErr(_ food.VoiceOutcome, err error) error { return err }

// TestVoiceConcurrentSecondIsLimited holds the first request inside STT and
// requires the second simultaneous one to answer rate_limited.
func TestVoiceConcurrentSecondIsLimited(t *testing.T) {
	stt := &fakeSTT{block: make(chan struct{}), entered: make(chan struct{})}
	chat := &fakeChat{}
	f := voiceFixture(t, stt, chat)
	chat.Configure(voiceReplyOnly(t, "Ок."))
	ctx := context.Background()
	in := food.VoiceInput{Audio: []byte("audio"), Mime: "audio/webm", Screen: "home", Week: f.monday}

	first := make(chan error, 1)
	go func() {
		_, err := f.food.Voice(ctx, f.owner, f.space, in)
		first <- err
	}()
	select {
	case <-stt.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("first request never reached STT")
	}
	if code := voiceErrCode(t, mustVoiceErr(f.food.Voice(ctx, f.owner, f.space, in))); code != food.VoiceRateLimit {
		t.Errorf("concurrent attempt = %q, want rate_limited", code)
	}
	close(stt.block)
	select {
	case err := <-first:
		if err != nil {
			t.Errorf("first request: %v, want no error", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("first request never finished")
	}
}

// TestVoiceTooLong rejects oversized audio without counting an attempt.
func TestVoiceTooLong(t *testing.T) {
	stt, chat := &fakeSTT{}, &fakeChat{}
	f := voiceFixture(t, stt, chat)
	ctx := context.Background()

	audio := make([]byte, food.VoiceMaxAudioBytes+1)
	if code := voiceErrCode(t, mustVoiceErr(f.food.Voice(ctx, f.owner, f.space, food.VoiceInput{Audio: audio}))); code != food.VoiceTooLong {
		t.Errorf("oversized audio = %q, want too_long", code)
	}
	if rateCount(t, f, f.owner) != 0 {
		t.Error("a rejected request counted against the limit")
	}
	if stt.Calls() != 0 {
		t.Error("STT ran for oversized audio")
	}
}

// TestVoiceDisabled answers voice_disabled when no endpoints are wired.
func TestVoiceDisabled(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	if code := voiceErrCode(t, mustVoiceErr(f.food.Voice(ctx, f.owner, f.space, food.VoiceInput{Text: "привет"}))); code != food.VoiceDisabled {
		t.Errorf("unconfigured = %q, want voice_disabled", code)
	}
	if proposalCount(t, f) != 0 || rateCount(t, f, f.owner) != 0 {
		t.Error("a disabled request wrote something")
	}
}

// TestVoiceFailures maps endpoint problems to codes, writes nothing, and
// leaves the rest of the module working.
func TestVoiceFailures(t *testing.T) {
	ctx := context.Background()

	t.Run("stt", func(t *testing.T) {
		stt, chat := &fakeSTT{}, &fakeChat{}
		f := voiceFixture(t, stt, chat)
		stt.Configure("")
		stt.err = errors.New("boom")
		chat.Configure(voiceReplyOnly(t, "не дойдёт"))
		if code := voiceErrCode(t, mustVoiceErr(f.food.Voice(ctx, f.owner, f.space, food.VoiceInput{Audio: []byte("a"), Screen: "home", Week: f.monday}))); code != food.VoiceSTTFailed {
			t.Errorf("code = %q, want stt_failed", code)
		}
		afterFailureModuleWorks(t, f)
	})

	t.Run("agent", func(t *testing.T) {
		stt, chat := &fakeSTT{}, &fakeChat{}
		f := voiceFixture(t, stt, chat)
		chat.Configure(agent.ChatResponse{})
		chat.err = errors.New("boom")
		if code := voiceErrCode(t, mustVoiceErr(f.food.Voice(ctx, f.owner, f.space, food.VoiceInput{Text: "привет", Week: f.monday}))); code != food.VoiceAgentFail {
			t.Errorf("code = %q, want agent_failed", code)
		}
		afterFailureModuleWorks(t, f)
	})

	t.Run("garbage answer", func(t *testing.T) {
		for name, answer := range map[string]agent.ChatResponse{
			"no tool call":   {},
			"wrong tool":     {ToolCalls: []agent.ToolCall{{Name: "cook_dinner", Arguments: json.RawMessage(`{}`)}}},
			"bad json":       {ToolCalls: []agent.ToolCall{{Name: "submit_proposal", Arguments: json.RawMessage(`{oops`)}}},
			"unknown field":  {ToolCalls: []agent.ToolCall{{Name: "submit_proposal", Arguments: json.RawMessage(`{"reply":"x","frobnicate":1}`)}}},
			"unknown op":     {ToolCalls: []agent.ToolCall{{Name: "submit_proposal", Arguments: json.RawMessage(`{"reply":"x","ops":[{"op":"plan.fly"}]}`)}}},
			"empty verdict":  {ToolCalls: []agent.ToolCall{{Name: "submit_proposal", Arguments: json.RawMessage(`{"reply":"","ops":[],"memories":[]}`)}}},
			"foreign recipe": {ToolCalls: []agent.ToolCall{{Name: "submit_proposal", Arguments: json.RawMessage(`{"reply":"x","ops":[{"op":"plan.set","day":"2026-12-14","slot":"dinner","recipe_id":"00000000-0000-0000-0000-000000000000"}]}`)}}},
		} {
			stt, chat := &fakeSTT{}, &fakeChat{}
			f := voiceFixture(t, stt, chat)
			chat.Configure(answer)
			before := proposalCount(t, f)
			if code := voiceErrCode(t, mustVoiceErr(f.food.Voice(ctx, f.owner, f.space, food.VoiceInput{Text: "мусор", Week: f.monday}))); code != food.VoiceAgentDis {
				t.Errorf("%s: code = %q, want agent_invalid", name, code)
			}
			if got := proposalCount(t, f); got != before {
				t.Errorf("%s: proposals %d -> %d, want nothing written", name, before, got)
			}
		}
	})
}

func afterFailureModuleWorks(t *testing.T, f *proposalFixture) {
	t.Helper()
	ctx := context.Background()
	if _, err := f.food.Prefs(ctx, f.owner, f.space); err != nil {
		t.Errorf("Prefs after failure: %v", err)
	}
	if _, err := f.food.ShoppingList(ctx, f.owner, f.space, f.monday); err != nil {
		t.Errorf("ShoppingList after failure: %v", err)
	}
	if _, err := f.food.ListProposals(ctx, f.owner, f.space, "pending"); err != nil {
		t.Errorf("ListProposals after failure: %v", err)
	}
}

// TestVoiceUnsafeRecipe rejects an allergen-unsafe dish with agent_invalid
// and writes nothing.
func TestVoiceUnsafeRecipe(t *testing.T) {
	stt, chat := &fakeSTT{}, &fakeChat{}
	f := voiceFixture(t, stt, chat)
	ctx := context.Background()
	f.exec(t, `INSERT INTO food_recipes (source, source_id, title, servings, dish_type, cuisine, allergens, all_matched) VALUES ('manual', 'milky', 'Каша на молоке', 2, 'porridge', 'russian', '{milk}', true)`)
	var milky string
	if err := f.st.Pool().QueryRow(ctx, `SELECT id::text FROM food_recipes WHERE title = 'Каша на молоке'`).Scan(&milky); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, raw, qty, unit, grams) VALUES ($1, 1, 'молоко 200 мл', 200, 'ml', 200)`, milky)
	f.exec(t, `INSERT INTO food_member_prefs (workspace_id, user_id, allergens) VALUES ($1, $2, '{milk}')`, f.space, f.owner)
	chat.Configure(voiceAnswer(t, "Поставила кашу.",
		[]food.ProposalOp{{Op: food.OpPlanSet, Day: pStr(f.monday), Slot: pStr("breakfast"), RecipeID: pStr(milky)}}, nil))

	if code := voiceErrCode(t, mustVoiceErr(f.food.Voice(ctx, f.owner, f.space, food.VoiceInput{Text: "кашу на завтрак", Screen: "week", Week: f.monday}))); code != food.VoiceAgentDis {
		t.Errorf("code = %q, want agent_invalid", code)
	}
	if proposalCount(t, f) != 0 {
		t.Error("an unsafe proposal was stored")
	}
}

// TestVoiceInputValidation rejects malformed requests without an attempt.
func TestVoiceInputValidation(t *testing.T) {
	stt, chat := &fakeSTT{}, &fakeChat{}
	f := voiceFixture(t, stt, chat)
	ctx := context.Background()
	bad := []food.VoiceInput{
		{},                                 // neither audio nor text
		{Audio: []byte("a"), Text: "both"}, // both at once
		{Text: "x", Screen: "fridge"},      // unknown screen
		{Text: "x", Week: "2026-12-15"},    // not a Monday
		{Text: strings.Repeat("ы", food.VoiceMaxTextRunes+1)}, // text too long
	}
	for i, in := range bad {
		var verr *food.ValidationError
		if _, err := f.food.Voice(ctx, f.owner, f.space, in); !errors.As(err, &verr) {
			t.Errorf("case %d: err = %v, want a validation error", i, err)
		}
		if rateCount(t, f, f.owner) != 0 {
			t.Errorf("case %d: counted an attempt", i)
		}
	}
	// A foreign space looks unknown.
	if _, err := f.food.Voice(ctx, f.owner, "00000000-0000-0000-0000-000000000000", food.VoiceInput{Text: "x"}); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("foreign space: err = %v, want ErrNotFound", err)
	}
}

// TestVoicePendingCap answers rate_limited past 20 pending proposals.
func TestVoicePendingCap(t *testing.T) {
	stt, chat := &fakeSTT{}, &fakeChat{}
	f := voiceFixture(t, stt, chat)
	ctx := context.Background()
	chat.Configure(voiceReplyOnly(t, "Ок."))
	op := food.ProposalOp{Op: food.OpShopAdd, Week: pStr(f.monday), Name: pStr("хлеб")}
	for i := 0; i < food.MaxPendingProposals; i++ {
		if _, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{Source: "mcp", Explanation: "x", Ops: []food.ProposalOp{op}}); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}
	if code := voiceErrCode(t, mustVoiceErr(f.food.Voice(ctx, f.owner, f.space, food.VoiceInput{Text: "хлеба", Week: f.monday}))); code != food.VoiceRateLimit {
		t.Errorf("code = %q, want rate_limited", code)
	}
	if proposalCount(t, f) != food.MaxPendingProposals {
		t.Error("the capped request stored a proposal")
	}
}

// TestVoiceSnapshotPrivacy keeps other members' notes and every notify out
// of the agent context while the speaker's own notes travel.
func TestVoiceSnapshotPrivacy(t *testing.T) {
	stt, chat := &fakeSTT{}, &fakeChat{}
	f := voiceFixture(t, stt, chat)
	ctx := context.Background()
	f.exec(t, `INSERT INTO food_member_prefs (workspace_id, user_id, notes, notify) VALUES ($1, $2,
		'[{"id":"n1","text":"своя заметка","tags":["fatty"],"source":"ui","at":"2026-12-13T00:00:00Z"}]',
		'{"weekly":true,"weekly_at":"sun 18:00","morning":true,"morning_at":"08:00"}')`, f.space, f.owner)
	f.exec(t, `INSERT INTO food_member_prefs (workspace_id, user_id, notes, notify) VALUES ($1, $2,
		'[{"id":"n2","text":"чужая тайна","tags":[],"source":"ui","at":"2026-12-13T00:00:00Z"}]',
		'{"weekly":true,"weekly_at":"sun 18:00","morning":true,"morning_at":"08:00"}')`, f.space, f.member)
	chat.Configure(voiceReplyOnly(t, "Ок."))

	if _, err := f.food.Voice(ctx, f.owner, f.space, food.VoiceInput{Text: "привет", Week: f.monday}); err != nil {
		t.Fatalf("Voice: %v", err)
	}
	sent := chat.lastUserMessage()
	snapshot := sent[strings.Index(sent, "Контекст:\n")+len("Контекст:\n"):]
	var decoded map[string]any
	if err := json.Unmarshal([]byte(snapshot), &decoded); err != nil {
		t.Fatalf("snapshot is not JSON: %v", err)
	}
	if strings.Contains(snapshot, "чужая тайна") {
		t.Error("another member's note reached the agent")
	}
	if strings.Contains(snapshot, "notify") {
		t.Error("notification settings reached the agent")
	}
	mine, _ := decoded["mine"].(map[string]any)
	notes, _ := mine["notes"].([]any)
	if len(notes) != 1 {
		t.Fatalf("own notes = %v, want one", mine["notes"])
	}
	if notes[0].(map[string]any)["text"] != "своя заметка" {
		t.Errorf("own note = %v, want it verbatim", notes[0])
	}
}

// TestVoiceTimeouts wires real clients with tiny timeouts against slow
// endpoints: a hanging STT or agent surfaces as the matching voice code.
func TestVoiceTimeouts(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer slow.Close()
	quickSTT := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "привет"})
	}))
	defer quickSTT.Close()
	ctx := context.Background()

	t.Run("stt", func(t *testing.T) {
		f := newProposalFixture(t)
		f.food = food.New(f.st, f.workspaces, food.WithVoice(
			agent.NewSTT(agent.Config{BaseURL: slow.URL, Model: "m", Timeout: 50 * time.Millisecond}),
			agent.NewChat(agent.Config{BaseURL: slow.URL, Model: "m", Timeout: 5 * time.Second}),
		))
		if code := voiceErrCode(t, mustVoiceErr(f.food.Voice(ctx, f.owner, f.space, food.VoiceInput{Audio: []byte("a"), Week: f.monday}))); code != food.VoiceSTTFailed {
			t.Errorf("code = %q, want stt_failed", code)
		}
	})
	t.Run("agent", func(t *testing.T) {
		f := newProposalFixture(t)
		f.food = food.New(f.st, f.workspaces, food.WithVoice(
			agent.NewSTT(agent.Config{BaseURL: quickSTT.URL, Model: "m", Timeout: 5 * time.Second}),
			agent.NewChat(agent.Config{BaseURL: slow.URL, Model: "m", Timeout: 50 * time.Millisecond}),
		))
		if code := voiceErrCode(t, mustVoiceErr(f.food.Voice(ctx, f.owner, f.space, food.VoiceInput{Text: "привет", Week: f.monday}))); code != food.VoiceAgentFail {
			t.Errorf("code = %q, want agent_failed", code)
		}
	})
}
func TestVoiceRateCleanup(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	uid, err := workspace.ParseID(f.owner)
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO food_rate_events (user_id, kind, at) VALUES ($1, 'voice', now() - interval '25 hours')`, uid)
	f.exec(t, `INSERT INTO food_rate_events (user_id, kind, at) VALUES ($1, 'voice', now() - interval '23 hours')`, uid)
	f.exec(t, `INSERT INTO food_rate_events (user_id, kind, at) VALUES ($1, 'import', now() - interval '25 hours')`, uid)
	n, err := food.CleanupRateEvents(ctx, f.st, time.Now())
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if n != 2 {
		t.Errorf("deleted = %d, want 2 (both stale kinds)", n)
	}
	var left int
	if err := f.st.Pool().QueryRow(ctx, `SELECT count(*) FROM food_rate_events`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 1 {
		t.Errorf("left = %d, want the fresh row", left)
	}
}
