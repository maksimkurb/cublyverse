package food

// Text tool protocol of the voice dialog (FOOD_AGENT_TOOLS=text, the
// default): the Hermes gateway streams plain text but ignores client OpenAI
// tools, so the model answers in text only and uses fenced blocks as tools
// (voice_proposal_fence.go): ```search runs the same criteria search as the
// food_recipe_search OpenAI tool, ```regenerate creates the same pending
// day-rebuild proposal as food_plan_regenerate_day, and ```proposal carries
// the changes for the confirmation card. Tool results return to the model
// as ephemeral (non-user-visible) messages within the turn, bounded by
// TextToolMaxRounds. The stable system prompt carries the instructions plus
// the initial context snapshot; a changed snapshot is refreshed per turn as
// an ephemeral user message that is not stored in the history. A proposal
// goes through the same CreateProposal validation as the tools mode and
// nothing is written until the user accepts the card.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// textProposalErrorNote is shown in the chat (never raw JSON) when a
// proposal block is malformed or unterminated, or still invalid after the
// one correction round.
const textProposalErrorNote = "Не получилось оформить предложение: ассистент прислал его в непонятном виде. Ничего не записано — попробуйте ещё раз."

// textToolErrorNote is the same visible note for a search/regenerate block
// that stayed malformed or unterminated after the bounded tool rounds.
const textToolErrorNote = "Не получилось подобрать рецепты: ассистент прислал запрос в непонятном виде. Ничего не записано — попробуйте ещё раз."

// textPantryKeptNote replaces the notes above once a ```pantry block of the
// turn has already written «Дома»: «nothing was recorded» would be a lie.
const textPantryKeptNote = "Изменения в «Дома» я записала, а остальное оформить не получилось — попробуйте ещё раз."

// textEmptyAnswerRetryNote is the ephemeral follow-up sent once when a
// reasoning model ends a turn without any visible text or tool call (for
// example a provider that streams only reasoning_content or returns a
// native tool call instead of the text protocol).
const textEmptyAnswerRetryNote = "Твой предыдущий ответ пришёл пустым. Ответь пользователю коротко по-русски текстом; если нужно действие или данные, вызови инструмент предусмотренным способом."

// Bounds of the text-protocol tool loop of one user turn.
const (
	// TextToolMaxRounds caps the search/regenerate rounds of one turn.
	TextToolMaxRounds = 4
	// textSearchMaxQueries caps the queries of one ```search block.
	textSearchMaxQueries = 4
	// textToolMaxBlocksPerAnswer caps the tool blocks executed from one
	// model answer; the rest is dropped with a note in the tool result.
	textToolMaxBlocksPerAnswer = 4
	// textToolResultMaxRunes caps the aggregate tool result fed back to
	// the model in one round.
	textToolResultMaxRunes = 10000
)

// voiceDialogTextSystemPrompt is the text-mode system prompt: instructions
// plus the initial snapshot, stable for the conversation (prefix caching).
// Later snapshot changes travel as ephemeral user messages, not here.
func voiceDialogTextSystemPrompt(screen, week, speaker, snapshot string) string {
	who := "пользователь"
	if strings.TrimSpace(speaker) != "" {
		who = speaker
	}
	pantryBlock := ""
	writes := "Ты ничего не записываешь сам: изменения человек увидит карточкой с вопросом и запишет их лишь когда подтвердит кнопкой. Не говори «готово» и «добавил», пока человек не ответил."
	proposalPantryOps := "pantry.upsert {name, qty?, unit?}; pantry.level {pantry_id, level}; "
	outRule := "«кончилось» — pantry.level out и shop.add"
	if screenWritesPantry(screen) {
		pantryBlock = "\n```pantry\n{\"mode\":\"merge\",\"items\":[{\"name\":\"Бананы\",\"qty\":2,\"unit\":\"pcs\"}]}\n``` — сразу записывает «Дома» (без подтверждения, отмена на карточке). Поля: mode (merge/replace), location (fridge/freezer/pantry — только если место названо), items [{name, qty, unit, change: set/add/subtract, level: have/low/out, location, expires_on}], remove [названия] (только merge). Названия сопоставит сервер, id не нужны."
		writes = "План, «Купить» и оценки ты не записываешь сам: изменения человек увидит карточкой с вопросом и запишет их лишь когда подтвердит кнопкой. Не говори «готово» и «добавил», пока человек не ответил. Что есть дома — только блоком pantry, не через proposal.\n" + voicePantryRules
		proposalPantryOps = ""
		outRule = "«кончилось» — блок pantry с level=out и shop.add"
	}
	base := `Ты — помощник семьи по еде «Покушать». Отвечай по-русски, коротко, обычным текстом. Говорит: ` + who + `. Неделя на экране: ` + week + ` (понедельник).
Все данные — план, «Дома», «Купить», кандидаты рецептов и настройки — в снимке экрана ниже. Id бери только из снимка или из результатов поиска ниже, ничего не выдумывай.
Настоящих OpenAI-инструментов у тебя нет, но есть текстовые ручки — fence-блоки, которые сервер сам выполнит и вернёт результат следующим сообщением этого же хода (пользователь блоки и результаты не видит, только строку хода «Ищу рецепты…»):
` + "```search\n{\"queries\":[{...}]}\n```" + ` — поиск рецептов по критериям (можно один запрос объектом без queries или несколько в queries, не больше 4): поля query (текст), cuisine, max_min, labels, meal (breakfast/lunch/dinner/snack), dish_type (soup, main, side, salad, porridge, breakfast, bake, dessert, drink, snack, other), include_ingredients и exclude_ingredients (списки названий продуктов), fiber_min/fiber_max, protein_min/protein_max, kcal_min/kcal_max (на порцию), limit. В этом ответе после блока поиска ничего не предлагай: сначала посмотри результаты.
` + "```regenerate\n{\"day\":\"YYYY-MM-DD\"}\n```" + ` — сервер сам перестроит один день целиком и покажет человеку карточку предложения; после результата просто объясни текстом, блок proposal не прикладывай.` + pantryBlock + `
` + writes + `
Чтобы предложить изменения, закончи ответ одним блоком (последним в ответе; после него ничего не пиши):
` + "```proposal\n{\"ops\":[...],\"memories\":[...]}\n```" + `
В блоке только ops и memories, по одному объекту на операцию, с полями её операции:
plan.set {day, slot, recipe_id}; plan.clear {day, slot}; shop.add {week, name, qty?, unit?}; shop.set_qty {week, product_key, qty, unit?}; shop.hide {week, product_key}; ` + proposalPantryOps + `feedback.set {recipe_id, stars}. Даты YYYY-MM-DD, week — понедельник. Recipe_id можно брать и из снимка, и из результатов поиска этого хода.
В shop.add и при записи «Дома» name — только название продукта, без количества и веса («Картофель», не «Картофель 3шт»); количество — числом в qty (три → 3), единица — в unit (pcs для штук, g, kg, ml, l, tbsp, tsp, pack, bunch). «Три картофелины» → {name:"Картофель", qty:3, unit:"pcs"}; не пиши количество в name и не ставь qty:1, если количество названо.
Если изменений не надо — просто ответь текстом, без блока.
` + outRule + `; «надо купить» — только shop.add. Причины «жирно», «долго», «остро», «не люблю продукт» — это memories, а не правки.
planner_instructions в снимке (prefs) — пожелания семьи для подбора. Учитывай их при выборе блюд и перестройке плана: они перевешивают разнообразие, но не аллергии, «не ем» и лимиты времени.
Если просьба непонятна или намерение неоднозначно — задай ONE короткий уточняющий вопрос текстом и ничего не предлагай: лучше переспросить, чем записать не то.`
	switch screen {
	case VoiceScreenHome:
		base += "\nЭкран «Дома»: «у нас есть X», «кончилось X» — это блок pantry; вопрос «что приготовить из этого?» — ответь текстом по pantry и candidates из снимка, без предложения, пока человек явно не попросит поставить блюдо."
	case VoiceScreenShop:
		base += "\nЭкран «Купить»: «надо купить X» и количества — по умолчанию shop-операции."
	case VoiceScreenWeek:
		base += "\nЭкран «Неделя»: вопросы и просьбы про план и готовку («что на ужин», «поставь суп в среду») — plan-операции; когда спрашивают совета — варианты из candidates снимка обычным текстом. Жалоба или просьба переделать («не нравится», «перестрой», «убери гречку в среду», «два супа подряд», запрос из поля «Что изменить?»): сначала ```search по критериям жалобы (meal/dish_type затронутых слотов, exclude_ingredients названных продуктов, max_min и границы питания, если они названы), затем закончи ответ блоком ```proposal с plan.set по КАЖДОМУ затронутому слоту — id из снимка и результатов поиска; перестройка всей недели одним proposal допустима (15–21 операция влезет). Целиком один день можно перестроить блоком ```regenerate вместо proposal. Запрос «Что изменить?» всегда заканчивай карточкой (proposal или regenerate), если изменение возможно, а не просто текстом."
	case VoiceScreenCatalog:
		base += "\nЭкран «Рецепты»: ответы про рецепты из снимка; feedback-операции — только когда прямо просят оценить или отметить."
	case VoiceScreenCook:
		base += "\nЭкран готовки: ответы про открытый рецепт и его шаги из снимка; feedback — только по прямой просьбе."
	case VoiceScreenChat:
		base += "\nЭкран «chat» (голосовое сообщение боту): экрана нет, намерение определяй по формулировке; если неясно, что менять, задай один короткий уточняющий вопрос текстом и ничего не предлагай."
	}
	if strings.TrimSpace(snapshot) != "" {
		base += "\nСнимок экрана:\n" + snapshot
	}
	return base
}

// textAnswer is one streamed text answer before proposal handling.
type textAnswer struct {
	visible          string
	blocks           []textBlock
	unterminatedKind string // "" when every block closed
	// toolCalls are structured OpenAI tool calls emitted despite the text
	// protocol (some gateways expose server-side toolsets to the model).
	// They are executed like fenced tool blocks.
	toolCalls    []voiceRoundToolCall
	finishReason string
	messageID    string
	textStarted  bool
}

// proposalsOf returns the proposal-block payloads of the answer.
func (a *textAnswer) proposalsOf() []string {
	var out []string
	for _, b := range a.blocks {
		if b.Kind == textBlockProposal {
			out = append(out, b.Payload)
		}
	}
	return out
}

// unterminated reports whether a fenced block was left open.
func (a *textAnswer) unterminated() bool { return a.unterminatedKind != "" }

// runTextDialogTurn drives one text-protocol user turn: plain streamed text,
// up to TextToolMaxRounds search/regenerate tool rounds with ephemeral
// results, one proposal block at most, one correction round on a validation
// error.
func (s *Service) runTextDialogTurn(ctx context.Context, conv *voiceConversation, userText, runID string, emit func(VoiceDialogEvent)) error {
	var snapshotMsg *agent.Message
	if fresh, err := s.voiceSnapshot(ctx, conv.userID, conv.workspace, conv.screen, conv.week, conv.recipeID); err == nil && fresh != "" && fresh != conv.snapshot {
		if conv.snapshot == "" {
			// First turn: the snapshot joins the stable system prompt.
			conv.system = voiceDialogTextSystemPrompt(conv.screen, conv.week, conv.speaker, fresh)
		} else {
			snapshotMsg = &agent.Message{Role: "user", Content: "Актуальный снимок экрана (данные изменились):\n" + fresh}
		}
		conv.snapshot = fresh
	}
	finish := func() error {
		emit(VoiceDialogEvent{Type: EventRunFinished, ThreadID: conv.id, RunID: runID})
		conv.touch(s.now())
		return nil
	}
	call := &voiceToolCall{
		svc: s, conv: conv, userText: userText,
		screen: conv.screen, week: conv.week,
		userID: conv.userID, workspace: conv.workspace,
	}
	emitNote := func(ans *textAnswer, note string) {
		if len(call.pantryApplied) > 0 {
			note = textPantryKeptNote
		}
		text := ans.visible
		if strings.TrimSpace(text) != "" {
			if !strings.HasSuffix(text, "\n") {
				note = "\n\n" + note
			}
			text += note
		} else {
			text = note
			if !ans.textStarted {
				emit(VoiceDialogEvent{Type: EventTextStart, MessageID: ans.messageID, RunID: runID})
				ans.textStarted = true
			}
		}
		ans.visible = text
		emit(VoiceDialogEvent{Type: EventTextContent, MessageID: ans.messageID, Delta: note, RunID: runID})
	}
	endText := func(ans *textAnswer) {
		if ans.textStarted {
			emit(VoiceDialogEvent{Type: EventTextEnd, MessageID: ans.messageID, RunID: runID})
		}
	}
	// toolRounds counts the executed search/regenerate rounds (bounded by
	// TextToolMaxRounds); their results ride in extra, an ephemeral part of
	// this turn's requests that is never stored in the history and never
	// emitted to the user. correctionUsed allows the one proposal
	// correction round of the original text protocol.
	var extra []agent.Message
	if pending := conv.pendingProposalMessage(); pending != nil {
		extra = append(extra, *pending)
	}
	var reads readGuard
	toolRounds := 0
	correctionUsed := false
	emptyRetries := 0
	noteFor := func(ans *textAnswer) string {
		if ans.unterminatedKind == textBlockSearch || ans.unterminatedKind == textBlockRegenerate {
			return textToolErrorNote
		}
		return textProposalErrorNote
	}
	for {
		if ctx.Err() != nil {
			emitRunError(emit, ctx.Err())
			return ctx.Err()
		}
		messages := conv.textHistory(snapshotMsg)
		messages = append(messages, extra...)
		ans, err := s.collectTextDialogAnswer(ctx, messages, runID, emit)
		if err != nil {
			endTextSoft(ans, emit)
			if ctx.Err() != nil {
				emitRunError(emit, ctx.Err())
				return ctx.Err()
			}
			emitRunError(emit, err)
			return err
		}
		proposals := ans.proposalsOf()
		var toolBlocks []textBlock
		for _, b := range ans.blocks {
			if b.Kind == textBlockSearch || b.Kind == textBlockRegenerate || b.Kind == textBlockPantry {
				toolBlocks = append(toolBlocks, b)
			}
		}
		toolBlocks = append(toolBlocks, nativeFoodToolBlocks(ans.toolCalls)...)
		empty := strings.TrimSpace(ans.visible) == "" && len(ans.blocks) == 0 && len(ans.toolCalls) == 0 && !ans.unterminated()
		if len(call.pantryApplied) > 0 && (empty || ans.unterminatedKind == textBlockPantry) {
			// «Дома» is already written and the card shows it: nothing to add.
			endText(ans)
			if strings.TrimSpace(ans.visible) != "" {
				conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
			}
			return finish()
		}
		if empty && emptyRetries == 0 {
			// Reasoning-only or truncated empty answer: one ephemeral nudge
			// before giving up with agent_invalid.
			emptyRetries++
			extra = append(extra, agent.Message{Role: "user", Content: textEmptyAnswerRetryNote})
			continue
		}
		if empty && toolRounds == 0 && !correctionUsed {
			err := voiceErr(VoiceAgentDis)
			emitRunError(emit, err)
			return err
		}
		if ans.unterminated() || len(proposals) > 1 || empty {
			emitNote(ans, noteFor(ans))
			endText(ans)
			conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
			return finish()
		}
		if len(toolBlocks) > 0 {
			if toolRounds >= TextToolMaxRounds {
				emitNote(ans, textToolErrorNote)
				endText(ans)
				conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
				return finish()
			}
			// Execute the fenced tools through the same service methods
			// (and safety filters) as the OpenAI tools, feed the compact
			// results back ephemerally and continue the turn. A proposal
			// block in the same answer is not created yet: the model
			// re-emits it next round with ids from the results.
			endText(ans)
			conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
			result := s.executeTextToolBlocks(ctx, call, toolBlocks, &reads, runID, emit)
			extra = append(extra, agent.Message{Role: "user", Content: result})
			toolRounds++
			continue
		}
		if len(proposals) == 0 {
			endText(ans)
			conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
			return finish()
		}
		proposal, reason, hardErr := s.createTextProposal(ctx, conv, userText, ans.visible, proposals[0])
		if hardErr != nil {
			endText(ans)
			conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
			emitRunError(emit, hardErr)
			return hardErr
		}
		if reason == textProposalMalformed {
			emitNote(ans, textProposalErrorNote)
			endText(ans)
			conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
			return finish()
		}
		if reason != "" && !correctionUsed {
			// One correction round: the exact validation error back to the
			// model, as in the one-shot voice flow.
			correctionUsed = true
			endText(ans)
			conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
			conv.appendMessage(agent.Message{Role: "user", Content: "Предыдущий ответ отклонён: " + reason + ". Исправь ошибку, ответь текстом и при необходимости заверши ответ блоком ```proposal по схеме."})
			continue
		}
		if reason != "" {
			emitNote(ans, textProposalErrorNote)
			endText(ans)
			conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
			return finish()
		}
		endText(ans)
		conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
		conv.appendMessage(agent.Message{Role: "user", Content: "[Предложение создано и показано пользователю карточкой; изменения запишутся, только когда он подтвердит их кнопкой на карточке.]"})
		s.presentVoiceProposal(ctx, conv, proposal, emit)
		return finish()
	}
}

// executeTextToolBlocks runs the search/regenerate/pantry blocks of one model
// answer through the same service methods as the OpenAI tools
// (execRecipeSearch over SearchRecipes, food_plan_regenerate_day over
// ProposeRegenerateDay) and returns the aggregate result message to feed
// back to the model. Progress rides the existing TOOL_CALL_START/END
// events (the web sheet labels food_recipe_search «Ищу рецепты»); a
// regenerate proposal is emitted as the usual CUSTOM proposal card at once.
// Malformed blocks become error results the model can correct next round —
// they never reach the user-visible text.
func (s *Service) executeTextToolBlocks(ctx context.Context, call *voiceToolCall, blocks []textBlock, reads *readGuard, runID string, emit func(VoiceDialogEvent)) string {
	conv := call.conv
	var parts []string
	executed := blocks
	if len(executed) > textToolMaxBlocksPerAnswer {
		parts = append(parts, fmt.Sprintf("[tools] В этом ответе блоков больше %d — выполнила только первые.", textToolMaxBlocksPerAnswer))
		executed = executed[:textToolMaxBlocksPerAnswer]
	}
	toolEvent := func(name string, run func() (string, *Proposal)) string {
		id := uuid.NewString()
		emit(VoiceDialogEvent{Type: EventToolCallStart, ToolCallID: id, ToolName: name, RunID: runID})
		result, proposal := run()
		emit(VoiceDialogEvent{Type: EventToolCallEnd, ToolCallID: id, ToolName: name, RunID: runID})
		if proposal != nil {
			s.presentVoiceProposal(ctx, conv, *proposal, emit)
		}
		return result
	}
	for _, b := range executed {
		if ctx.Err() != nil {
			break
		}
		switch b.Kind {
		case textBlockSearch:
			queries, err := parseTextSearchQueries(b.Payload)
			if err != nil {
				result := toolEvent("food_recipe_search", func() (string, *Proposal) {
					return compactVoiceResult(map[string]any{"error": "Блок search не читается: " + err.Error()}), nil
				})
				parts = append(parts, "[search] "+result)
				continue
			}
			if len(queries) > textSearchMaxQueries {
				parts = append(parts, fmt.Sprintf("[search] Запросов больше %d — выполнила только первые.", textSearchMaxQueries))
				queries = queries[:textSearchMaxQueries]
			}
			if len(queries) == 0 {
				parts = append(parts, `[search] {"error":"В блоке search нет ни одного запроса."}`)
				continue
			}
			for i, q := range queries {
				q := q
				key, _ := json.Marshal(q)
				if reads.repeated("food_recipe_search", key) {
					parts = append(parts, fmt.Sprintf("[search %d] %s", i+1, repeatedReadNote))
					continue
				}
				result := toolEvent("food_recipe_search", func() (string, *Proposal) {
					out, err := s.execRecipeSearch(ctx, call, q, 6, 10)
					reads.ran(true, "food_recipe_search", key, out, err)
					if err != nil {
						return compactVoiceResult(map[string]any{"error": err.Error()}), nil
					}
					return out, nil
				})
				parts = append(parts, fmt.Sprintf("[search %d] %s", i+1, result))
			}
		case textBlockRegenerate:
			result := toolEvent("food_plan_regenerate_day", func() (string, *Proposal) {
				out, proposal, err := s.runVoiceTool(ctx, call, "food_plan_regenerate_day", json.RawMessage(b.Payload))
				reads.ran(false, "food_plan_regenerate_day", nil, "", err)
				if err != nil {
					return compactVoiceResult(map[string]any{"error": err.Error()}), nil
				}
				return out, proposal
			})
			parts = append(parts, "[regenerate] "+result)
		case textBlockPantry:
			// The result rides the events too: the chat draws the change card
			// with its undo button from it.
			id := uuid.NewString()
			emit(VoiceDialogEvent{Type: EventToolCallStart, ToolCallID: id, ToolName: toolPantryUpdate, RunID: runID})
			result, _, err := s.runVoiceTool(ctx, call, toolPantryUpdate, json.RawMessage(b.Payload))
			if err != nil {
				result = compactVoiceResult(map[string]any{"error": err.Error()})
			}
			args := ""
			if json.Valid([]byte(b.Payload)) {
				args = strings.TrimSpace(b.Payload)
			}
			emit(VoiceDialogEvent{Type: EventToolCallEnd, ToolCallID: id, ToolName: toolPantryUpdate, ToolArgs: args, RunID: runID})
			emit(VoiceDialogEvent{Type: EventToolCallResult, ToolCallID: id, Result: result, RunID: runID})
			parts = append(parts, "[pantry] "+result)
		}
	}
	joined := strings.Join(parts, "\n")
	if len([]rune(joined)) > textToolResultMaxRunes {
		joined = truncRunes(joined, textToolResultMaxRunes) + "\n[результат обрезан]"
	}
	return "[Результаты инструментов из блоков search/regenerate (пользователь их не видит; бери id рецептов оттуда и из снимка, ничего не выдумывай):\n" +
		joined +
		"\nТеперь ответь снова по-русски: если нужна карточка — заверши ответ блоком ```proposal с id из снимка или результатов поиска; если regenerate уже создал карточку — просто объясни текстом; после pantry — одна короткая фраза и при неполном списке вопрос про untouched, блок pantry не повторяй.]"
}

// parseTextSearchQueries strictly decodes one ```search payload: either
// {"queries":[{...},...]}, one criteria object, or a bare array of them.
// Unknown fields are an error (the model can correct it next round).
func parseTextSearchQueries(payload string) ([]recipeSearchArgs, error) {
	trimmed := strings.TrimSpace(payload)
	if trimmed == "" {
		return nil, errors.New("пустой блок")
	}
	decodeOne := func(raw string, out any) error {
		dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(out); err != nil {
			return err
		}
		if dec.More() {
			return errors.New("лишние данные после JSON")
		}
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var queries []recipeSearchArgs
		if err := decodeOne(trimmed, &queries); err != nil {
			return nil, err
		}
		return queries, nil
	}
	var wrapper struct {
		Queries []json.RawMessage `json:"queries"`
	}
	if err := decodeOne(trimmed, &wrapper); err == nil && wrapper.Queries != nil {
		queries := make([]recipeSearchArgs, 0, len(wrapper.Queries))
		for _, raw := range wrapper.Queries {
			var q recipeSearchArgs
			if err := decodeVoiceToolArgs(raw, &q); err != nil {
				return nil, err
			}
			queries = append(queries, q)
		}
		return queries, nil
	}
	var single recipeSearchArgs
	if err := decodeOne(trimmed, &single); err != nil {
		return nil, err
	}
	return []recipeSearchArgs{single}, nil
}

func endTextSoft(ans *textAnswer, emit func(VoiceDialogEvent)) {
	if ans != nil && ans.textStarted {
		emit(VoiceDialogEvent{Type: EventTextEnd, MessageID: ans.messageID})
	}
}

// textHistory builds the request history: the stable system prompt, the
// stored turns, and (when given) the ephemeral snapshot refresh just before
// the current user turn. The refresh is not stored in the history.
func (c *voiceConversation) textHistory(snapshotMsg *agent.Message) []agent.Message {
	out := make([]agent.Message, 0, len(c.messages)+2)
	out = append(out, agent.Message{Role: "system", Content: c.systemPrompt()})
	if snapshotMsg == nil || len(c.messages) == 0 {
		out = append(out, c.messages...)
		return out
	}
	out = append(out, c.messages[:len(c.messages)-1]...)
	out = append(out, *snapshotMsg)
	out = append(out, c.messages[len(c.messages)-1])
	return out
}

// nativeFoodToolBlocks maps structured OpenAI tool calls emitted in the
// text protocol to the equivalent fenced tool blocks of the food screens.
func nativeFoodToolBlocks(calls []voiceRoundToolCall) []textBlock {
	var out []textBlock
	for _, tc := range calls {
		args := string(tc.Arguments)
		if strings.TrimSpace(args) == "" || !json.Valid(tc.Arguments) {
			args = "{}"
		}
		switch tc.Name {
		case "food_recipe_search":
			out = append(out, textBlock{Kind: textBlockSearch, Payload: args})
		case "food_plan_regenerate_day":
			out = append(out, textBlock{Kind: textBlockRegenerate, Payload: args})
		case toolPantryUpdate:
			out = append(out, textBlock{Kind: textBlockPantry, Payload: args})
		case "food_propose":
			var payload struct {
				Ops      json.RawMessage `json:"ops"`
				Memories json.RawMessage `json:"memories"`
			}
			if err := json.Unmarshal(tc.Arguments, &payload); err == nil {
				raw, _ := json.Marshal(map[string]json.RawMessage{
					"ops":      payload.Ops,
					"memories": payload.Memories,
				})
				out = append(out, textBlock{Kind: textBlockProposal, Payload: string(raw)})
			}
		}
	}
	return out
}

// collectTextDialogAnswer streams one text answer (or falls back to one-shot
// Complete), emitting text/reasoning events with proposal blocks filtered
// out. Structured OpenAI tool calls are kept in ans.toolCalls so callers can
// execute them like fenced tools; the caller ends the text message so an
// error note can still join it.
func (s *Service) collectTextDialogAnswer(ctx context.Context, messages []agent.Message, runID string, emit func(VoiceDialogEvent)) (*textAnswer, error) {
	ans := &textAnswer{messageID: uuid.NewString()}
	filter := &toolFenceFilter{}
	var visible strings.Builder
	emitVisible := func(text string) {
		if text == "" {
			return
		}
		if !ans.textStarted {
			emit(VoiceDialogEvent{Type: EventTextStart, MessageID: ans.messageID, RunID: runID})
			ans.textStarted = true
		}
		visible.WriteString(text)
		emit(VoiceDialogEvent{Type: EventTextContent, MessageID: ans.messageID, Delta: text, RunID: runID})
	}
	type toolAcc struct{ id, name, args string }
	var accs map[int]*toolAcc
	var order []int
	flushTools := func() []voiceRoundToolCall {
		sort.Ints(order)
		out := make([]voiceRoundToolCall, 0, len(order))
		for _, idx := range order {
			a := accs[idx]
			if a == nil {
				continue
			}
			id := a.id
			if id == "" {
				id = fmt.Sprintf("call_%d_%d", idx, time.Now().UnixNano()%100000)
			}
			args := json.RawMessage(a.args)
			if len(bytes.TrimSpace(args)) == 0 || !json.Valid(args) {
				args = json.RawMessage(`{}`)
			}
			out = append(out, voiceRoundToolCall{ID: id, Name: a.name, Arguments: args})
		}
		return out
	}
	reasoningEmitted := false
	req := agent.ChatRequest{Messages: messages}
	if chat, ok := s.voiceChat.(streamChat); ok {
		if deltas, err := chat.StreamComplete(ctx, req); err == nil {
			got := false
			accs = map[int]*toolAcc{}
			for delta := range deltas {
				if delta.Reasoning != "" {
					got = true
					reasoningEmitted = true
					emit(VoiceDialogEvent{Type: EventCustom, Name: CustomReasoning, Value: map[string]string{"delta": delta.Reasoning}, RunID: runID})
				}
				if delta.Content != "" {
					got = true
					emitVisible(filter.Push(delta.Content))
				}
				if delta.ToolName != "" || delta.ToolArgsDelta != "" || delta.ToolID != "" {
					got = true
					a := accs[delta.ToolIndex]
					if a == nil {
						a = &toolAcc{}
						accs[delta.ToolIndex] = a
						order = append(order, delta.ToolIndex)
					}
					if delta.ToolID != "" {
						a.id = delta.ToolID
					}
					if delta.ToolName != "" {
						a.name = delta.ToolName
					}
					a.args += delta.ToolArgsDelta
				}
				if delta.FinishReason != "" {
					ans.finishReason = delta.FinishReason
				}
				if ctx.Err() != nil {
					ans.visible = visible.String()
					return ans, ctx.Err()
				}
			}
			tail, blocks, unterminatedKind := filter.Finish()
			emitVisible(tail)
			ans.visible = visible.String()
			ans.blocks = blocks
			ans.unterminatedKind = unterminatedKind
			ans.toolCalls = flushTools()
			if got && (ans.visible != "" || len(blocks) > 0 || unterminatedKind != "" || len(ans.toolCalls) > 0) {
				return ans, nil
			}
			if ctx.Err() != nil {
				return ans, ctx.Err()
			}
			// An empty stream falls back to the one-shot completion below.
			filter = &toolFenceFilter{}
			visible.Reset()
			ans.textStarted = false
			ans.blocks = nil
			ans.unterminatedKind = ""
			ans.toolCalls = nil
			ans.finishReason = ""
			accs = nil
			order = nil
		}
	}
	resp, err := s.voiceChat.Complete(ctx, req)
	if err != nil {
		ans.visible = visible.String()
		return ans, voiceErr(VoiceAgentFail)
	}
	if resp.Reasoning != "" && !reasoningEmitted {
		emit(VoiceDialogEvent{Type: EventCustom, Name: CustomReasoning, Value: map[string]string{"delta": resp.Reasoning}, RunID: runID})
	}
	ans.finishReason = resp.FinishReason
	emitVisible(filter.Push(resp.Content))
	tail, blocks, unterminatedKind := filter.Finish()
	emitVisible(tail)
	ans.visible = visible.String()
	ans.blocks = blocks
	ans.unterminatedKind = unterminatedKind
	for i, tc := range resp.ToolCalls {
		id := tc.ID
		if id == "" {
			id = fmt.Sprintf("call_%d_%d", i, time.Now().UnixNano()%100000)
		}
		args := tc.Arguments
		if len(bytes.TrimSpace(args)) == 0 || !json.Valid(args) {
			args = json.RawMessage(`{}`)
		}
		ans.toolCalls = append(ans.toolCalls, voiceRoundToolCall{ID: id, Name: tc.Name, Arguments: args})
	}
	return ans, nil
}

// textProposalMalformed marks a block whose JSON does not decode: the user
// sees the error note, no correction round is spent on gibberish.
const textProposalMalformed = "\x00malformed"

// createTextProposal validates one block through CreateProposal. It returns
// a proposal, a correction reason ("" on success, textProposalMalformed for
// undecodable JSON), or a hard error.
func (s *Service) createTextProposal(ctx context.Context, conv *voiceConversation, userText, visible, payload string) (Proposal, string, error) {
	parsed, err := parseTextProposal(payload)
	if err != nil {
		return Proposal{}, textProposalMalformed, nil
	}
	if len(parsed.Ops) == 0 && len(parsed.Memories) == 0 {
		return Proposal{}, "В блоке proposal нет ни одной операции и ни одной заметки (ops и memories пустые).", nil
	}
	explanation := strings.TrimSpace(visible)
	if explanation == "" {
		explanation = "Предлагаю изменения."
	} else {
		explanation = truncRunes(explanation, 300)
	}
	screen := conv.screen
	transcript := userText
	proposal, err := s.CreateProposal(ctx, conv.userID, conv.workspace, ProposalInput{
		Source: "voice", Screen: &screen, Transcript: &transcript,
		Explanation: explanation, Ops: parsed.Ops, Memories: parsed.Memories,
	})
	if err != nil {
		var verr *ValidationError
		var uerr *UnsafeRecipeError
		var cerr *ConflictError
		switch {
		case errors.As(err, &verr):
			return Proposal{}, verr.Message, nil
		case errors.As(err, &uerr):
			names := make([]string, 0, len(uerr.Members))
			for _, m := range uerr.Members {
				if m.DisplayName != "" {
					names = append(names, m.DisplayName)
				}
			}
			if len(names) == 0 {
				return Proposal{}, err.Error(), nil
			}
			return Proposal{}, "Рецепт небезопасен для участников: " + strings.Join(names, ", ") + ".", nil
		case errors.As(err, &cerr):
			return Proposal{}, err.Error(), nil
		default:
			return Proposal{}, "", err
		}
	}
	return proposal, "", nil
}
