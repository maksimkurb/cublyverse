// Package assistant supplies the MCP-backed tools and screen context of the
// shared voice/chat assistant in the non-food WebApp modules (reminders,
// craft supplies and profile). The voice dialog itself stays in
// internal/features/food; it calls this service through
// food.VoiceModuleAssistant. Every data change still goes through the same
// services and MCP tools as the rest of Cublyverse, with the caller's identity.
package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/mcpserver"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

const (
	// maxToolResultRunes bounds one tool result fed back to the voice model.
	maxToolResultRunes = 8000
	// defaultProfileScopes is used when profile_token_create is called without
	// explicit scopes: the same sensible default as the WebApp token form.
	defaultProfileScopes = "profile:read,reminders:read,reminders:write"
)

// Service implements food.VoiceModuleAssistant for the non-food screens.
type Service struct {
	mcp        *mcpserver.Server
	auth       *auth.Service
	workspaces *workspace.Service
	now        func() time.Time

	docsMu sync.Mutex
	docs   []mcpserver.ToolDoc
	byName map[string]mcpserver.ToolDoc
}

var _ food.VoiceModuleAssistant = (*Service)(nil)

// New builds the module assistant over the live MCP server and identity
// services. mcp may be nil in unit tests; profile tools still work then.
func New(mcpServer *mcpserver.Server, authService *auth.Service, workspaces *workspace.Service) *Service {
	return &Service{mcp: mcpServer, auth: authService, workspaces: workspaces, now: time.Now}
}

func (s *Service) loadDocs(ctx context.Context) ([]mcpserver.ToolDoc, map[string]mcpserver.ToolDoc, error) {
	s.docsMu.Lock()
	defer s.docsMu.Unlock()
	if s.byName != nil {
		return s.docs, s.byName, nil
	}
	if s.mcp == nil {
		s.docs = []mcpserver.ToolDoc{}
		s.byName = map[string]mcpserver.ToolDoc{}
		return s.docs, s.byName, nil
	}
	docs, err := s.mcp.ToolDocs(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("list module assistant tools: %w", err)
	}
	byName := make(map[string]mcpserver.ToolDoc, len(docs))
	for _, doc := range docs {
		byName[doc.Name] = doc
	}
	s.docs = docs
	s.byName = byName
	return docs, byName, nil
}

func profileTool(name string) bool {
	switch name {
	case "profile_get", "profile_tokens_list", "profile_token_create", "profile_token_revoke", "profile_update_delivery":
		return true
	default:
		return false
	}
}

// sensitiveProfileTool reports tools that are offered on the profile screen
// only: they mint or revoke credentials.
func sensitiveProfileTool(name string) bool {
	return name == "profile_token_create" || name == "profile_token_revoke"
}

// allowedTool reports whether a module tool may be used. The assistant is one
// general agent: the screen is only a hint for the prompt, so every module
// screen gets the reminders and craft tools and the harmless profile ones.
// Credential tools stay on the profile screen.
func allowedTool(screen, name string) bool {
	switch screen {
	case food.VoiceScreenReminders, food.VoiceScreenCraft, food.VoiceScreenProfile:
	default:
		return false
	}
	if sensitiveProfileTool(name) {
		return screen == food.VoiceScreenProfile
	}
	return name == "whoami" || name == "spaces_list" || profileTool(name) ||
		strings.HasPrefix(name, "reminders_") || strings.HasPrefix(name, "todo_") || strings.HasPrefix(name, "craft_")
}

var customProfileTools = []agent.Tool{
	{
		Name:        "profile_get",
		Description: "Read the signed-in user's profile (id, e-mail, display name, reminder delivery mode), linked messenger bindings, workspace spaces and token count. Read-only.",
		Parameters:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`),
	},
	{
		Name:        "profile_tokens_list",
		Description: "List the signed-in user's personal access tokens (MCP tokens): id, name, prefix, scopes, expiry, last use, revoked state. Never returns the secret. Read-only.",
		Parameters:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`),
	},
	{
		Name:        "profile_token_create",
		Description: "Create a personal access token for an MCP client or script and return its plaintext secret ONCE. Use only when the user explicitly asks to create a token. Scopes: profile:read, reminders:read, reminders:write, craft:read, craft:write, food:read, food:propose.",
		Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["name"],"properties":{
			"name":{"type":"string","description":"Human-readable token name, 1..80 characters."},
			"scopes":{"type":"array","items":{"type":"string","enum":["profile:read","reminders:read","reminders:write","craft:read","craft:write","food:read","food:propose"]},"description":"Granted scopes; when omitted the default profile:read, reminders:read, reminders:write are used."},
			"expires_in_days":{"type":"integer","minimum":1,"maximum":365,"description":"Optional lifetime in days; omit for a token without expiry."}
		}}`),
	},
	{
		Name:        "profile_token_revoke",
		Description: "Revoke one personal access token by id. The revocation is immediate. Use only when the user explicitly asks to revoke it.",
		Parameters:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["token_id"],"properties":{"token_id":{"type":"string","description":"Token id (UUID) from profile_tokens_list."}}}`),
	},
	{
		Name:        "profile_update_delivery",
		Description: "Change where reminders are delivered: telegram, matrix, telegram_then_matrix or all.",
		Parameters:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["delivery_mode"],"properties":{"delivery_mode":{"type":"string","enum":["telegram","matrix","telegram_then_matrix","all"]}}}`),
	},
}

func (s *Service) customProfile() map[string]agent.Tool {
	out := make(map[string]agent.Tool, len(customProfileTools))
	for _, tool := range customProfileTools {
		out[tool.Name] = tool
	}
	return out
}

// Module groups of the tools. Shared tools (whoami, spaces_list) belong to
// none and are always offered.
const (
	ModuleReminders = "reminders"
	ModuleCraft     = "craft"
	ModuleProfile   = "profile"
)

// Modules lists the groups the model may switch on with enable_tools.
var Modules = []string{ModuleReminders, ModuleCraft, ModuleProfile}

func moduleOfScreen(screen string) string {
	switch screen {
	case food.VoiceScreenCraft:
		return ModuleCraft
	case food.VoiceScreenProfile:
		return ModuleProfile
	default:
		return ModuleReminders
	}
}

func moduleOfTool(name string) string {
	switch {
	case profileTool(name):
		return ModuleProfile
	case strings.HasPrefix(name, "reminders_"), strings.HasPrefix(name, "todo_"):
		return ModuleReminders
	case strings.HasPrefix(name, "craft_"):
		return ModuleCraft
	default:
		return ""
	}
}

// Tools returns the OpenAI tool definitions the chat starts with on one module
// screen: the shared tools and those of the screen's own module. The model
// loads the others with enable_tools when a request crosses modules, so a
// request about reminders does not carry the whole craft vocabulary.
func (s *Service) Tools(ctx context.Context, _ string, _ string, screen string) ([]agent.Tool, error) {
	return s.ToolsFor(ctx, screen, []string{moduleOfScreen(screen)})
}

// ToolsFor returns the shared tools plus those of the given modules.
func (s *Service) ToolsFor(ctx context.Context, screen string, modules []string) ([]agent.Tool, error) {
	docs, _, err := s.loadDocs(ctx)
	if err != nil {
		return nil, err
	}
	want := make(map[string]bool, len(modules))
	for _, m := range modules {
		want[m] = true
	}
	include := func(name string) bool {
		if !allowedTool(screen, name) {
			return false
		}
		module := moduleOfTool(name)
		return module == "" || want[module]
	}
	out := make([]agent.Tool, 0, 16)
	for _, doc := range docs {
		if !include(doc.Name) || profileTool(doc.Name) {
			continue
		}
		params := doc.InputSchema
		if len(params) == 0 {
			params = json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`)
		}
		out = append(out, agent.Tool{Name: doc.Name, Description: doc.Description, Parameters: compactSchema(params)})
	}
	for _, tool := range customProfileTools {
		if include(tool.Name) {
			out = append(out, tool)
		}
	}
	return out, nil
}

// ReadOnlyTool reports whether a module tool changes nothing: the MCP
// ReadOnlyHint, or for the profile tools built here, their own list.
func (s *Service) ReadOnlyTool(ctx context.Context, name string) bool {
	if profileTool(name) {
		return name == "profile_get" || name == "profile_tokens_list"
	}
	_, byName, err := s.loadDocs(ctx)
	return err == nil && byName[name].ReadOnly
}

// compactSchema drops what a model does not need from a tool schema:
// `$schema`, titles and examples. Meaning (types, enums, required,
// descriptions) stays untouched.
func compactSchema(raw json.RawMessage) json.RawMessage {
	var node any
	if err := json.Unmarshal(raw, &node); err != nil {
		return raw
	}
	// namedSchemas holds schemas by name: a property called "title" is a
	// property, not the keyword, and must stay.
	namedSchemas := map[string]bool{"properties": true, "$defs": true, "definitions": true, "patternProperties": true}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			delete(x, "$schema")
			delete(x, "title")
			delete(x, "examples")
			for key, child := range x {
				if m, ok := child.(map[string]any); ok && namedSchemas[key] {
					for _, schema := range m {
						walk(schema)
					}
					continue
				}
				walk(child)
			}
		case []any:
			for _, child := range x {
				walk(child)
			}
		}
	}
	walk(node)
	out, err := json.Marshal(node)
	if err != nil {
		return raw
	}
	return out
}

// Snapshot returns compact JSON context of the active module screen: current
// date/time in the browser time zone and the selected workspace.
func (s *Service) Snapshot(ctx context.Context, userID, workspaceID, screen, timezone string) (string, error) {
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		tz = food.DefaultTimezone
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		tz = food.DefaultTimezone
		loc, _ = time.LoadLocation(tz)
	}
	if loc == nil {
		loc = time.UTC
	}
	now := s.now().In(loc)
	contextInfo := map[string]any{
		"screen":   screen,
		"timezone": tz,
		"now":      now.Format(time.RFC3339),
		"today":    now.Format("2006-01-02"),
		"weekday":  now.Weekday().String(),
	}
	if workspaceID != "" && s.workspaces != nil && screen != food.VoiceScreenProfile {
		if ws, err := s.workspaces.Require(ctx, userID, workspaceID); err == nil {
			contextInfo["current_space"] = map[string]any{
				"id":   ws.ID,
				"name": ws.Name,
				"app":  ws.App,
			}
		}
	}
	if screen == food.VoiceScreenProfile && s.auth != nil {
		if profile, err := s.auth.Profile(ctx, userID); err == nil {
			name := ""
			if profile.User.DisplayName != nil {
				name = *profile.User.DisplayName
			}
			email := ""
			if profile.User.Email != nil {
				email = *profile.User.Email
			}
			contextInfo["profile"] = map[string]any{
				"name":          name,
				"email":         email,
				"delivery_mode": profile.User.DeliveryMode,
				"bindings":      len(profile.Bindings),
			}
		}
	}
	raw, err := json.Marshal(contextInfo)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// Run executes one module tool for the user.
func (s *Service) Run(ctx context.Context, userID, workspaceID, screen, name string, args json.RawMessage) (string, error) {
	if !allowedTool(screen, name) {
		return "", fmt.Errorf("инструмент %s недоступен в этом разделе", name)
	}
	if profileTool(name) {
		return s.runProfileTool(ctx, userID, name, args)
	}
	return s.callMCP(ctx, userID, name, args)
}

func (s *Service) callMCP(ctx context.Context, userID, name string, args json.RawMessage) (string, error) {
	if s.mcp == nil {
		return "", errors.New("MCP-сервер недоступен")
	}
	principal := mcpserver.Principal{ID: userID, Scopes: auth.ScopeNames(), TokenID: "voice-assistant"}
	ctx = mcpserver.WithPrincipal(ctx, principal)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := s.mcp.SDK().Connect(ctx, serverTransport, nil)
	if err != nil {
		return "", fmt.Errorf("connect module tools: %w", err)
	}
	defer func() { _ = serverSession.Close() }()
	client := mcp.NewClient(&mcp.Implementation{Name: "cublyverse-voice", Version: "1"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		return "", fmt.Errorf("connect module tool client: %w", err)
	}
	defer func() { _ = clientSession.Close() }()

	params := &mcp.CallToolParams{Name: name, Arguments: map[string]any{}}
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		var decoded any
		if err := json.Unmarshal(trimmed, &decoded); err != nil {
			return "", fmt.Errorf("неверные аргументы: %w", err)
		}
		params.Arguments = decoded
	}
	result, err := clientSession.CallTool(ctx, params)
	if err != nil {
		return "", fmt.Errorf("вызов инструмента %s: %w", name, err)
	}
	if result.IsError {
		var texts []string
		for _, item := range result.Content {
			if text, ok := item.(*mcp.TextContent); ok && strings.TrimSpace(text.Text) != "" {
				texts = append(texts, text.Text)
			}
		}
		if len(texts) == 0 {
			return "", fmt.Errorf("инструмент %s вернул ошибку", name)
		}
		return "", errors.New(strings.Join(texts, "\n"))
	}
	if result.StructuredContent != nil {
		raw, err := json.Marshal(result.StructuredContent)
		if err != nil {
			return "", fmt.Errorf("encode tool result: %w", err)
		}
		return truncateResult(string(raw)), nil
	}
	var texts []string
	for _, item := range result.Content {
		if text, ok := item.(*mcp.TextContent); ok {
			texts = append(texts, text.Text)
		}
	}
	if len(texts) == 0 {
		return "{}", nil
	}
	return truncateResult(strings.Join(texts, "\n")), nil
}

func truncateResult(s string) string {
	if utf8.RuneCountInString(s) <= maxToolResultRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxToolResultRunes]) + "\n[результат обрезан]"
}

func decodeArgs(args json.RawMessage, out any) error {
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 {
		trimmed = []byte(`{}`)
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("неверные аргументы: %w", err)
	}
	if dec.More() {
		return errors.New("неверные аргументы: лишние данные после JSON")
	}
	return nil
}

func (s *Service) runProfileTool(ctx context.Context, userID, name string, args json.RawMessage) (string, error) {
	if s.auth == nil {
		return "", errors.New("профиль недоступен")
	}
	switch name {
	case "profile_get":
		profile, err := s.auth.Profile(ctx, userID)
		if err != nil {
			return "", err
		}
		tokens, err := s.auth.ListAPITokens(ctx, userID)
		if err != nil {
			slog.WarnContext(ctx, "profile_get: list tokens failed", slog.String("error", err.Error()))
		}
		bindings := make([]map[string]any, 0, len(profile.Bindings))
		for _, binding := range profile.Bindings {
			bindings = append(bindings, map[string]any{
				"platform":       binding.Platform,
				"remote_user_id": binding.RemoteUserID,
				"verified_at":    binding.VerifiedAt,
			})
		}
		spaces := []map[string]any{}
		if s.workspaces != nil {
			for _, app := range []string{workspace.AppReminders, workspace.AppFood, workspace.AppWarehouse} {
				list, err := s.workspaces.List(ctx, userID, app)
				if err != nil {
					continue
				}
				for _, ws := range list {
					spaces = append(spaces, map[string]any{"id": ws.ID, "name": ws.Name, "app": ws.App, "personal": ws.Personal})
				}
			}
		}
		displayName := ""
		if profile.User.DisplayName != nil {
			displayName = *profile.User.DisplayName
		}
		email := ""
		if profile.User.Email != nil {
			email = *profile.User.Email
		}
		out := map[string]any{
			"user": map[string]any{
				"id":            profile.User.ID,
				"display_name":  displayName,
				"email":         email,
				"delivery_mode": profile.User.DeliveryMode,
			},
			"bindings": bindings,
			"spaces":   spaces,
			"tokens":   len(tokens),
		}
		raw, err := json.Marshal(out)
		if err != nil {
			return "", err
		}
		return truncateResult(string(raw)), nil
	case "profile_tokens_list":
		tokens, err := s.auth.ListAPITokens(ctx, userID)
		if err != nil {
			return "", err
		}
		out := make([]map[string]any, 0, len(tokens))
		for _, token := range tokens {
			row := map[string]any{
				"id":         token.ID,
				"name":       token.Name,
				"prefix":     token.Prefix,
				"scopes":     token.Scopes,
				"created_at": token.CreatedAt,
			}
			if token.ExpiresAt != nil {
				row["expires_at"] = token.ExpiresAt
			}
			if token.LastUsedAt != nil {
				row["last_used_at"] = token.LastUsedAt
			}
			if token.RevokedAt != nil {
				row["revoked_at"] = token.RevokedAt
			}
			out = append(out, row)
		}
		raw, err := json.Marshal(map[string]any{"tokens": out})
		if err != nil {
			return "", err
		}
		return truncateResult(string(raw)), nil
	case "profile_token_create":
		var in struct {
			Name          string   `json:"name"`
			Scopes        []string `json:"scopes"`
			ExpiresInDays *int     `json:"expires_in_days"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return "", err
		}
		if len(in.Scopes) == 0 {
			in.Scopes = strings.Split(defaultProfileScopes, ",")
		}
		token, secret, err := s.auth.CreateAPIToken(ctx, userID, in.Name, in.Scopes, in.ExpiresInDays)
		if err != nil {
			return "", err
		}
		out := map[string]any{
			"id":         token.ID,
			"name":       token.Name,
			"prefix":     token.Prefix,
			"scopes":     token.Scopes,
			"created_at": token.CreatedAt,
			"token":      secret,
			"note":       "Секрет показан один раз; сохраните его сейчас. Повторно получить его нельзя.",
		}
		if token.ExpiresAt != nil {
			out["expires_at"] = token.ExpiresAt
		}
		raw, err := json.Marshal(out)
		if err != nil {
			return "", err
		}
		return truncateResult(string(raw)), nil
	case "profile_token_revoke":
		var in struct {
			TokenID string `json:"token_id"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return "", err
		}
		if err := s.auth.RevokeAPIToken(ctx, userID, in.TokenID); err != nil {
			return "", err
		}
		return `{"ok":true}`, nil
	case "profile_update_delivery":
		var in struct {
			DeliveryMode string `json:"delivery_mode"`
		}
		if err := decodeArgs(args, &in); err != nil {
			return "", err
		}
		profile, err := s.auth.UpdateDeliveryMode(ctx, userID, strings.TrimSpace(in.DeliveryMode))
		if err != nil {
			return "", err
		}
		raw, err := json.Marshal(map[string]any{"delivery_mode": profile.User.DeliveryMode})
		if err != nil {
			return "", err
		}
		return string(raw), nil
	default:
		return "", fmt.Errorf("неизвестный профильный инструмент %s", name)
	}
}
