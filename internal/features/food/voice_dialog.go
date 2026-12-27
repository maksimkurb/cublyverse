package food

// Voice dialog over WebSocket (DESIGN section 7, spec items 1.2–1.5): one
// conversation lives while the voice sheet is open. The SERVICE keeps the
// message history in memory (keyed by a conversation id, TTL
// VoiceDialogTTL of idleness, dropped on close) and sends it with every
// request in OpenAI chat format — no provider-side (Hermes) sessions, so
// switching the chat endpoint cannot break the context. The model answers
// with plain streamed text in both protocols: by default (text) it proposes
// changes in a fenced ```proposal block over a snapshot prompt
// (voice_dialog_text.go), or (openai) it calls the food_* tools of
// voice_tools.go; tool results are compact and summarised into the history.
// Plan, list and rating changes are written only when the user accepts a
// proposal card; «Дома» is written at once and can be undone.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// MaxVoiceDialogsPerUser caps the open voice dialogs of one user; the least
// recently used one is evicted when a new dialog would exceed it.
const MaxVoiceDialogsPerUser = 3

// VoiceDialogTTL is how long an idle voice conversation is kept in memory.
const VoiceDialogTTL = 10 * time.Minute

// Tool protocols of the voice dialog (FOOD_AGENT_TOOLS).
const (
	// VoiceToolsText: plain streamed text plus a ```proposal block (default;
	// works with gateways that ignore client OpenAI tools, e.g. Hermes).
	VoiceToolsText = "text"
	// VoiceToolsOpenAI: OpenAI client tools (food_*), for providers that
	// pass client tools through.
	VoiceToolsOpenAI = "openai"
	// VoiceToolsAuto picks per endpoint: it reads the endpoint's
	// capabilities and uses OpenAI tools only where client tools are passed
	// through, otherwise the text protocol (also while the probe is
	// inconclusive).
	VoiceToolsAuto = "auto"
)

// WithVoiceToolsProtocol selects the dialog tool protocol. The empty value
// (and an unknown one) reads as the text default; the process configuration
// validates FOOD_AGENT_TOOLS before wiring.
func WithVoiceToolsProtocol(protocol string) Option {
	return func(s *Service) {
		switch protocol {
		case VoiceToolsOpenAI:
			s.voiceToolsProtocol = VoiceToolsOpenAI
		case VoiceToolsAuto:
			s.voiceToolsProtocol = VoiceToolsAuto
		default:
			s.voiceToolsProtocol = VoiceToolsText
		}
	}
}

const (
	// VoiceDialogMaxMessages caps the kept history (oldest turns drop).
	VoiceDialogMaxMessages = 48
	// VoiceDialogMaxRounds caps tool-call rounds of one user turn.
	VoiceDialogMaxRounds = 10
	// VoiceDialogMaxContentRunes caps one history message.
	VoiceDialogMaxContentRunes = 3000
	// VoiceDialogMaxTextRunes caps one typed or dictated turn: reading out a
	// whole fridge takes more than a one-shot command.
	VoiceDialogMaxTextRunes = VoiceDialogMaxContentRunes
	// VoiceDialogMaxToolRunes caps one tool result in the history. It is
	// above the size bound of the results themselves: a cut list reads as
	// broken JSON and the model asks for it again.
	VoiceDialogMaxToolRunes = 8100
)

// AG-UI event type names (the subset the voice dialog speaks).
const (
	EventRunStarted         = "RUN_STARTED"
	EventRunFinished        = "RUN_FINISHED"
	EventRunError           = "RUN_ERROR"
	EventTextStart          = "TEXT_MESSAGE_START"
	EventTextContent        = "TEXT_MESSAGE_CONTENT"
	EventTextEnd            = "TEXT_MESSAGE_END"
	EventToolCallStart      = "TOOL_CALL_START"
	EventToolCallEnd        = "TOOL_CALL_END"
	EventToolCallResult     = "TOOL_CALL_RESULT"
	EventCustom             = "CUSTOM"
	CustomTranscriptPartial = "transcript_partial"
	CustomTranscriptFinal   = "transcript_final"
	CustomProposal          = "proposal"
	CustomReasoning         = "reasoning"
	CustomProposalResolved  = "proposal_resolved"
	CustomProposalError     = "proposal_error"
)

// VoiceDialogEvent is one AG-UI-subset event of a dialog turn. The HTTP
// layer serialises it; unknown events are ignored by the client.
type VoiceDialogEvent struct {
	Type       string // RUN_STARTED | TEXT_MESSAGE_* | TOOL_CALL_* | CUSTOM | RUN_FINISHED | RUN_ERROR
	ThreadID   string // conversation id (RUN_STARTED/RUN_FINISHED)
	RunID      string
	MessageID  string // TEXT_MESSAGE_* identifier
	Delta      string // TEXT_MESSAGE_CONTENT chunk
	ToolCallID string
	ToolName   string
	ToolArgs   string // TOOL_CALL_END: the complete JSON arguments
	Result     string // TOOL_CALL_RESULT: the compact tool result
	Name       string // CUSTOM name
	Value      any    // CUSTOM value
	Code       string // RUN_ERROR voice code
	Message    string // RUN_ERROR human-readable (Russian) text
}

// VoiceDialogSession identifies an open voice dialog and authenticates the
// internal LiveKit worker bridge for it. Token is unguessable and only lives
// in the LiveKit dispatch metadata and in the worker process.
type VoiceDialogSession struct {
	ID          string
	Token       string
	UserID      string
	WorkspaceID string
	Screen      string
	Week        string
}

// voiceConversation is one open voice dialog.
type voiceConversation struct {
	id        string
	userID    string
	workspace string
	screen    string
	week      string
	timezone  string
	recipeID  string
	step      *int
	system    string
	messages  []agent.Message // history without the system message
	lastUsed  time.Time
	snapshot  string // text protocol: last snapshot sent to the model
	speaker   string // text protocol: who speaks, for the system prompt
	// isModule marks the non-food assistant screens (reminders, craft,
	// profile): their tools come from voiceModules and their prompt from
	// voiceModuleSystemPrompt instead of the food registry/snapshot.
	isModule bool
	tools    []agent.Tool
	// enabled are the modules the model switched on with enable_tools.
	enabledMu sync.Mutex
	enabled   map[string]bool
	// clientTools are the frontend tools of the browser (the generative-UI
	// `present`); they are refreshed on every chat turn.
	clientToolsMu sync.Mutex
	clientTools   []agent.Tool
	// pending holds the proposal card(s) currently shown in this dialog so
	// a follow-up voice correction can revise them by creating a new one.
	pendingMu sync.Mutex
	pending   []Proposal
}

// dialogStore lazily initialises the conversation map.
func (s *Service) dialogStore() map[string]*voiceConversation {
	s.voiceDialogsMu.Lock()
	defer s.voiceDialogsMu.Unlock()
	if s.voiceDialogs == nil {
		s.voiceDialogs = map[string]*voiceConversation{}
	}
	return s.voiceDialogs
}

// OpenVoiceDialog starts a conversation and returns its id. Kept for the
// service tests; LiveKit sessions use OpenLiveKitVoiceDialog which also
// mints the internal worker token.
func (s *Service) OpenVoiceDialog(ctx context.Context, userID, workspaceID, screen, week, recipeID string, step *int) (string, error) {
	conv, err := s.openVoiceDialog(ctx, userID, workspaceID, screen, week, recipeID, step)
	if err != nil {
		return "", err
	}
	return conv.id, nil
}

// OpenLiveKitVoiceDialog opens the dialog of one LiveKit voice room and
// returns the unguessable internal token the worker uses to run turns and
// resolve proposals on behalf of the browser. The token is not a user
// session: it only addresses this one conversation.
func (s *Service) OpenLiveKitVoiceDialog(ctx context.Context, userID, workspaceID, screen, week, recipeID string, step *int) (VoiceDialogSession, error) {
	conv, err := s.openVoiceDialog(ctx, userID, workspaceID, screen, week, recipeID, step)
	if err != nil {
		return VoiceDialogSession{}, err
	}
	token, err := s.registerVoiceDialogToken(conv)
	if err != nil {
		s.CloseVoiceDialog(userID, conv.id)
		return VoiceDialogSession{}, err
	}
	return VoiceDialogSession{
		ID: conv.id, Token: token, UserID: userID, WorkspaceID: workspaceID,
		Screen: conv.screen, Week: conv.week,
	}, nil
}

func (s *Service) registerVoiceDialogToken(conv *voiceConversation) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate voice dialog token: %w", err)
	}
	token := hex.EncodeToString(raw)
	s.voiceDialogsMu.Lock()
	if s.voiceDialogTokens == nil {
		s.voiceDialogTokens = map[string]string{}
	}
	s.voiceDialogTokens[token] = conv.id
	s.voiceDialogsMu.Unlock()
	return token, nil
}

// VoiceDialogByToken resolves the internal worker token of an open dialog.
// Expired or unknown tokens look absent.
func (s *Service) VoiceDialogByToken(token string) (VoiceDialogSession, bool) {
	if strings.TrimSpace(token) == "" {
		return VoiceDialogSession{}, false
	}
	store := s.dialogStore()
	s.voiceDialogsMu.Lock()
	defer s.voiceDialogsMu.Unlock()
	id, ok := s.voiceDialogTokens[token]
	if !ok {
		return VoiceDialogSession{}, false
	}
	conv, ok := store[id]
	if !ok {
		delete(s.voiceDialogTokens, token)
		return VoiceDialogSession{}, false
	}
	if s.now().Sub(conv.lastUsed) > VoiceDialogTTL {
		s.deleteVoiceDialogLocked(id)
		return VoiceDialogSession{}, false
	}
	return VoiceDialogSession{
		ID: conv.id, Token: token, UserID: conv.userID, WorkspaceID: conv.workspace,
		Screen: conv.screen, Week: conv.week,
	}, true
}

// deleteVoiceDialogLocked drops a dialog and every internal token bound to
// it. The caller holds voiceDialogsMu.
func (s *Service) deleteVoiceDialogLocked(id string) {
	delete(s.voiceDialogs, id)
	for token, convID := range s.voiceDialogTokens {
		if convID == id {
			delete(s.voiceDialogTokens, token)
		}
	}
}

// openVoiceDialog validates the space/screen/week, resolves the default
// week, builds the stable system prompt and enforces the per-user cap.
func (s *Service) openVoiceDialog(ctx context.Context, userID, workspaceID, screen, week, recipeID string, step *int) (*voiceConversation, error) {
	return s.openVoiceDialogContext(ctx, userID, workspaceID, screen, week, recipeID, step, "")
}

// openVoiceDialogContext is openVoiceDialog with the browser time zone used
// by the cross-module assistant screens. Food keeps the default time zone.
func (s *Service) openVoiceDialogContext(ctx context.Context, userID, workspaceID, screen, week, recipeID string, step *int, timezone string) (*voiceConversation, error) {
	screen = strings.TrimSpace(screen)
	if screen == "" {
		screen = VoiceScreenHome
	}
	switch screen {
	case VoiceScreenHome, VoiceScreenWeek, VoiceScreenShop, VoiceScreenCook, VoiceScreenCatalog, VoiceScreenChat,
		VoiceScreenReminders, VoiceScreenCraft, VoiceScreenProfile:
	default:
		return nil, invalid("Неизвестный экран «%s».", screen)
	}
	week = strings.TrimSpace(week)
	if week != "" {
		monday, err := parsePlanDay(week)
		if err != nil {
			return nil, err
		}
		if monday.Weekday() != time.Monday {
			return nil, invalid("Неделя должна начинаться с понедельника.")
		}
	}
	workspaceID = strings.TrimSpace(workspaceID)
	app := screenWorkspaceApp(screen)
	switch {
	case app != "":
		if _, err := s.workspaces.RequireApp(ctx, userID, workspaceID, app); err != nil {
			return nil, err
		}
	case workspaceID != "":
		if _, err := s.workspaces.Require(ctx, userID, workspaceID); err != nil {
			return nil, err
		}
	}
	if s.voiceChat == nil || !s.voiceChat.Configured() {
		return nil, voiceErr(VoiceDisabled)
	}
	isModule := screenIsModule(screen)
	if app == "food" && week == "" {
		def, err := s.DefaultWeek(ctx, userID, workspaceID)
		if err != nil {
			return nil, err
		}
		week = def
	}
	speaker := ""
	if diets, err := s.MemberDiets(ctx, userID, workspaceID); err == nil {
		for _, d := range diets {
			if d.UserID == userID {
				speaker = d.DisplayName
			}
		}
	}
	if strings.TrimSpace(timezone) == "" {
		timezone = DefaultTimezone
	}
	openAITools := s.useOpenAITools(ctx)
	conv := &voiceConversation{
		id: uuid.NewString(), userID: userID, workspace: workspaceID,
		screen: screen, week: week, timezone: timezone, recipeID: recipeID, step: step,
		speaker:  speaker,
		lastUsed: s.now(),
		isModule: isModule,
	}
	if isModule {
		if s.voiceModules == nil {
			return nil, invalid("Голосовой ассистент этого раздела недоступен.")
		}
		tools, err := s.voiceModules.Tools(ctx, userID, workspaceID, screen)
		if err != nil {
			return nil, fmt.Errorf("load voice module tools: %w", err)
		}
		snapshot, snapErr := s.voiceModules.Snapshot(ctx, userID, workspaceID, screen, timezone)
		if snapErr != nil {
			slog.WarnContext(ctx, "voice module snapshot failed", slog.String("screen", screen), slog.String("error", snapErr.Error()))
			snapshot = ""
		}
		loader, canLoad := s.voiceModules.(moduleToolLoader)
		switch {
		case !openAITools && canLoad:
			// Text protocol: the tools live in the prompt, which is built once,
			// so every module is listed up front.
			if all, allErr := loader.ToolsFor(ctx, screen, moduleNames); allErr == nil {
				tools = all
			}
		case canLoad:
			tools = append(append([]agent.Tool(nil), tools...), enableToolsTool)
		}
		conv.tools = tools
		conv.system = voiceModuleSystemPrompt(screen, speaker, snapshot, tools, !openAITools)
	} else {
		conv.system = voiceDialogSystemPrompt(screen, week, speaker)
		if !openAITools {
			// Text protocol: no read tools to pull from, so the snapshot goes
			// into the (stable) system prompt. Building it ranks the whole
			// catalogue (seconds), so it is built by the first turn
			// (runTextDialogTurn), not here: the room must open at once.
			conv.system = voiceDialogTextSystemPrompt(screen, week, speaker, "")
		}
	}
	store := s.dialogStore()
	s.voiceDialogsMu.Lock()
	defer s.voiceDialogsMu.Unlock()
	now := s.now()
	// A user may keep a few dialogs (phone + desktop, a reload). A room
	// that died silently (network switch) stays here until the TTL, so a
	// new dialog beyond the cap evicts the least recently used one rather
	// than being refused.
	var own []string
	for id, other := range store {
		if now.Sub(other.lastUsed) > VoiceDialogTTL {
			s.deleteVoiceDialogLocked(id)
			continue
		}
		if other.userID == userID {
			own = append(own, id)
		}
	}
	for len(own) >= MaxVoiceDialogsPerUser {
		oldest := 0
		for i, id := range own {
			if store[id].lastUsed.Before(store[own[oldest]].lastUsed) {
				oldest = i
			}
		}
		s.deleteVoiceDialogLocked(own[oldest])
		own = append(own[:oldest], own[oldest+1:]...)
	}
	store[conv.id] = conv
	return conv, nil
}

// CloseVoiceDialog drops a conversation (room closed / session ended).
func (s *Service) CloseVoiceDialog(userID, conversationID string) {
	store := s.dialogStore()
	s.voiceDialogsMu.Lock()
	defer s.voiceDialogsMu.Unlock()
	if conv, ok := store[conversationID]; ok && conv.userID == userID {
		s.deleteVoiceDialogLocked(conversationID)
	}
}

// voiceDialogFor returns the owned conversation, resetting its history
// when it idled past the TTL.
func (s *Service) voiceDialogFor(userID, conversationID string) (*voiceConversation, error) {
	store := s.dialogStore()
	s.voiceDialogsMu.Lock()
	defer s.voiceDialogsMu.Unlock()
	conv, ok := store[conversationID]
	if !ok || conv.userID != userID {
		return nil, workspace.ErrNotFound
	}
	if s.now().Sub(conv.lastUsed) > VoiceDialogTTL {
		conv.messages = nil
		conv.clearPendingProposals()
	}
	return conv, nil
}

func (c *voiceConversation) touch(now time.Time) { c.lastUsed = now }

func (c *voiceConversation) appendMessage(msg agent.Message) {
	if msg.Role == "tool" {
		msg.Content = cutToolResult(msg.Content)
	} else if len([]rune(msg.Content)) > VoiceDialogMaxContentRunes {
		msg.Content = truncRunes(msg.Content, VoiceDialogMaxContentRunes)
	}
	c.messages = append(c.messages, msg)
	if len(c.messages) > VoiceDialogMaxMessages {
		c.messages = append([]agent.Message{}, c.messages[len(c.messages)-VoiceDialogMaxMessages:]...)
	}
}

func (c *voiceConversation) history() []agent.Message {
	out := make([]agent.Message, 0, len(c.messages)+1)
	out = append(out, agent.Message{Role: "system", Content: c.systemPrompt()})
	out = append(out, c.messages...)
	return out
}

// replacePendingProposal records the proposal now shown in the dialog and
// returns the previous pending cards that it supersedes.
func (c *voiceConversation) replacePendingProposal(p Proposal) []Proposal {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	old := c.pending
	c.pending = []Proposal{p}
	return old
}

func (c *voiceConversation) pendingProposals() []Proposal {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	return append([]Proposal(nil), c.pending...)
}

func (c *voiceConversation) dropPendingProposal(id string) {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	kept := c.pending[:0]
	for _, p := range c.pending {
		if p.ID != id {
			kept = append(kept, p)
		}
	}
	c.pending = kept
}

func (c *voiceConversation) clearPendingProposals() {
	c.pendingMu.Lock()
	c.pending = nil
	c.pendingMu.Unlock()
}

// pendingProposalMessage is the ephemeral model context describing the
// proposal card(s) currently on screen, so a spoken correction («убери
// молоко», «добавь ещё хлеб») revises the card instead of starting over.
func (c *voiceConversation) pendingProposalMessage() *agent.Message {
	list := c.pendingProposals()
	if len(list) == 0 {
		return nil
	}
	type pendingProposal struct {
		ID          string           `json:"id"`
		Explanation string           `json:"explanation,omitempty"`
		Ops         []ProposalOp     `json:"ops"`
		Memories    []ProposalMemory `json:"memories,omitempty"`
	}
	payload := make([]pendingProposal, 0, len(list))
	for _, p := range list {
		payload = append(payload, pendingProposal{ID: p.ID, Explanation: p.Explanation, Ops: p.Ops, Memories: p.Memories})
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	content := "Служебная заметка (пользователь её не видит): на экране показаны непринятые предложения: " + string(raw) +
		". Если пользователь просит исправить, добавить или убрать что-то в карточке, создай новое предложение с полным исправленным списком ops — старая карточка заменится новой. Если пользователь подтверждает или отменяет, просто ответь коротко."
	return &agent.Message{Role: "user", Content: content}
}

// presentVoiceProposal shows a proposal card and supersedes the previous
// pending card of the same dialog: the old proposal is rejected, the client
// receives proposal_resolved(superseded) and then the new proposal event.
func (s *Service) presentVoiceProposal(ctx context.Context, conv *voiceConversation, proposal Proposal, emit func(VoiceDialogEvent)) {
	for _, prev := range conv.replacePendingProposal(proposal) {
		if prev.ID == proposal.ID {
			continue
		}
		if _, err := s.RejectProposal(ctx, conv.userID, conv.workspace, prev.ID); err != nil {
			slog.DebugContext(ctx, "voice proposal supersede failed", slog.String("proposal_id", prev.ID), slog.String("error", err.Error()))
		}
		if emit != nil {
			emit(VoiceDialogEvent{Type: EventCustom, Name: CustomProposalResolved, Value: map[string]any{
				"proposal_id": prev.ID, "status": "superseded",
			}})
		}
	}
	if emit != nil {
		emit(VoiceDialogEvent{Type: EventCustom, Name: CustomProposal, Value: proposal})
	}
}

// voicePantryRules tells the model how to write «Дома» (both protocols).
const voicePantryRules = `- «Дома»: количество — сколько всего сейчас (change=set): «у нас два банана» → qty 2, даже если было четыре. «Купили ещё два» → add, «съели один» → subtract.
- mode=merge меняет только названное. mode=replace удаляет всё неназванное — только когда ясно, что это всё («остального нет», «давай заново проговорим»). «В холодильнике …» → location=fridge (морозилка и шкаф не тронутся); без location replace касается всего дома.
- Если непонятно, полный ли список, — merge, а потом один короткий вопрос с названиями из untouched («А кефир и сыр ещё остались?»). На ответ «нет» убери их через remove.
- После записи не пересказывай список: карточка показывает изменения, хватит одной короткой фразы.`

// screenWritesPantry reports whether the screen may write «Дома» directly.
func screenWritesPantry(screen string) bool {
	return slices.Contains(voiceScreenTools[screen], toolPantryUpdate)
}

// voiceDialogSystemPrompt is stable per screen/recipe (prefix caching).
func voiceDialogSystemPrompt(screen, week, speaker string) string {
	who := "пользователь"
	if strings.TrimSpace(speaker) != "" {
		who = speaker
	}
	writes := "- Ты ничего не записываешь сам: изменения — только через food_propose, и запишутся они лишь когда человек нажмёт «Принять». Не говори «готово», пока карточка не принята.\n- «кончилось» — pantry.level out и shop.add; «надо купить» — только shop.add."
	if screenWritesPantry(screen) {
		writes = "- План, «Купить» и оценки меняются только через food_propose и запишутся лишь когда человек нажмёт «Принять»; не говори «готово», пока карточка не принята. Что есть дома — food_pantry_update: записывается сразу, на карточке есть отмена. Названия сопоставляет сервер: food_pantry_list перед записью не нужен и повторно его не вызывай.\n" + voicePantryRules + "\n- «кончилось» — food_pantry_update level=out и shop.add через food_propose; «надо купить» — только shop.add."
	}
	base := `Ты — помощник семьи по еде «Покушать». Отвечай по-русски, коротко, обычным текстом. Говорит: ` + who + `. Неделя на экране: ` + week + ` (понедельник).
Правила:
- Сначала посмотри нужное инструментами (план, «Дома», «Купить», рецепты, настройки), потом отвечай или предлагай. Id бери только из результатов инструментов, ничего не выдумывай.
` + writes + ` Причины «жирно», «долго», «остро», «не люблю продукт» — это memories, а не правки.
- В shop.add и pantry name — только название продукта, без количества и веса («Картофель», не «Картофель 3шт»); количество — числом в qty (три → 3), единица — в unit (pcs для штук, g, kg, ml, l, tbsp, tsp, pack, bunch). «Три картофелины» → {name:"Картофель", qty:3, unit:"pcs"}; не пиши количество в name и не ставь qty:1, если количество названо.
- planner_instructions в настройках — пожелания семьи для подбора («ИИ-планировщик»). Учитывай их при выборе блюд и перестройке плана: они перевешивают разнообразие, но не аллергии, «не ем» и лимиты времени.
- Если просьба непонятна или намерение неоднозначно — задай ONE короткий уточняющий вопрос текстом и ничего не предлагай: лучше переспросить, чем записать не то.`
	switch screen {
	case VoiceScreenHome:
		return base + "\nЭкран «Дома»: «у нас есть X», «кончилось X» — это food_pantry_update; вопрос «что приготовить из этого?» — ответь текстом по pantry и рецептам, без предложения, пока человек явно не попросит поставить блюдо."
	case VoiceScreenShop:
		return base + "\nЭкран «Купить»: «надо купить X» и количества — по умолчанию shop-операции."
	case VoiceScreenWeek:
		return base + "\nЭкран «Неделя»: вопросы и просьбы про план и готовку («что на ужин», «поставь суп в среду») — plan-операции; когда спрашивают совета — варианты из food_plan_suggest обычным текстом. Жалоба на несколько блюд дня («два супа подряд», «убери гречку в среду») — сначала food_plan_get и food_recipe_search по критериям, потом правки plan.set/plan.clear через food_propose или food_plan_regenerate_day для дня целиком."
	case VoiceScreenCatalog:
		return base + "\nЭкран «Рецепты»: ответы про рецепты; feedback-операции — только когда прямо просят оценить или отметить."
	case VoiceScreenCook:
		return base + "\nЭкран готовки: ответы про открытый рецепт и его шаги (food_recipe_get); feedback — только по прямой просьбе."
	case VoiceScreenChat:
		return base + "\nГолосовое сообщение боту (экрана нет): определи намерение по формулировке; если неясно, что менять, задай один короткий уточняющий вопрос и ничего не предлагай."
	default:
		return base
	}
}

// VoiceDialogText runs one text user turn of an open conversation.
func (s *Service) VoiceDialogText(ctx context.Context, userID, conversationID, text string, emit func(VoiceDialogEvent)) error {
	conv, err := s.voiceDialogFor(userID, conversationID)
	if err != nil {
		return err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return invalid("Нет текста просьбы.")
	}
	if n := len([]rune(text)); n > VoiceDialogMaxTextRunes {
		return invalid("Текст не длиннее %d символов.", VoiceDialogMaxTextRunes)
	}
	release, err := s.voiceGateMode(ctx, userID, conv.workspace, !conv.isModule)
	if err != nil {
		emitRunError(emit, err)
		return err
	}
	defer release()
	emit(VoiceDialogEvent{Type: EventCustom, Name: CustomTranscriptFinal, Value: map[string]string{"text": text}})
	return s.runVoiceDialogTurn(ctx, conv, text, emit)
}

// VoiceDialogAudio runs one spoken user turn: the PCM frames are
// segmented and recognised (partials emitted live), then the dialog runs
// on the transcript.
func (s *Service) VoiceDialogAudio(ctx context.Context, userID, conversationID string, frames <-chan []byte, emit func(VoiceDialogEvent)) error {
	conv, err := s.voiceDialogFor(userID, conversationID)
	if err != nil {
		return err
	}
	if s.voiceSTT == nil || !s.voiceSTT.Configured() {
		err := voiceErr(VoiceDisabled)
		emitRunError(emit, err)
		return err
	}
	release, err := s.voiceGateMode(ctx, userID, conv.workspace, !conv.isModule)
	if err != nil {
		emitRunError(emit, err)
		return err
	}
	defer release()
	transcript, err := s.streamTranscript(ctx, frames, func(ev VoiceStreamEvent) {
		switch ev.Kind {
		case "partial":
			emit(VoiceDialogEvent{Type: EventCustom, Name: CustomTranscriptPartial, Value: map[string]string{"text": ev.Text}})
		case "transcript":
			emit(VoiceDialogEvent{Type: EventCustom, Name: CustomTranscriptFinal, Value: map[string]string{"text": ev.Text}})
		}
	})
	if err != nil {
		emitRunError(emit, err)
		return err
	}
	return s.runVoiceDialogTurn(ctx, conv, transcript, emit)
}

func emitRunError(emit func(VoiceDialogEvent), err error) {
	code := VoiceAgentFail
	message := "Ассистент недоступен. Попробуйте позже."
	var verr *VoiceError
	if errors.As(err, &verr) {
		code = verr.Code
		message = voiceDialogErrorText(code)
	}
	if errors.Is(err, context.Canceled) {
		code = "canceled"
		message = "Отменено."
	}
	if emit != nil {
		emit(VoiceDialogEvent{Type: EventRunError, Code: code, Message: message})
	}
}

func voiceDialogErrorText(code string) string {
	switch code {
	case VoiceDisabled:
		return "Голос не настроен на сервере."
	case VoiceSTTFailed:
		return "Не удалось распознать речь. Запишите заново или введите текст."
	case VoiceAgentFail:
		return "Ассистент недоступен. Попробуйте позже."
	case VoiceAgentDis:
		return "Ассистент ответил непонятно. Попробуйте переформулировать."
	case VoiceTooLong:
		return "Запись слишком длинная. Запишите короче."
	case VoiceRateLimit:
		return "Слишком много голосовых запросов. Подождите немного."
	default:
		return "Голос не сработал. Попробуйте ещё раз."
	}
}

// runVoiceDialogTurn appends the user turn and drives the model/tool loop
// until plain text (RUN_FINISHED) or a capped failure (RUN_ERROR).
func (s *Service) runVoiceDialogTurn(ctx context.Context, conv *voiceConversation, userText string, emit func(VoiceDialogEvent)) error {
	if emit == nil {
		emit = func(VoiceDialogEvent) {}
	}
	conv.touch(s.now())
	runID := uuid.NewString()
	emit(VoiceDialogEvent{Type: EventRunStarted, ThreadID: conv.id, RunID: runID})
	conv.appendMessage(agent.Message{Role: "user", Content: userText})
	if !s.useOpenAITools(ctx) {
		if conv.isModule {
			return s.runModuleTextDialogTurn(ctx, conv, userText, runID, emit)
		}
		return s.runTextDialogTurn(ctx, conv, userText, runID, emit)
	}
	tools := conv.tools
	if conv.isModule {
		tools = s.moduleRoundTools(ctx, conv)
	} else {
		tools = voiceToolsForScreen(conv.screen)
	}
	if conv.isClientTool(PresentToolName) {
		tools = withShowArg(tools)
	}
	tools = withClientTools(tools, conv.clientToolList())
	call := &voiceToolCall{
		svc: s, conv: conv, userText: userText,
		screen: conv.screen, week: conv.week,
		userID: conv.userID, workspace: conv.workspace,
	}
	var reads readGuard
	for round := 0; round < VoiceDialogMaxRounds; round++ {
		if ctx.Err() != nil {
			emitRunError(emit, ctx.Err())
			return ctx.Err()
		}
		roundTools := tools
		if round == VoiceDialogMaxRounds-1 {
			// Last round: no tools, so the model has to answer with what it
			// found instead of the turn ending in an error.
			roundTools = nil
		}
		toolCalls, err := s.voiceDialogRound(ctx, conv, roundTools, call, runID, emit)
		if err != nil {
			if ctx.Err() != nil {
				emitRunError(emit, ctx.Err())
				return ctx.Err()
			}
			emitRunError(emit, err)
			return err
		}
		if len(toolCalls) == 0 {
			emit(VoiceDialogEvent{Type: EventRunFinished, ThreadID: conv.id, RunID: runID})
			conv.touch(s.now())
			return nil
		}
		for _, tc := range toolCalls {
			if ctx.Err() != nil {
				emitRunError(emit, ctx.Err())
				return ctx.Err()
			}
			var (
				result   string
				proposal *Proposal
				terr     error
			)
			clientResult := ""
			switch {
			case conv.isClientTool(tc.Name):
				// A frontend tool (the generative-UI `present`): the browser
				// renders its arguments, the model only needs the ack.
				result = clientToolAck
			case tc.Name == enableToolsName:
				result, proposal, terr = s.runVoiceTool(ctx, call, tc.Name, tc.Arguments)
			default:
				args, show := cutShowArg(tc.Name, tc.Arguments)
				readOnly := s.readOnlyTool(ctx, conv, tc.Name)
				if readOnly && reads.repeated(tc.Name, args) {
					result, clientResult = repeatedReadNote, repeatedReadClientResult
					if show {
						// Read for itself first, now for the person: the chat needs the data for the card.
						clientResult = reads.result(tc.Name, args)
					}
					break
				}
				result, proposal, terr = s.runVoiceTool(ctx, call, tc.Name, args)
				reads.ran(readOnly, tc.Name, args, result, terr)
			}
			if terr != nil {
				result = compactVoiceResult(map[string]any{"error": terr.Error()})
			}
			if clientResult == "" {
				clientResult = result
			}
			conv.appendMessage(agent.Message{Role: "tool", ToolCallID: tc.ID, Content: result})
			emit(VoiceDialogEvent{Type: EventToolCallResult, ToolCallID: tc.ID, Result: clientResult, RunID: runID})
			if proposal != nil {
				s.presentVoiceProposal(ctx, conv, *proposal, emit)
			}
		}
	}
	err := voiceErr(VoiceAgentDis)
	emitRunError(emit, err)
	return err
}

type voiceRoundToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
}

// voiceDialogRound runs one streaming (or, failing that, one-shot)
// completion and appends the assistant message to the history. It returns
// the tool calls to execute (empty for a plain-text answer).
func (s *Service) voiceDialogRound(ctx context.Context, conv *voiceConversation, tools []agent.Tool, call *voiceToolCall, runID string, emit func(VoiceDialogEvent)) ([]voiceRoundToolCall, error) {
	req := agent.ChatRequest{Messages: conv.history(), Tools: tools}
	if chat, ok := s.voiceChat.(streamChat); ok {
		deltas, err := chat.StreamComplete(ctx, req)
		if err == nil {
			calls, streamed, serr := s.collectVoiceStream(ctx, conv, deltas, runID, emit)
			if serr == nil && streamed {
				return calls, nil
			}
			if serr != nil && ctx.Err() == nil {
				// A mid-stream failure with nothing usable falls back
				// to the one-shot completion below; a partial answer
				// already emitted stays in the thread (the one-shot
				// answer is then a correction the client shows after
				// it — acceptable degradation, as in VoiceStream).
				if len(calls) > 0 {
					return calls, nil
				}
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
	}
	resp, err := s.voiceChat.Complete(ctx, req)
	if err != nil {
		return nil, voiceErr(VoiceAgentFail)
	}
	messageID := ""
	var calls []voiceRoundToolCall
	if strings.TrimSpace(resp.Content) != "" {
		messageID = uuid.NewString()
		emit(VoiceDialogEvent{Type: EventTextStart, MessageID: messageID, RunID: runID})
		emit(VoiceDialogEvent{Type: EventTextContent, MessageID: messageID, Delta: resp.Content, RunID: runID})
		emit(VoiceDialogEvent{Type: EventTextEnd, MessageID: messageID, RunID: runID})
	}
	for i, tc := range resp.ToolCalls {
		id := tc.ID
		if id == "" {
			id = fmt.Sprintf("call_%d_%d", i, time.Now().UnixNano()%100000)
		}
		emit(VoiceDialogEvent{Type: EventToolCallStart, ToolCallID: id, ToolName: tc.Name, RunID: runID})
		emit(VoiceDialogEvent{Type: EventToolCallEnd, ToolCallID: id, ToolArgs: string(tc.Arguments), RunID: runID})
		calls = append(calls, voiceRoundToolCall{ID: id, Name: tc.Name, Arguments: tc.Arguments})
	}
	msg := agent.Message{Role: "assistant", Content: resp.Content}
	for _, tc := range calls {
		msg.ToolCalls = append(msg.ToolCalls, agent.MessageToolCall{
			ID: tc.ID, Type: "function",
			Function: agent.MessageToolFunction{Name: tc.Name, Arguments: string(tc.Arguments)},
		})
	}
	conv.appendMessage(msg)
	if len(calls) == 0 && strings.TrimSpace(resp.Content) == "" {
		return nil, voiceErr(VoiceAgentDis)
	}
	return calls, nil
}

// collectVoiceStream consumes streamed deltas, emitting AG-UI text/tool
// events and the reasoning CUSTOM deltas. streamed reports whether at
// least one delta (content, reasoning or tool) arrived.
func (s *Service) collectVoiceStream(ctx context.Context, conv *voiceConversation, deltas <-chan agent.StreamDelta, runID string, emit func(VoiceDialogEvent)) ([]voiceRoundToolCall, bool, error) {
	var content strings.Builder
	streamed := false
	textStarted := false
	messageID := uuid.NewString()
	type acc struct {
		id, name, args string
	}
	accs := map[int]*acc{}
	var order []int
	for delta := range deltas {
		if delta.Reasoning != "" || delta.Content != "" || delta.ToolName != "" || delta.ToolArgsDelta != "" || delta.ToolID != "" {
			streamed = true
		}
		if delta.Reasoning != "" {
			emit(VoiceDialogEvent{Type: EventCustom, Name: CustomReasoning, Value: map[string]string{"delta": delta.Reasoning}, RunID: runID})
		}
		if delta.Content != "" {
			if !textStarted {
				emit(VoiceDialogEvent{Type: EventTextStart, MessageID: messageID, RunID: runID})
				textStarted = true
			}
			content.WriteString(delta.Content)
			emit(VoiceDialogEvent{Type: EventTextContent, MessageID: messageID, Delta: delta.Content, RunID: runID})
		}
		if delta.ToolName != "" || delta.ToolArgsDelta != "" || delta.ToolID != "" {
			a := accs[delta.ToolIndex]
			if a == nil {
				a = &acc{}
				accs[delta.ToolIndex] = a
				order = append(order, delta.ToolIndex)
			}
			if delta.ToolID != "" {
				a.id = delta.ToolID
			}
			a.name = delta.ToolName
			a.args += delta.ToolArgsDelta
			if a.id == "" {
				a.id = fmt.Sprintf("call_%d_%d", delta.ToolIndex, time.Now().UnixNano()%100000)
			}
			if delta.ToolName != "" {
				emit(VoiceDialogEvent{Type: EventToolCallStart, ToolCallID: a.id, ToolName: a.name, RunID: runID})
			}
		}
		if ctx.Err() != nil {
			return nil, streamed, ctx.Err()
		}
	}
	if textStarted {
		emit(VoiceDialogEvent{Type: EventTextEnd, MessageID: messageID, RunID: runID})
	}
	sort.Ints(order)
	var calls []voiceRoundToolCall
	msg := agent.Message{Role: "assistant", Content: content.String()}
	for _, idx := range order {
		a := accs[idx]
		emit(VoiceDialogEvent{Type: EventToolCallEnd, ToolCallID: a.id, ToolArgs: a.args, RunID: runID})
		calls = append(calls, voiceRoundToolCall{ID: a.id, Name: a.name, Arguments: json.RawMessage(a.args)})
		msg.ToolCalls = append(msg.ToolCalls, agent.MessageToolCall{
			ID: a.id, Type: "function",
			Function: agent.MessageToolFunction{Name: a.name, Arguments: a.args},
		})
	}
	if streamed && (content.Len() > 0 || len(calls) > 0) {
		conv.appendMessage(msg)
	}
	return calls, streamed, nil
}

// ResolveVoiceProposal applies a dialog proposal, optionally edited by the
// user in the card (quantities changed, rows removed, ops unselected).
// The edited list is validated again exactly like any proposal: an
// unchanged list applies the stored proposal; an edited list creates a
// fresh proposal with the edits, applies it, and only then rejects the
// original — a failed apply leaves the original pending and untouched.
func (s *Service) ResolveVoiceProposal(ctx context.Context, userID, workspaceID, proposalID string, ops []ProposalOp, memories []ProposalMemory) (Proposal, error) {
	stored, err := s.GetProposal(ctx, userID, workspaceID, proposalID)
	if err != nil {
		return Proposal{}, err
	}
	if stored.AuthorID != userID {
		return Proposal{}, invalid("Предложение подтверждает только его автор.")
	}
	if ops == nil && memories == nil {
		return s.ApplyProposal(ctx, userID, workspaceID, proposalID, nil)
	}
	if ops == nil {
		ops = stored.Ops
	}
	if memories == nil {
		memories = stored.Memories
	}
	if sameProposalOpsMemories(stored.Ops, stored.Memories, ops, memories) {
		return s.ApplyProposal(ctx, userID, workspaceID, proposalID, nil)
	}
	if len(ops) == 0 && len(memories) == 0 {
		return Proposal{}, invalid("Не выбрано ни одной операции.")
	}
	created, err := s.CreateProposal(ctx, userID, workspaceID, ProposalInput{
		Source: "voice", Screen: stored.Screen, Transcript: stored.Transcript,
		Explanation: stored.Explanation, Ops: ops, Memories: memories,
	})
	if err != nil {
		return Proposal{}, err
	}
	applied, err := s.ApplyProposal(ctx, userID, workspaceID, created.ID, nil)
	if err != nil {
		_, _ = s.RejectProposal(ctx, userID, workspaceID, created.ID)
		return Proposal{}, err
	}
	_, _ = s.RejectProposal(ctx, userID, workspaceID, proposalID)
	return applied, nil
}

func sameProposalOpsMemories(a []ProposalOp, am []ProposalMemory, b []ProposalOp, bm []ProposalMemory) bool {
	aj, err1 := json.Marshal(a)
	bj, err2 := json.Marshal(b)
	mj, err3 := json.Marshal(am)
	nj, err4 := json.Marshal(bm)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
		return false
	}
	return string(aj) == string(bj) && string(mj) == string(nj)
}

// NoteVoiceProposalResolution records an accept/reject in the dialog
// history so follow-ups («а ещё молоко», «нет, не туда») keep context.
func (s *Service) NoteVoiceProposalResolution(userID, conversationID string, proposalID, status string) {
	conv, err := s.voiceDialogFor(userID, conversationID)
	if err != nil {
		return
	}
	verb := "принято"
	if status != "applied" {
		verb = "отклонено"
	}
	conv.appendMessage(agent.Message{Role: "user", Content: fmt.Sprintf("[Предложение %s %s пользователем.]", proposalID, verb)})
	conv.dropPendingProposal(proposalID)
	conv.touch(s.now())
}

// clientToolsProber is implemented by chat clients that can tell whether
// their endpoint passes client OpenAI tools through (agent.Chat).
type clientToolsProber interface {
	ClientToolsSupport(ctx context.Context) (supported, known bool)
}

// useOpenAITools resolves the dialog protocol of one call. "openai" and
// "text" are fixed; "auto" probes the endpoint once and caches a conclusive
// answer (an inconclusive probe reads as text and is retried next time).
func (s *Service) useOpenAITools(ctx context.Context) bool {
	switch s.voiceToolsProtocol {
	case VoiceToolsOpenAI:
		return true
	case VoiceToolsAuto:
	default:
		return false
	}
	s.voiceAutoMu.Lock()
	defer s.voiceAutoMu.Unlock()
	if s.voiceAutoKnown {
		return s.voiceAutoOpenAI
	}
	p, ok := s.voiceChat.(clientToolsProber)
	if !ok {
		return false
	}
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	supported, known := p.ClientToolsSupport(pctx)
	if !known {
		return false
	}
	s.voiceAutoKnown, s.voiceAutoOpenAI = true, supported
	slog.Info("food voice tools protocol resolved", slog.Bool("openai_tools", supported))
	return supported
}
