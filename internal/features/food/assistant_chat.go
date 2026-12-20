package food

// Text chat of the shared assistant over AG-UI (POST /assistant/chat). The
// browser keeps one thread id per chat; the server maps it to the same
// in-memory conversation the LiveKit voice dialog uses, so text and voice
// share one history and one set of tools.

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// clientToolAck is the tool result the model sees for a frontend tool.
const clientToolAck = `{"ok":true,"shown":true}`

// maxClientTools bounds the frontend tools one turn may declare.
const maxClientTools = 8

var chatThreadID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// AssistantChatInput is one text turn of the shared assistant.
type AssistantChatInput struct {
	ThreadID    string
	Screen      string
	WorkspaceID string
	Week        string
	Timezone    string
	Text        string
	// History holds earlier user/assistant text of the thread, used to
	// seed a conversation the server no longer has (restart, expiry).
	History []agent.Message
	// ClientTools are the frontend tools the browser declared.
	ClientTools []agent.Tool
}

func (c *voiceConversation) setClientTools(tools []agent.Tool) {
	c.clientToolsMu.Lock()
	defer c.clientToolsMu.Unlock()
	c.clientTools = tools
}

func (c *voiceConversation) clientToolList() []agent.Tool {
	c.clientToolsMu.Lock()
	defer c.clientToolsMu.Unlock()
	return c.clientTools
}

func (c *voiceConversation) isClientTool(name string) bool {
	c.clientToolsMu.Lock()
	defer c.clientToolsMu.Unlock()
	for _, t := range c.clientTools {
		if t.Name == name {
			return true
		}
	}
	return false
}

// PresentToolName is the frontend tool the browser declares when it can draw
// cards (the web chat); LiveKit voice and the bots never declare it.
const PresentToolName = "present"

// PresentTool is the server-owned definition of the `present` tool. The
// browser only says it can draw cards (it declares a tool of this name);
// its own, much larger schema is never trusted or forwarded to the model, so
// the request stays small and the vocabulary is decided here.
var PresentTool = agent.Tool{
	Name:        PresentToolName,
	Description: "Show a card in the chat. _type is InfoCard (title, subtitle?, rows, actions?) or Checklist (title, subtitle?, items, action?). Use it only for an answer that has no ready card of its own.",
	Parameters: json.RawMessage(`{"type":"object","required":["_type","title"],"properties":{` +
		`"_type":{"type":"string","enum":["InfoCard","Checklist"]},` +
		`"title":{"type":"string"},"subtitle":{"type":"string"},` +
		`"rows":{"type":"array","maxItems":60,"description":"InfoCard rows.","items":{"type":"object","required":["title"],"properties":{"title":{"type":"string"},"subtitle":{"type":"string"},"value":{"type":"string","description":"Right side, e.g. a quantity."},"status":{"type":"string","description":"Short status pill."}}}},` +
		`"items":{"type":"array","maxItems":60,"description":"Checklist items.","items":{"type":"object","required":["title"],"properties":{"title":{"type":"string"},"subtitle":{"type":"string"},"value":{"type":"string"},"checked":{"type":"boolean"}}}},` +
		`"actions":{"type":"array","maxItems":2,"description":"InfoCard buttons.","items":{"type":"object","required":["label","action"],"properties":{"label":{"type":"string"},"action":{"type":"string","description":"Action type."}}}},` +
		`"action":{"type":"string","description":"Checklist: action type fired when a tick changes."}}}`),
}

// assistantCardsPrompt is appended to the system prompt of a turn whose
// client declared `present`: the chat draws ready cards from the results of
// the tools below, so the model must not spend tokens repeating them. It is
// stable per thread (the web chat always declares `present`), so prefix
// caching still works, and the voice path never sees it.
const assistantCardsPrompt = `Карточки в чате. Результаты этих инструментов чат сам показывает готовой карточкой: craft_stock_check, craft_wishlist_add, craft_wishlist_add_many, craft_wishlist_list, craft_inventory_list, craft_catalog_search, craft_stock_adjust, craft_stock_set, craft_stock_remove, craft_project_get, craft_project_list, craft_project_create, reminders_create, reminders_update, reminders_get, reminders_list, reminders_complete, reminders_delete, food_recipe_search, food_recipe_get, food_plan_get, food_plan_suggest, food_shopping_list, food_pantry_list, profile_token_create. После такого вызова НЕ пересказывай данные текстом (ни списком, ни таблицей, ни токен) и не рисуй их через present: хватит одной короткой фразы с выводом («Не хватает двух цветов») или вопроса. Если карточка уже всё показала, а добавить нечего, скажи это одной фразой.
Для остального, что стоит показать списком или галочками, вызови present с компонентом InfoCard {title, subtitle?, rows:[{title, subtitle?, value?, status?}], actions?:[{label, action}] (до двух кнопок)} или Checklist {title, subtitle?, items:[{title, subtitle?, value?, checked?}], action?}. Отправляй только название компонента и короткие данные, без оформления.`

// systemPrompt is the system message of a request: the stable prompt of the
// conversation, plus the cards section when the client can draw cards.
func (c *voiceConversation) systemPrompt() string {
	if c.isClientTool(PresentToolName) {
		return c.system + "\n\n" + assistantCardsPrompt
	}
	return c.system
}

// withClientTools appends the frontend tools whose names do not clash with a
// server tool (a server tool always wins).
func withClientTools(tools, client []agent.Tool) []agent.Tool {
	if len(client) == 0 {
		return tools
	}
	taken := make(map[string]bool, len(tools))
	for _, t := range tools {
		taken[t.Name] = true
	}
	out := append([]agent.Tool(nil), tools...)
	for _, t := range client {
		if !taken[t.Name] {
			out = append(out, t)
		}
	}
	return out
}

// AssistantChatTurn runs one text turn of the thread and streams the events.
// A thread the server does not know yet opens a new conversation under the
// client's thread id; a known one is retargeted when the user moved to
// another screen or workspace.
func (s *Service) AssistantChatTurn(ctx context.Context, userID string, in AssistantChatInput, emit func(VoiceDialogEvent)) error {
	in.ThreadID = strings.TrimSpace(in.ThreadID)
	if !chatThreadID.MatchString(in.ThreadID) {
		return invalid("Некорректный идентификатор чата.")
	}
	conv, err := s.chatConversation(ctx, userID, in)
	if err != nil {
		return err
	}
	tools := make([]agent.Tool, 0, len(in.ClientTools))
	for _, t := range in.ClientTools {
		if strings.TrimSpace(t.Name) == "" || len(tools) >= maxClientTools {
			continue
		}
		if t.Name == PresentToolName {
			t = PresentTool
		}
		tools = append(tools, t)
	}
	conv.setClientTools(tools)
	return s.VoiceDialogText(ctx, userID, conv.id, in.Text, emit)
}

// chatConversation returns the conversation of a chat thread, opening or
// retargeting it as needed.
func (s *Service) chatConversation(ctx context.Context, userID string, in AssistantChatInput) (*voiceConversation, error) {
	store := s.dialogStore()
	s.voiceDialogsMu.Lock()
	existing, ok := store[in.ThreadID]
	s.voiceDialogsMu.Unlock()
	if ok && existing.userID != userID {
		// Someone else's id: it looks unknown, and is never reused.
		return nil, invalid("Некорректный идентификатор чата.")
	}
	if ok && existing.screen == in.Screen && existing.workspace == in.WorkspaceID {
		return existing, nil
	}
	conv, err := s.openVoiceDialogContext(ctx, userID, in.WorkspaceID, in.Screen, in.Week, "", nil, in.Timezone)
	if err != nil {
		return nil, err
	}
	s.voiceDialogsMu.Lock()
	defer s.voiceDialogsMu.Unlock()
	delete(store, conv.id)
	conv.id = in.ThreadID
	switch {
	case ok:
		conv.messages = existing.messages
	default:
		for _, m := range in.History {
			conv.messages = append(conv.messages, m)
		}
	}
	store[conv.id] = conv
	return conv, nil
}
