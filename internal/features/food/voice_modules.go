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
	who := "the user"
	if strings.TrimSpace(speaker) != "" {
		who = speaker
	}
	base := `You are the general Cublyverse assistant: reminders, to-do lists, craft stock, profile. Always reply to the user in Russian: short, plain text. Speaker: ` + who + `.
The user is on the screen ` + voiceModuleTitle(screen) + `. That is only a hint: the request is probably about it, but not necessarily (e.g. from the stock screen they may ask to set a reminder "buy thread"). If a request is clearly about another module, work with it without needless questions.
Rules:
- Look up the data with tools first, then answer or change. Take ids, names and spaces only from tool results and the context below; never invent them.
- Save calls: for many items use one batch call (craft_stock_check, craft_wishlist_add_many), not one per item. Make independent calls in the same step. 1-3 calls are usually enough.
- If the request is unclear or ambiguous, ask one short question and change nothing.
- Never say "done" before the tool succeeded. If a tool returns an error, explain it briefly and clarify if needed.
- For tools with a space parameter pass the current space id from the context unless the user named another (spaces_list lists them all).`
	hints := map[string]string{
		ModuleReminders: `
Reminders (reminders_*): the current date, time and timezone are in the context; use them for "today", "tomorrow", "in an hour". In reminders_create/update, time is ISO 8601 with an explicit offset (e.g. 2026-12-19T21:00:00+03:00); a one-off reminder has date YYYY-MM-DD; repetition is repeat (once/daily/weekly/monthly/yearly), weekdays (mon..sun or 1..7), month_days, nth_weekday, interval, until/count. Changes apply as soon as the tool succeeds.
To-do lists (todo_*): things to do without a time ("add to the dacha list: buy paint"). todo_add takes several items at once; todo_update marks an item done. A request with a time or date is a reminder; without one, when a to-do list is named or open on the screen, it is a to-do item.`,
		ModuleCraft: `
Craft stock (craft_*): stock is craft_inventory_list (query, category, manufacturer, max_qty for "what is running out"), catalogue craft_catalog_search (query), references craft_reference. To check a thread/bead list (e.g. from a pattern or photo) use craft_stock_check with items[{manufacturer, article}]; to buy more craft_wishlist_add_many; a project shortage craft_project_shortage_to_wishlist. Stock changes: craft_stock_adjust (delta), craft_stock_set, craft_stock_remove; wishlist and projects: craft_wishlist_*, craft_project_*. All apply immediately.`,
		ModuleProfile: `
Profile: account, bindings, reminder delivery (profile_get, profile_update_delivery), MCP tokens (profile_tokens_list; creating and revoking only on the Profile screen and only on an explicit request; scopes: profile:read, reminders:read, reminders:write, craft:read, craft:write, food:read, food:propose). Show a new token's secret once and warn that it will not be shown again.`,
	}
	if textProtocol {
		for _, m := range moduleNames {
			base += hints[m]
		}
	} else {
		base += hints[moduleOfScreenName(screen)]
		base += "\nOnly the tools of the current module are loaded. For another module (" + strings.Join(moduleNames, ", ") + ") call enable_tools first; its tools appear in your next step."
	}
	if textProtocol {
		base += `
You have no real function-calling tools: call the server tools with a fenced block (the server runs it and returns the result in the same turn; the user never sees the block):
` + "```tool\n{\"name\":\"tool_name\",\"arguments\":{...}}\n```" + `
You may send several blocks; do not invent tool names, take them from the list below. After the result, answer the user in text. Do not use proposal/search/regenerate blocks.
Available tools:`
		for _, tool := range tools {
			base += fmt.Sprintf("\n- %s: %s\n  Arguments (JSON Schema): %s", tool.Name, strings.TrimSpace(tool.Description), string(tool.Parameters))
		}
	} else {
		base += "\nMake changes by calling the available functions (tools); never write JSON blocks in the visible reply."
	}
	if strings.TrimSpace(snapshot) != "" {
		base += "\n\nScreen context (JSON):\n" + snapshot
	}
	return base
}

// moduleOfScreenName maps a voice screen to its module name ("" when the
// screen has no module of its own).
func moduleOfScreenName(screen string) string {
	switch screen {
	case VoiceScreenReminders:
		return ModuleReminders
	case VoiceScreenCraft:
		return ModuleCraft
	case VoiceScreenProfile:
		return ModuleProfile
	}
	return ""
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
