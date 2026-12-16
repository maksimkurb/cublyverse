package food

// Text tool protocol of the voice dialog (FOOD_AGENT_TOOLS=text, the
// default): the Hermes gateway streams plain text but ignores client OpenAI
// tools, so the model answers in text only and proposes changes with one
// fenced ```proposal block (voice_proposal_fence.go). The stable system
// prompt carries the instructions plus the initial context snapshot; a
// changed snapshot is refreshed per turn as an ephemeral user message that
// is not stored in the history. A proposal goes through the same
// CreateProposal validation as the tools mode and nothing is written until
// the user accepts the card.

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// textProposalErrorNote is shown in the chat (never raw JSON) when a
// proposal block is malformed or unterminated, or still invalid after the
// one correction round.
const textProposalErrorNote = "Не получилось оформить предложение: ассистент прислал его в непонятном виде. Ничего не записано — попробуйте ещё раз."

// voiceDialogTextSystemPrompt is the text-mode system prompt: instructions
// plus the initial snapshot, stable for the conversation (prefix caching).
// Later snapshot changes travel as ephemeral user messages, not here.
func voiceDialogTextSystemPrompt(screen, week, speaker, snapshot string) string {
	who := "пользователь"
	if strings.TrimSpace(speaker) != "" {
		who = speaker
	}
	base := `Ты — помощник семьи по еде «Покушать». Отвечай по-русски, коротко, обычным текстом. Говорит: ` + who + `. Неделя на экране: ` + week + ` (понедельник).
Инструментов у тебя нет: все данные — план, «Дома», «Купить», кандидаты рецептов и настройки — в снимке экрана ниже. Id бери только из снимка, ничего не выдумывай.
Ты ничего не записываешь сам: изменения человек увидит карточкой и запишет их лишь когда нажмёт «Принять». Не говори «готово», пока карточка не принята.
Чтобы предложить изменения, закончи ответ одним блоком (последним в ответе; после него ничего не пиши):
` + "```proposal\n{\"ops\":[...],\"memories\":[...]}\n```" + `
В блоке только ops и memories, по одному объекту на операцию, с полями её операции:
plan.set {day, slot, recipe_id}; plan.clear {day, slot}; shop.add {week, name}; shop.set_qty {week, product_key, qty}; shop.hide {week, product_key}; pantry.upsert {name}; pantry.level {pantry_id, level}; feedback.set {recipe_id, stars}. Даты YYYY-MM-DD, week — понедельник.
Если изменений не надо — просто ответь текстом, без блока.
«кончилось» — pantry.level out и shop.add; «надо купить» — только shop.add. Причины «жирно», «долго», «остро», «не люблю продукт» — это memories, а не правки.
planner_instructions в снимке (prefs) — пожелания семьи для подбора. Учитывай их при выборе блюд и перестройке плана: они перевешивают разнообразие, но не аллергии, «не ем» и лимиты времени.
Если просьба непонятна или намерение неоднозначно — задай ONE короткий уточняющий вопрос текстом и ничего не предлагай: лучше переспросить, чем записать не то.`
	switch screen {
	case VoiceScreenHome:
		base += "\nЭкран «Дома»: «у нас есть X», «кончилось X» — по умолчанию pantry-операции; вопрос «что приготовить из этого?» — ответь текстом по pantry и candidates из снимка, без предложения, пока человек явно не попросит поставить блюдо."
	case VoiceScreenShop:
		base += "\nЭкран «Купить»: «надо купить X» и количества — по умолчанию shop-операции."
	case VoiceScreenWeek:
		base += "\nЭкран «Неделя»: вопросы и просьбы про план и готовку («что на ужин», «поставь суп в среду») — plan-операции; когда спрашивают совета — варианты из candidates снимка обычным текстом. Жалоба на блюда дня («два супа подряд», «убери гречку в среду») — правки plan.set/plan.clear по слотам из candidates снимка, по одному на слот."
	case VoiceScreenCatalog:
		base += "\nЭкран «Рецепты»: ответы про рецепты из снимка; feedback-операции — только когда прямо просят оценить или отметить."
	case VoiceScreenCook:
		base += "\nЭкран готовки: ответы про открытый рецепт и его шаги из снимка; feedback — только по прямой просьбе."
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
	messageID        string
	textStarted      bool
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
// one proposal block at most, one correction round on a validation error.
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
	emitNote := func(ans *textAnswer) {
		note := textProposalErrorNote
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
	for attempt := 0; attempt < 2; attempt++ {
		if ctx.Err() != nil {
			emitRunError(emit, ctx.Err())
			return ctx.Err()
		}
		ans, err := s.collectTextDialogAnswer(ctx, conv.textHistory(snapshotMsg), runID, emit)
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
		empty := strings.TrimSpace(ans.visible) == "" && len(ans.blocks) == 0 && !ans.unterminated()
		if empty && attempt == 0 {
			err := voiceErr(VoiceAgentDis)
			emitRunError(emit, err)
			return err
		}
		if ans.unterminated() || len(proposals) > 1 || empty {
			emitNote(ans)
			endText(ans)
			conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
			return finish()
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
			emitNote(ans)
			endText(ans)
			conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
			return finish()
		}
		if reason != "" && attempt == 0 {
			// One correction round: the exact validation error back to the
			// model, as in the one-shot voice flow.
			endText(ans)
			conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
			conv.appendMessage(agent.Message{Role: "user", Content: "Предыдущий ответ отклонён: " + reason + ". Исправь ошибку, ответь текстом и при необходимости заверши ответ блоком ```proposal по схеме."})
			continue
		}
		if reason != "" {
			emitNote(ans)
			endText(ans)
			conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
			return finish()
		}
		endText(ans)
		conv.appendMessage(agent.Message{Role: "assistant", Content: ans.visible})
		conv.appendMessage(agent.Message{Role: "user", Content: "[Предложение создано и показано пользователю карточкой; изменения запишутся, только когда он нажмёт «Принять».]"})
		emit(VoiceDialogEvent{Type: EventCustom, Name: CustomProposal, Value: proposal})
		return finish()
	}
	return finish()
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
	out = append(out, agent.Message{Role: "system", Content: c.system})
	if snapshotMsg == nil || len(c.messages) == 0 {
		out = append(out, c.messages...)
		return out
	}
	out = append(out, c.messages[:len(c.messages)-1]...)
	out = append(out, *snapshotMsg)
	out = append(out, c.messages[len(c.messages)-1])
	return out
}

// collectTextDialogAnswer streams one text answer (or falls back to one-shot
// Complete), emitting text/reasoning events with proposal blocks filtered
// out. The caller ends the text message so an error note can still join it.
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
	req := agent.ChatRequest{Messages: messages}
	if chat, ok := s.voiceChat.(streamChat); ok {
		if deltas, err := chat.StreamComplete(ctx, req); err == nil {
			got := false
			for delta := range deltas {
				if delta.Reasoning != "" {
					got = true
					emit(VoiceDialogEvent{Type: EventCustom, Name: CustomReasoning, Value: map[string]string{"delta": delta.Reasoning}, RunID: runID})
				}
				if delta.Content != "" {
					got = true
					emitVisible(filter.Push(delta.Content))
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
			if got && (ans.visible != "" || len(blocks) > 0 || unterminatedKind != "") {
				return ans, nil
			}
			if ctx.Err() != nil {
				return ans, ctx.Err()
			}
			// An empty stream falls back to the one-shot completion below.
			filter = &toolFenceFilter{}
			visible.Reset()
			ans.textStarted = false
		}
	}
	resp, err := s.voiceChat.Complete(ctx, req)
	if err != nil {
		ans.visible = visible.String()
		return ans, voiceErr(VoiceAgentFail)
	}
	emitVisible(filter.Push(resp.Content))
	tail, blocks, unterminatedKind := filter.Finish()
	emitVisible(tail)
	ans.visible = visible.String()
	ans.blocks = blocks
	ans.unterminatedKind = unterminatedKind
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
