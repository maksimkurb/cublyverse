package food

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// enableToolsName is the server tool with which the model loads the tools of
// another module. A chat starts with the tools of the screen's own module
// only (a request about reminders does not carry the whole craft vocabulary);
// when a request crosses modules the model enables the other one, and the
// tools join the list from the next round on.
const enableToolsName = "enable_tools"

// Module names, shared with internal/assistant.
const (
	ModuleReminders = "reminders"
	ModuleCraft     = "craft"
	ModuleProfile   = "profile"
)

var moduleNames = []string{ModuleReminders, ModuleCraft, ModuleProfile}

var enableToolsTool = agent.Tool{
	Name:        enableToolsName,
	Description: "Load the tools of other modules when the request goes beyond the current one: reminders (reminders_* and to-do lists todo_*), craft (craft_*: stock, wishlist, projects, catalogue), profile (account, delivery, tokens). They become available in your next step.",
	Parameters:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["modules"],"properties":{"modules":{"type":"array","items":{"type":"string","enum":["reminders","craft","profile"]}}}}`),
}

// moduleToolLoader is the optional capability of a VoiceModuleAssistant to
// list the tools of chosen modules.
type moduleToolLoader interface {
	ToolsFor(ctx context.Context, screen string, modules []string) ([]agent.Tool, error)
}

func (c *voiceConversation) enabledModuleList() []string {
	c.enabledMu.Lock()
	defer c.enabledMu.Unlock()
	out := make([]string, 0, len(c.enabled))
	for m := range c.enabled {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

func (c *voiceConversation) enableModules(modules []string) {
	c.enabledMu.Lock()
	defer c.enabledMu.Unlock()
	if c.enabled == nil {
		c.enabled = map[string]bool{}
	}
	for _, m := range modules {
		c.enabled[m] = true
	}
}

// moduleRoundTools is the tool list of one round of a module chat: the tools
// it started with plus those of the modules the model enabled.
func (s *Service) moduleRoundTools(ctx context.Context, conv *voiceConversation) []agent.Tool {
	enabled := conv.enabledModuleList()
	loader, ok := s.voiceModules.(moduleToolLoader)
	if !ok || len(enabled) == 0 {
		return conv.tools
	}
	extra, err := loader.ToolsFor(ctx, conv.screen, enabled)
	if err != nil {
		return conv.tools
	}
	have := make(map[string]bool, len(conv.tools))
	for _, t := range conv.tools {
		have[t.Name] = true
	}
	out := append([]agent.Tool(nil), conv.tools...)
	for _, t := range extra {
		if !have[t.Name] {
			out = append(out, t)
		}
	}
	return out
}

func runEnableTools(call *voiceToolCall, args json.RawMessage) (string, error) {
	var in struct {
		Modules []string `json:"modules"`
	}
	if err := decodeVoiceToolArgs(args, &in); err != nil {
		return "", err
	}
	valid := map[string]bool{}
	for _, m := range moduleNames {
		valid[m] = true
	}
	var good []string
	for _, m := range in.Modules {
		m = strings.TrimSpace(m)
		if !valid[m] {
			return "", fmt.Errorf("unknown module %q, use one of %s", m, strings.Join(moduleNames, ", "))
		}
		good = append(good, m)
	}
	if len(good) == 0 {
		return "", fmt.Errorf("name at least one module: %s", strings.Join(moduleNames, ", "))
	}
	call.conv.enableModules(good)
	return fmt.Sprintf(`{"enabled":%q,"note":"the tools are available from your next step"}`, strings.Join(good, ",")), nil
}
