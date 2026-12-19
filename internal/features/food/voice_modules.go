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
	base := `Ты — общий помощник Cublyverse: напоминания, склад рукоделия, профиль. Отвечай по-русски, коротко, обычным текстом. Говорит: ` + who + `.
Пользователь сейчас в разделе ` + voiceModuleTitle(screen) + `. Это только подсказка: скорее всего речь о нём, но не обязательно (например, из «Склада» можно попросить поставить напоминание «купить нитки»). Если просьба явно про другой раздел — работай с ним, ничего не уточняй зря.
Правила:
- Сначала посмотри нужные данные инструментами, потом отвечай или меняй. Id, имена и пространства бери только из результатов инструментов и контекста ниже, ничего не выдумывай.
- Экономь вызовы: нужно проверить или добавить много позиций — один пакетный вызов (craft_stock_check, craft_wishlist_add_many), а не по одному на позицию. Независимые вызовы делай в одном ответе. Обычно хватает 1–3 вызовов.
- Если просьба непонятна или неоднозначна — задай один короткий уточняющий вопрос и ничего не меняй.
- Не говори «готово», пока инструмент не выполнился успешно. Если инструмент вернул ошибку, кратко объясни её и при необходимости уточни.
- В инструменты с параметром space передавай id текущего пространства из контекста, если пользователь не назвал другое (spaces_list перечислит все).
Напоминания (reminders_*): текущие дата, время и часовой пояс — в контексте, используй их для слов «сегодня», «завтра», «через час». В reminders_create/update поле time — ISO 8601 с явным смещением (например 2026-12-19T21:00:00+03:00); для разового напоминания date — YYYY-MM-DD; повторение задаётся repeat (once/daily/weekly/monthly/yearly), weekdays (mon..sun или 1..7), month_days, nth_weekday, interval, until/count. Напоминания создаются и меняются сразу после вызова инструмента.
Склад (craft_*): остатки — craft_inventory_list (query, category, manufacturer, max_qty — для «что заканчивается»), каталог — craft_catalog_search (query), справочники — craft_reference. Нужно проверить список нитей/бусин (например по схеме или фото) — craft_stock_check с items[{manufacturer, article}]; докупить — craft_wishlist_add_many; нехватку проекта — craft_project_shortage_to_wishlist. Остатки меняют craft_stock_adjust (delta), craft_stock_set, craft_stock_remove, вишлист и проекты — craft_wishlist_*, craft_project_*; всё выполняется сразу после вызова.
Профиль: аккаунт, привязки, доставка напоминаний (profile_get, profile_update_delivery), токены MCP (profile_tokens_list; создание и отзыв — только на экране «Профиль» и только по явной просьбе; области: profile:read, reminders:read, reminders:write, craft:read, craft:write, food:read, food:propose). Секрет нового токена показывай один раз и предупреди, что он больше не будет показан.`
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
