package food

// Voice requests (docs/food/DESIGN.md section 7, story F9-3): recorded audio
// or a corrected transcript goes through STT and the agent, and the validated
// answer becomes a pending proposal of the speaker. Nothing is written before
// the agent answer passes the same strict validation as any other proposal:
// garbage from the model is rejected and nothing is stored.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/features/food/suggest"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Voice error codes travel to the client as SSE `error {code}` events
// (DESIGN section 7).
const (
	VoiceDisabled  = "voice_disabled"
	VoiceSTTFailed = "stt_failed"
	VoiceAgentFail = "agent_failed"
	VoiceAgentDis  = "agent_invalid"
	VoiceTooLong   = "too_long"
	VoiceRateLimit = "rate_limited"
)

// Voice limits (DESIGN section 7).
const (
	// VoiceMaxAudioBytes caps the decoded audio (60 seconds, 2 MB).
	VoiceMaxAudioBytes = 2 << 20
	// VoiceMaxTextRunes caps a corrected transcript sent instead of audio.
	VoiceMaxTextRunes = 1000
	// VoiceMaxAttemptsPerHour caps voice attempts of one user.
	VoiceMaxAttemptsPerHour = 30
	// VoiceSnapshotTokenBudget caps the context snapshot sent to the agent.
	// Tokens are estimated as characters / 4.
	VoiceSnapshotTokenBudget = 12000
	// VoiceRateRetention is how long attempt counters live; the cleanup job
	// owned by this story deletes older rows.
	VoiceRateRetention = 24 * time.Hour
	// VoiceRateCleanupInterval is how often the cleanup job runs.
	VoiceRateCleanupInterval = time.Hour
)

// lockKeyRateEvents is the advisory lock key of the rate-events cleanup job
// within LockClassFood.
const lockKeyRateEvents int32 = 4

// VoiceError is a voice failure the client shows as an `error {code}` event.
// Anything else is an internal failure (HTTP 500).
type VoiceError struct {
	// Code is one of the Voice* constants above.
	Code string
}

func (e *VoiceError) Error() string { return "food voice: " + e.Code }

func voiceErr(code string) *VoiceError { return &VoiceError{Code: code} }

// Voice screens the request may come from.
const (
	VoiceScreenHome    = "home"
	VoiceScreenWeek    = "week"
	VoiceScreenShop    = "shop"
	VoiceScreenCook    = "cook"
	VoiceScreenCatalog = "catalog"
	// VoiceScreenChat is a voice message sent to the messenger bot: there is
	// no visible screen, the intent is inferred from the wording.
	VoiceScreenChat = "chat"
	// Assistant screens of the other WebApp modules. Each uses its own
	// workspace app and the MCP-backed module tools instead of food tools.
	VoiceScreenReminders = "reminders"
	VoiceScreenCraft     = "craft"
	VoiceScreenProfile   = "profile"
)

// voiceTranscriber is the STT endpoint; *agent.STT implements it, tests
// inject fakes.
type voiceTranscriber interface {
	Transcribe(ctx context.Context, audio []byte, mimeType string) (string, error)
	Configured() bool
}

// voiceAgent is the chat endpoint; *agent.Chat implements it, tests inject
// fakes.
type voiceAgent interface {
	Complete(ctx context.Context, r agent.ChatRequest) (agent.ChatResponse, error)
	Configured() bool
}

// WithVoice wires the STT and chat clients of voice requests. Without it
// every request answers voice_disabled.
func WithVoice(stt voiceTranscriber, chat voiceAgent) Option {
	return func(s *Service) {
		s.voiceSTT = stt
		s.voiceChat = chat
	}
}

// voiceLock serialises the requests of one user: the second concurrent
// request answers rate_limited. The default holds a session-level advisory
// lock on the hash of the user id (a 32-bit collision answering rate_limited
// is the accepted risk of DESIGN section 7); tests inject fakes.
func defaultVoiceLock(st *store.Store) func(ctx context.Context, userID string) (release func(), ok bool, err error) {
	return func(ctx context.Context, userID string) (func(), bool, error) {
		h := fnv.New32a()
		_, _ = h.Write([]byte(userID))
		return st.TryAdvisoryLock(ctx, LockClassFood, int32(h.Sum32()))
	}
}

// WithVoiceLock overrides the per-user serialisation (tests).
func WithVoiceLock(lock func(ctx context.Context, userID string) (release func(), ok bool, err error)) Option {
	return func(s *Service) {
		s.voiceLock = lock
	}
}

// VoiceInput is one voice request: either decoded audio or a corrected
// transcript, plus the screen context the speaker sees.
type VoiceInput struct {
	// Audio is the decoded recording; Mime is its type (audio/webm, ...).
	Audio []byte
	Mime  string
	// Text is a corrected transcript instead of audio; STT is skipped.
	Text string
	// Screen is home, week, shop or cook (empty reads as home).
	Screen string
	// Week is the Monday on the screen (empty reads as the current week).
	Week string
	// RecipeID and Step point at the open recipe step (cook mode).
	RecipeID string
	Step     *int
}

// VoiceOutcome is a handled voice request: the transcript every caller gets,
// plus either the stored proposal or a bare reply when the agent changed
// nothing.
type VoiceOutcome struct {
	Transcript string
	Proposal   *Proposal
	Reply      string
}

// Voice handles one voice request: rate limit and serialisation, STT, the
// agent call with a context snapshot, strict validation of the answer and,
// unless the agent changed nothing, a pending proposal via CreateProposal
// (F9-2 validates every operation again, including allergen safety, before
// anything is written).
func (s *Service) Voice(ctx context.Context, userID, workspaceID string, in VoiceInput) (VoiceOutcome, error) {
	screen := strings.TrimSpace(in.Screen)
	if screen == "" {
		screen = VoiceScreenHome
	}
	switch screen {
	case VoiceScreenHome, VoiceScreenWeek, VoiceScreenShop, VoiceScreenCook, VoiceScreenCatalog, VoiceScreenChat:
	default:
		return VoiceOutcome{}, invalid("Неизвестный экран «%s».", in.Screen)
	}
	if len(in.Audio) > 0 && strings.TrimSpace(in.Text) != "" {
		return VoiceOutcome{}, invalid("Нужно что-то одно: аудио или текст.")
	}
	if len(in.Audio) == 0 && strings.TrimSpace(in.Text) == "" {
		return VoiceOutcome{}, invalid("Нет ни аудио, ни текста.")
	}
	if len(in.Audio) > VoiceMaxAudioBytes {
		return VoiceOutcome{}, voiceErr(VoiceTooLong)
	}
	text := strings.TrimSpace(in.Text)
	if n := len([]rune(text)); n > VoiceMaxTextRunes {
		return VoiceOutcome{}, invalid("Текст не длиннее %d символов.", VoiceMaxTextRunes)
	}
	week := strings.TrimSpace(in.Week)
	if week != "" {
		monday, err := parsePlanDay(week)
		if err != nil {
			return VoiceOutcome{}, err
		}
		if monday.Weekday() != time.Monday {
			return VoiceOutcome{}, invalid("Неделя должна начинаться с понедельника.")
		}
	}
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return VoiceOutcome{}, err
	}
	if s.voiceSTT == nil || s.voiceChat == nil || !s.voiceSTT.Configured() || !s.voiceChat.Configured() {
		return VoiceOutcome{}, voiceErr(VoiceDisabled)
	}
	if week == "" {
		def, err := s.DefaultWeek(ctx, userID, workspaceID)
		if err != nil {
			return VoiceOutcome{}, err
		}
		week = def
	}

	release, err := s.voiceGate(ctx, userID, workspaceID)
	if err != nil {
		return VoiceOutcome{}, err
	}
	defer release()

	transcript := text
	if transcript == "" {
		got, err := s.voiceSTT.Transcribe(ctx, in.Audio, in.Mime)
		if err != nil {
			if errors.Is(err, agent.ErrAudioTooLong) {
				return VoiceOutcome{}, voiceErr(VoiceTooLong)
			}
			return VoiceOutcome{}, voiceErr(VoiceSTTFailed)
		}
		if strings.TrimSpace(got) == "" {
			return VoiceOutcome{}, voiceErr(VoiceSTTFailed)
		}
		transcript = strings.TrimSpace(got)
	}

	snapshot, err := s.voiceSnapshot(ctx, userID, workspaceID, screen, week, in.RecipeID)
	if err != nil {
		return VoiceOutcome{}, err
	}
	// JSON mode, not a tool call: the Hermes gateway does not pass client
	// OpenAI tools through (its agents only run server-side toolsets), so a
	// forced submit_proposal call never arrives there. The strict content
	// parse below accepts either a tool call (other endpoints) or JSON.
	answer, err := s.voiceChat.Complete(ctx, voiceAgentRequest(transcript, snapshot, nil, ""))
	if err != nil {
		return VoiceOutcome{}, voiceErr(VoiceAgentFail)
	}
	outcome, reason, err := s.storeVoiceProposalReason(ctx, userID, workspaceID, screen, transcript, answer)
	if reason == "" {
		return outcome, err
	}
	// One correction round: the model gets its rejected answer and the
	// validation reason back.
	corrected, cerr := s.voiceChat.Complete(ctx, voiceAgentRequest(transcript, snapshot, &answer, reason))
	if cerr != nil {
		return outcome, err
	}
	if out, _, verr := s.storeVoiceProposalReason(ctx, userID, workspaceID, screen, transcript, corrected); verr == nil {
		return out, nil
	} else if errors.As(verr, new(*VoiceError)) && errors.Is(verr, voiceErr(VoiceRateLimit)) {
		return VoiceOutcome{}, verr
	}
	return outcome, err
}

// voiceGate takes the per-user voice lock and applies the pending-proposal
// and hourly-attempt limits, recording the attempt. Shared by the one-shot
// and streaming voice flows.
func (s *Service) voiceGate(ctx context.Context, userID, workspaceID string) (func(), error) {
	return s.voiceGateMode(ctx, userID, workspaceID, true)
}

// voiceGateMode serialises and rate-limits voice turns. Food dialogs also
// check the food pending-proposal cap; the cross-module assistant screens
// have no food proposals or food workspace, so only the shared user lock and
// hourly attempt budget apply there.
func (s *Service) voiceGateMode(ctx context.Context, userID, workspaceID string, checkFoodProposals bool) (func(), error) {
	lock := s.voiceLock
	if lock == nil {
		lock = defaultVoiceLock(s.st)
	}
	release, ok, err := lock(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("take voice lock: %w", err)
	}
	if !ok {
		return nil, voiceErr(VoiceRateLimit)
	}
	uid, err := workspace.ParseID(userID)
	if err != nil {
		release()
		return nil, workspace.ErrNotFound
	}
	if checkFoodProposals {
		wid, err := workspace.ParseID(workspaceID)
		if err != nil {
			release()
			return nil, workspace.ErrNotFound
		}
		if n, err := s.st.Queries().CountFoodPendingByAuthor(ctx, db.CountFoodPendingByAuthorParams{WorkspaceID: wid, UserID: uid}); err != nil {
			release()
			return nil, fmt.Errorf("count pending proposals: %w", err)
		} else if n >= MaxPendingProposals {
			release()
			return nil, voiceErr(VoiceRateLimit)
		}
	}
	if n, err := s.st.Queries().CountFoodRateEventsSince(ctx, db.CountFoodRateEventsSinceParams{
		UserID: uid, Kind: "voice", At: s.now().Add(-time.Hour),
	}); err != nil {
		release()
		return nil, fmt.Errorf("count voice attempts: %w", err)
	} else if n >= VoiceMaxAttemptsPerHour {
		release()
		return nil, voiceErr(VoiceRateLimit)
	}
	if err := s.st.Queries().RecordFoodRateEvent(ctx, db.RecordFoodRateEventParams{UserID: uid, Kind: "voice"}); err != nil {
		release()
		return nil, fmt.Errorf("record voice attempt: %w", err)
	}
	return release, nil
}

// storeVoiceProposal strictly validates one agent answer and stores it as a
// pending proposal (or returns a bare reply). Shared by both voice flows:
// nothing is written when validation fails.
func (s *Service) storeVoiceProposal(ctx context.Context, userID, workspaceID, screen, transcript string, answer agent.ChatResponse) (VoiceOutcome, error) {
	out, _, err := s.storeVoiceProposalReason(ctx, userID, workspaceID, screen, transcript, answer)
	return out, err
}

// storeVoiceProposalReason is storeVoiceProposal plus the reason an answer
// was rejected as garbage (empty when it was not): the voice flows resend the
// reason to the model for one correction round.
func (s *Service) storeVoiceProposalReason(ctx context.Context, userID, workspaceID, screen, transcript string, answer agent.ChatResponse) (VoiceOutcome, string, error) {
	reply, ops, memories, err := parseVoiceAnswer(answer)
	if err != nil {
		return VoiceOutcome{}, err.Error(), voiceErr(VoiceAgentDis)
	}
	if len(ops) == 0 && len(memories) == 0 {
		if strings.TrimSpace(reply) == "" {
			return VoiceOutcome{}, "пустой ответ: нет ни reply, ни ops, ни memories", voiceErr(VoiceAgentDis)
		}
		return VoiceOutcome{Transcript: transcript, Reply: reply}, "", nil
	}
	proposal, err := s.CreateProposal(ctx, userID, workspaceID, ProposalInput{
		Source: "voice", Screen: &screen, Transcript: &transcript,
		Explanation: reply, Ops: ops, Memories: memories,
	})
	if err != nil {
		var verr *ValidationError
		var uerr *UnsafeRecipeError
		var cerr *ConflictError
		switch {
		case errors.As(err, &verr), errors.As(err, &uerr), errors.As(err, &cerr):
			// The model answer failed validation: nothing was written.
			// A full pending list is a limit, not garbage.
			if errors.As(err, &verr) {
				if uid, uerr2 := workspace.ParseID(userID); uerr2 == nil {
					if wid, werr := workspace.ParseID(workspaceID); werr == nil {
						if n, cerr := s.st.Queries().CountFoodPendingByAuthor(ctx, db.CountFoodPendingByAuthorParams{WorkspaceID: wid, UserID: uid}); cerr == nil && n >= MaxPendingProposals {
							return VoiceOutcome{}, "", voiceErr(VoiceRateLimit)
						}
					}
				}
				return VoiceOutcome{}, verr.Message, voiceErr(VoiceAgentDis)
			}
			return VoiceOutcome{}, err.Error(), voiceErr(VoiceAgentDis)
		default:
			return VoiceOutcome{}, "", err
		}
	}
	return VoiceOutcome{Transcript: transcript, Proposal: &proposal, Reply: reply}, "", nil
}

// voiceAgentRequest builds the agent call; prev is the rejected answer of
// the first round with the reason, appended so the model corrects itself.
func voiceAgentRequest(transcript, snapshot string, prev *agent.ChatResponse, reason string) agent.ChatRequest {
	messages := []agent.Message{
		{Role: "system", Content: voiceSystemPrompt},
		{Role: "user", Content: "Просьба: " + transcript + "\n\nКонтекст:\n" + snapshot},
	}
	if prev != nil {
		content := prev.Content
		if r := []rune(content); len(r) > 4000 {
			content = string(r[:4000])
		}
		messages = append(messages,
			agent.Message{Role: "assistant", Content: content},
			agent.Message{Role: "user", Content: "Предыдущий ответ отклонён: " + reason + ". Исправь ошибку и верни только JSON по схеме."},
		)
	}
	return agent.ChatRequest{Messages: messages, JSONMode: true}
}

// voiceSystemPrompt bounds the agent: Russian answers, the fixed operation
// vocabulary, no leaving the module.
const voiceSystemPrompt = `Ты — помощник семьи по еде. Отвечай по-русски, коротко.
Разбери просьбу и ответь только JSON-объектом вида {"reply": "...", "ops": [...], "memories": [...]}: reply — короткий ответ человеку, ops — изменения, memories — что запомнить о вкусах говорящего. Не вызывай инструменты и не выполняй код — только этот JSON.
Правила:
- используй только перечисленные операции, ничего не выдумывай. Обязательные поля по операции (week и day — даты YYYY-MM-DD из контекста, week = понедельник недели):
  plan.set {day, slot, recipe_id}; plan.clear {day, slot};
  shop.add {week, name, qty?, unit?}; shop.set_qty {week, product_key, qty, unit?}; shop.hide {week, product_key};
  pantry.upsert {name, qty?, unit?}; pantry.level {pantry_id, level};
  feedback.set {recipe_id, stars};
  в ops клади только операции из этого списка, каждую с её обязательными полями;
- name — только название продукта, без количества, веса и упаковки: «Картофель», а не «Картофель 3шт» и не «Картофель 1кг». Количество — отдельным числом в qty (три → 3), единица — в unit: pcs для штук, g, kg, ml, l, tbsp, tsp, pack, bunch. Пример: «добавь три картофелины» → pantry.upsert {name:"Картофель", qty:3, unit:"pcs"}; «купи морковь 3 шт» → shop.add {week, name:"Морковь", qty:3, unit:"pcs"}. Не пиши количество в name и не ставь qty:1, если количество названо;
- pantry.upsert ищет строку по названию, pantry.level меняет уровень существующей строки по её id из контекста;
- «убери X из списка» — shop.hide с product_key из shopping; «X есть дома» — pantry.upsert {name: X, level: "have"}; «X куплено» — pantry.upsert {name: X, level: "have"} и shop.hide;
- «кончилось» — pantry.level out и shop.add; «надо купить» — только shop.add;
- причины «жирно», «долго», «остро», «не люблю продукт» — это memories, а не правки;
- planner_instructions в контексте (prefs) — пожелания семьи для подбора: учитывай их при выборе блюд, но не в ущерб аллергиям, «не ем» и лимитам времени;
- если просьба непонятна или ничего менять не надо — верни только reply без ops и memories.
Намерение выводи из поля screen контекста и формулировки:
- screen "home" (экран «Дома»): «у нас есть X», «кончилось X» — по умолчанию pantry-операции; вопрос «что приготовить из этого?» — ответь в reply по pantry и candidates из контекста, без ops, пока человек явно не попросит поставить блюдо;
- screen "shop" (экран «Купить»): «надо купить X» и количества — по умолчанию shop-операции;
- screen "week": вопросы и просьбы про план и готовку («что на ужин», «поставь суп в среду») — plan-операции, а когда спрашивают совета — варианты из candidates в reply;
- screen "catalog" и "cook": ответы про рецепты; feedback-операции — только когда прямо просят оценить или отметить;
- screen "chat" (голосовое сообщение боту): экрана нет, намерение определяй по формулировке («дома есть…», «купи…», «поставь…», «убери…»); если из фразы неясно, что менять, задай один короткий уточняющий вопрос в reply и верни пустые ops и memories;
- если намерение действительно неоднозначно — задай ОДИН короткий уточняющий вопрос в reply и верни пустые ops и memories: лучше переспросить, чем записать не то. Неоднозначность — не ошибка.`

// extractJSONObject returns the first {...} span of the model content
// (code fences and surrounding prose stripped), or "" when there is none.
func extractJSONObject(content string) string {
	s := strings.TrimSpace(content)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSpace(s)
	i := strings.Index(s, "{")
	j := strings.LastIndex(s, "}")
	if i < 0 || j <= i {
		return ""
	}
	return s[i : j+1]
}

// parseVoiceAnswer strictly decodes the model answer: either the legacy
// submit_proposal tool call (endpoints that pass client tools through) or,
// normally, a JSON object in the content (Hermes gateway drops client
// tools). Known top-level fields only, decodable operations. Any deviation
// is garbage: the caller answers agent_invalid and writes nothing.
func parseVoiceAnswer(answer agent.ChatResponse) (string, []ProposalOp, []ProposalMemory, error) {
	var args json.RawMessage
	found := false
	for _, tc := range answer.ToolCalls {
		if tc.Name != "submit_proposal" {
			continue
		}
		if found {
			return "", nil, nil, errors.New("food voice: two submit_proposal calls")
		}
		found = true
		args = tc.Arguments
	}
	if !found {
		args = json.RawMessage(extractJSONObject(answer.Content))
		if len(args) == 0 {
			return "", nil, nil, errors.New("food voice: no submit_proposal call")
		}
	}
	var decoded struct {
		Reply    string           `json:"reply"`
		Ops      []ProposalOp     `json:"ops"`
		Memories []ProposalMemory `json:"memories"`
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&decoded); err != nil {
		return "", nil, nil, fmt.Errorf("food voice: bad arguments: %w", err)
	}
	if decoded.Ops == nil {
		decoded.Ops = []ProposalOp{}
	}
	if decoded.Memories == nil {
		decoded.Memories = []ProposalMemory{}
	}
	return decoded.Reply, decoded.Ops, decoded.Memories, nil
}

// voiceSnapshot renders the context the agent reasons over: the week on the
// screen, the at-home rows, the shopping list, the speaker's preferences, the
// week comments and up to three planner candidates per slot of the week.
// Only the speaker's own notes travel; nobody else's notes and nobody's
// notification settings do (DESIGN section 7, privacy).
func (s *Service) voiceSnapshot(ctx context.Context, userID, workspaceID, screen, week, recipeID string) (string, error) {
	plan, err := s.WeekPlan(ctx, userID, workspaceID, week)
	if err != nil {
		return "", err
	}
	pantry, err := s.ListPantry(ctx, userID, workspaceID)
	if err != nil {
		return "", err
	}
	shopping, err := s.ShoppingList(ctx, userID, workspaceID, week)
	if err != nil {
		return "", err
	}
	prefs, err := s.Prefs(ctx, userID, workspaceID)
	if err != nil {
		return "", err
	}
	mine, err := s.MemberPrefs(ctx, userID, workspaceID)
	if err != nil {
		return "", err
	}
	comments, err := s.PlanComments(ctx, userID, workspaceID, week)
	if err != nil {
		return "", err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return "", workspace.ErrNotFound
	}
	diets, err := s.st.Queries().ListFoodMemberDiets(ctx, wid)
	if err != nil {
		return "", fmt.Errorf("list member diets: %w", err)
	}
	never, err := s.neverNames(ctx, diets)
	if err != nil {
		return "", err
	}
	snap := voiceContext{
		Screen: screen, Week: week, Speaker: voiceSpeaker(diets, userID),
		Plan: voicePlan(plan), Pantry: voicePantry(pantry),
		Shopping: voiceShopping(shopping), Prefs: snapPrefs(prefs),
		Mine: snapMine(mine), Comments: voiceComments(comments),
		Others: voiceOthers(diets, userID, never),
	}
	if recipeID != "" {
		snap.Recipe = &recipeID
	}
	snap.Candidates = s.voiceCandidates(ctx, userID, workspaceID, week, prefs, diets)
	return snap.render()
}

// voiceCandidates ranks up to three planner replacements per slot of the
// week, the same ranking the week planner offers. The candidate pool and the
// scoring inputs load once for the whole week: reloading them per slot cost
// tens of seconds on the full catalogue and dominated the voice latency.
func (s *Service) voiceCandidates(ctx context.Context, userID, workspaceID, week string, prefs Prefs, diets []db.ListFoodMemberDietsRow) []voiceSlotCandidates {
	monday, err := parsePlanDay(week)
	if err != nil {
		return nil
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return nil
	}
	q := s.st.Queries()
	p, cands, err := s.voiceCandidatePool(ctx, userID, workspaceID, wid, prefs, diets)
	if err != nil {
		return nil
	}
	weekRows, err := q.ListFoodPlanEntries(ctx, db.ListFoodPlanEntriesParams{
		WorkspaceID: wid,
		Day:         pgtype.Date{Time: monday, Valid: true},
		Day_2:       pgtype.Date{Time: monday.AddDate(0, 0, 6), Valid: true},
	})
	if err != nil {
		return nil
	}
	recentRows, err := q.ListSuggestRecentEntries(ctx, db.ListSuggestRecentEntriesParams{
		WorkspaceID: wid,
		Day:         pgtype.Date{Time: monday.AddDate(0, 0, -suggest.RepeatDays), Valid: true},
		Day_2:       pgtype.Date{Time: monday.AddDate(0, 0, 6+suggest.RepeatDays), Valid: true},
	})
	if err != nil {
		return nil
	}
	taken := map[string]bool{}
	excludeBySlot := map[[2]string]string{}
	for _, r := range weekRows {
		if !r.RecipeID.Valid {
			continue
		}
		group := workspace.FormatID(r.RecipeID)
		if i, ok := p.byID[r.RecipeID]; ok {
			group = cands[i].Group
		}
		taken[group] = true
		excludeBySlot[[2]string{formatPlanDay(r.Day.Time), r.Slot}] = group
	}
	recent := make([]suggest.Recent, 0, len(recentRows))
	for _, r := range recentRows {
		recent = append(recent, suggest.Recent{Group: workspace.FormatID(r.GroupID), Day: r.Day.Time})
	}
	seed := randomSeed()
	var out []voiceSlotCandidates
	for d := 0; d < 7; d++ {
		day := monday.AddDate(0, 0, d)
		for _, slot := range mealsOfDay(prefs, day) {
			ranked := suggest.Alternatives(cands, day, slot, slotLimit(day, slot, prefs), recent, taken,
				excludeBySlot[[2]string{formatPlanDay(day), slot}], prefs.CuisinesPrefer, prefs.CuisinesAvoid,
				effectiveFiberGoal(prefs, BalanceDefault), BalanceDefault, seed)
			items := make([]voiceCandidate, 0, len(ranked))
			for _, a := range ranked {
				if len(items) >= 3 {
					break
				}
				var totalMin *int
				if a.Candidate.TotalMin != nil {
					v := *a.Candidate.TotalMin
					totalMin = &v
				}
				items = append(items, voiceCandidate{RecipeID: a.Candidate.ID, Title: a.Candidate.Title, TotalMin: totalMin, Reasons: a.Reasons})
			}
			if len(items) > 0 {
				out = append(out, voiceSlotCandidates{Day: formatPlanDay(day), Slot: slot, Items: items})
			}
		}
	}
	return out
}

// CleanupRateEvents deletes attempt counters older than VoiceRateRetention
// and reports how many went. F9-3 owns the job (the import story F3-5 reuses
// it for kind = import).
func CleanupRateEvents(ctx context.Context, st *store.Store, now time.Time) (int64, error) {
	n, err := st.Queries().DeleteFoodRateEventsBefore(ctx, now.Add(-VoiceRateRetention))
	if err != nil {
		return 0, fmt.Errorf("delete rate events: %w", err)
	}
	return n, nil
}

type rateEventsJob struct {
	st     *store.Store
	logger *slog.Logger
}

func (j *rateEventsJob) Name() string { return "food.rate_events" }

// Run deletes old attempt counters once an hour. Only one replica passes at
// a time (advisory lock).
func (j *rateEventsJob) Run(ctx context.Context) error {
	ticker := time.NewTicker(VoiceRateCleanupInterval)
	defer ticker.Stop()
	for {
		if err := j.pass(ctx); err != nil && ctx.Err() == nil {
			j.logger.ErrorContext(ctx, "food rate events cleanup failed", slog.String("error", err.Error()))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (j *rateEventsJob) pass(ctx context.Context) error {
	release, ok, err := j.st.TryAdvisoryLock(ctx, LockClassFood, lockKeyRateEvents)
	if err != nil || !ok {
		return err
	}
	defer release()
	n, err := CleanupRateEvents(ctx, j.st, time.Now())
	if err != nil {
		return err
	}
	if n > 0 {
		j.logger.InfoContext(ctx, "food rate events removed", slog.Int64("count", n))
	}
	return nil
}

// voiceCandidatePoolTTL is how long the loaded and scored candidate pool of a
// voice dialog is reused. Building it ranks the whole catalogue (seconds) and
// every dialog turn rebuilds the snapshot; the per-week state (taken groups,
// recents, the exclusions) is still read fresh on every turn.
const voiceCandidatePoolTTL = 90 * time.Second

type voiceCandidatePoolEntry struct {
	at    time.Time
	pool  *pool
	cands []suggest.Candidate
}

// voiceCandidatePool returns the pool and its scores, cached per user,
// workspace and a fingerprint of the preferences and diets they depend on
// (a changed preference or diet builds a new pool at once).
func (s *Service) voiceCandidatePool(ctx context.Context, userID, workspaceID string, wid pgtype.UUID, prefs Prefs, diets []db.ListFoodMemberDietsRow) (*pool, []suggest.Candidate, error) {
	raw, _ := json.Marshal(struct {
		P Prefs
		D []db.ListFoodMemberDietsRow
	}{prefs, diets})
	sum := sha256.Sum256(raw)
	key := userID + "|" + workspaceID + "|" + hex.EncodeToString(sum[:8])
	now := s.now()
	s.voiceCandMu.Lock()
	if e, ok := s.voiceCand[key]; ok && now.Sub(e.at) < voiceCandidatePoolTTL {
		s.voiceCandMu.Unlock()
		return e.pool, e.cands, nil
	}
	s.voiceCandMu.Unlock()
	p, err := s.loadSuggestPool(ctx, wid, suggestMeals(prefs), prefs, diets)
	if err != nil {
		return nil, nil, err
	}
	cands, err := s.scoreCandidates(ctx, userID, workspaceID, wid, p, diets, prefs.Servings)
	if err != nil {
		return nil, nil, err
	}
	s.voiceCandMu.Lock()
	if s.voiceCand == nil {
		s.voiceCand = map[string]voiceCandidatePoolEntry{}
	}
	for k, e := range s.voiceCand {
		if now.Sub(e.at) >= voiceCandidatePoolTTL {
			delete(s.voiceCand, k)
		}
	}
	s.voiceCand[key] = voiceCandidatePoolEntry{at: now, pool: p, cands: cands}
	s.voiceCandMu.Unlock()
	return p, cands, nil
}
