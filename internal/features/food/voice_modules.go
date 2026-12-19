package food

// Cross-module voice assistant bridge. Food owns the LiveKit dialog
// infrastructure (conversation history, streaming protocol, proposals and
// audio turns); the other WebApp modules plug in their tools and context
// snapshots through this interface. The implementation lives outside this
// package (internal/assistant) and usually bridges to the feature MCP tools.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// VoiceModuleAssistant gives the voice dialog the tools and screen context of
// the non-food modules.
type VoiceModuleAssistant interface {
	// Tools returns the stable OpenAI tool definitions of one module screen.
	Tools(ctx context.Context, userID, workspaceID, screen string) ([]agent.Tool, error)
	// Snapshot returns the compact Russian JSON context of the screen (date,
	// time zone, current workspace, ...).
	Snapshot(ctx context.Context, userID, workspaceID, screen, timezone string) (string, error)
	// Run executes one tool call for the user and returns the compact JSON
	// result (or an error the model can read and correct).
	Run(ctx context.Context, userID, workspaceID, screen, name string, args json.RawMessage) (string, error)
}

// WithVoiceModules wires the cross-module assistant tools.
func WithVoiceModules(module VoiceModuleAssistant) Option {
	return func(s *Service) {
		if module != nil {
			s.voiceModules = module
		}
	}
}

// screenIsModule reports whether the screen belongs to another module rather
// than to «Покушать».
func screenIsModule(screen string) bool {
	switch screen {
	case VoiceScreenReminders, VoiceScreenCraft, VoiceScreenProfile:
		return true
	default:
		return false
	}
}

// screenWorkspaceApp returns the workspace mini-app of a screen, or "" for
// the profile screen which needs no workspace.
func screenWorkspaceApp(screen string) string {
	switch screen {
	case VoiceScreenReminders:
		return "reminders"
	case VoiceScreenCraft:
		return "warehouse"
	case VoiceScreenProfile:
		return ""
	default:
		return "food"
	}
}

// voiceModuleSystemPrompt builds the stable system prompt of a module dialog.
// In the text protocol the tool catalogue is included because the model has
// no structured function-calling channel; in OpenAI mode the tools travel in
// the request itself.
func voiceModuleSystemPrompt(screen, speaker, snapshot string, tools []agent.Tool, textProtocol bool) string {
	who := "пользователь"
	if strings.TrimSpace(speaker) != "" {
		who = speaker
	}
	base := `Ты — помощник Cublyverse в разделе ` + voiceModuleTitle(screen) + `. Отвечай по-русски, коротко, обычным текстом. Говорит: ` + who + `.
Правила:
- Сначала посмотри нужные данные инструментами, потом отвечай или меняй. Id, имена и пространства бери только из результатов инструментов и контекста ниже, ничего не выдумывай.
- Если просьба непонятна или неоднозначна — задай один короткий уточняющий вопрос и ничего не меняй.
- Не говори «готово», пока инструмент не выполнился успешно. Если инструмент вернул ошибку, кратко объясни её и при необходимости уточни.
`
	switch screen {
	case VoiceScreenReminders:
		base += `Раздел «Напоминания»: создавай, меняй, отмечай и удаляй напоминания инструментами reminders_*.
Текущие дата, время и часовой пояс — в контексте: используй их для слов «сегодня», «завтра», «через час». В reminders_create/update поле time — ISO 8601 с явным смещением (например 2026-12-19T21:00:00+03:00); для разового напоминания date — YYYY-MM-DD; повторение задаётся repeat (once/daily/weekly/monthly/yearly), weekdays (mon..sun или 1..7), month_days, nth_weekday, interval, until/count. В инструменты с параметром space передавай id текущего пространства из контекста, если пользователь не назвал другое (spaces_list перечислит все). Напоминания создаются и меняются сразу после вызова инструмента.`
	case VoiceScreenCraft:
		base += `Раздел «Склад»: отвечай про запасы, материалы, каталог, проекты и закупки и меняй их инструментами craft_*. В инструменты с параметром space передавай id текущего пространства из контекста, если пользователь не назвал другой склад. Остатки ищи через craft_inventory_list (при необходимости q, category, manufacturer, max_qty), материалы — через craft_catalog_search, справочники — через craft_reference. Изменения остатков — craft_stock_adjust (delta), craft_stock_set, craft_stock_remove; они выполняются сразу после вызова инструмента.`
	case VoiceScreenProfile:
		base += `Раздел «Профиль»: отвечай про аккаунт, привязки, доставку напоминаний, пространства и токены MCP. Используй профильные инструменты (profile_get, profile_tokens_list, profile_token_create, profile_token_revoke, profile_update_delivery) и spaces_list/whoami. Создавай или отзывай токен только по явной просьбе; доступные области: profile:read, reminders:read, reminders:write, craft:read, craft:write, food:read, food:propose. Секрет нового токена показывай один раз и предупреди, что он больше не будет показан.`
	}
	if textProtocol {
		base += `
У тебя нет настоящих function-calling инструментов: вызывай серверные инструменты fenced-блоком (сервер выполнит его и вернёт результат в этом же ходе, пользователь блока не увидит):
` + "```tool\n{\"name\":\"имя_инструмента\",\"arguments\":{...}}\n```" + `
Можно несколько блоков; не придумывай имена инструментов, бери их из списка ниже. После результата ответь пользователю текстом. Не используй блоки proposal/search/regenerate.
Доступные инструменты:`
		for _, tool := range tools {
			base += fmt.Sprintf("\n- %s: %s\n  Аргументы (JSON Schema): %s", tool.Name, strings.TrimSpace(tool.Description), string(tool.Parameters))
		}
	} else {
		base += "\nИзменения выполняй вызовом доступных функций (tools); не пиши JSON-блоки в видимом ответе."
	}
	if strings.TrimSpace(snapshot) != "" {
		base += "\n\nКонтекст экрана (JSON):\n" + snapshot
	}
	return base
}

func voiceModuleTitle(screen string) string {
	switch screen {
	case VoiceScreenReminders:
		return "«Напоминания»"
	case VoiceScreenCraft:
		return "«Склад»"
	case VoiceScreenProfile:
		return "«Профиль»"
	default:
		return "Cublyverse"
	}
}
