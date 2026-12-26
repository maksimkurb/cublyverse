package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/mcpserver"
)

type echoIn struct {
	Text string `json:"text" jsonschema:"text to echo"`
}

type echoOut struct {
	Echo string `json:"echo" jsonschema:"echo with the principal id"`
}

func newTestMCPServer(t *testing.T) *mcpserver.Server {
	t.Helper()
	server := mcpserver.New(mcpserver.Deps{Version: "test"})
	mcpserver.AddTool(server, &mcp.Tool{
		Name:        "reminders_echo",
		Title:       "Echo a reminder test",
		Description: "Echo text with the authenticated principal.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in echoIn) (*mcp.CallToolResult, echoOut, error) {
		principal, ok := mcpserver.PrincipalFromContext(ctx)
		if !ok {
			return nil, echoOut{}, mcpserver.ErrUnauthenticated
		}
		return nil, echoOut{Echo: in.Text + "|" + principal.ID}, nil
	})
	mcpserver.AddTool(server, &mcp.Tool{
		Name:        "craft_echo",
		Title:       "Echo a craft test",
		Description: "Echo text.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in echoIn) (*mcp.CallToolResult, echoOut, error) {
		return nil, echoOut{Echo: in.Text}, nil
	})
	return server
}

func toolNames(t *testing.T, tools []agent.Tool, err error) map[string]bool {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, tool := range tools {
		out[tool.Name] = true
	}
	return out
}

func TestScreenStartsWithItsOwnModuleOnly(t *testing.T) {
	svc := New(newTestMCPServer(t), nil, nil)
	ctx := context.Background()
	rem, err := svc.Tools(ctx, "u1", "w1", food.VoiceScreenReminders)
	names := toolNames(t, rem, err)
	if !names["reminders_echo"] || !names["spaces_list"] || !names["whoami"] {
		t.Errorf("reminders screen = %v, want reminders_echo and the shared tools", names)
	}
	if names["craft_echo"] || names["profile_get"] {
		t.Errorf("reminders screen carries other modules: %v", names)
	}
	craft, err := svc.Tools(ctx, "u1", "w1", food.VoiceScreenCraft)
	craftNames := toolNames(t, craft, err)
	if !craftNames["craft_echo"] || craftNames["reminders_echo"] {
		t.Errorf("craft screen = %v, want craft_echo only of the modules", craftNames)
	}
	profile, err := svc.Tools(ctx, "u1", "", food.VoiceScreenProfile)
	profileNames := toolNames(t, profile, err)
	for _, want := range []string{"profile_get", "profile_tokens_list", "profile_token_create", "whoami"} {
		if !profileNames[want] {
			t.Errorf("profile tools = %v, want %s", profileNames, want)
		}
	}
}

func TestToolsForAddsModulesOnRequest(t *testing.T) {
	svc := New(newTestMCPServer(t), nil, nil)
	ctx := context.Background()
	all, err := svc.ToolsFor(ctx, food.VoiceScreenReminders, Modules)
	names := toolNames(t, all, err)
	if !names["reminders_echo"] || !names["craft_echo"] || !names["profile_get"] {
		t.Errorf("all modules = %v", names)
	}
	if names["profile_token_create"] || names["profile_token_revoke"] {
		t.Errorf("credential tools offered outside the profile screen: %v", names)
	}
}

func TestRunCallsMCPWithUserPrincipal(t *testing.T) {
	svc := New(newTestMCPServer(t), nil, nil)
	ctx := context.Background()
	out, err := svc.Run(ctx, "user-1", "space-1", food.VoiceScreenReminders, "reminders_echo", json.RawMessage(`{"text":"привет"}`))
	if err != nil {
		t.Fatalf("run reminders_echo: %v", err)
	}
	if !strings.Contains(out, `"echo":"привет|user-1"`) {
		t.Errorf("result = %s, want principal-scoped echo", out)
	}
	if _, err := svc.Run(ctx, "user-1", "space-1", food.VoiceScreenReminders, "craft_echo", json.RawMessage(`{"text":"x"}`)); err != nil {
		t.Errorf("reminders screen could not run a craft tool: %v", err)
	}
	if _, err := svc.Run(ctx, "user-1", "space-1", food.VoiceScreenReminders, "profile_token_create", json.RawMessage(`{"name":"x"}`)); err == nil {
		t.Error("credential tool ran outside the profile screen")
	}
}

func TestSnapshotContainsTimeAndWorkspace(t *testing.T) {
	svc := New(nil, nil, nil)
	raw, err := svc.Snapshot(context.Background(), "u1", "", food.VoiceScreenProfile, "Europe/Moscow")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if got["screen"] != "profile" || got["timezone"] != "Europe/Moscow" {
		t.Errorf("snapshot = %s", raw)
	}
	if got["now"] == "" || got["today"] == "" {
		t.Errorf("snapshot lacks date/time: %s", raw)
	}
}

func TestCompactSchemaKeepsPropertiesNamedTitle(t *testing.T) {
	raw := json.RawMessage(`{"$schema":"x","title":"T","type":"object","properties":{"title":{"type":"string","title":"Title","examples":["a"]}},"required":["title"]}`)
	got := string(compactSchema(raw))
	for _, gone := range []string{`"$schema"`, `"examples"`, `"title":"T"`, `"title":"Title"`} {
		if strings.Contains(got, gone) {
			t.Errorf("%s survived in %s", gone, got)
		}
	}
	if !strings.Contains(got, `"properties":{"title":{"type":"string"}}`) || !strings.Contains(got, `"required":["title"]`) {
		t.Errorf("the title property was damaged: %s", got)
	}
}

func TestReadOnlyTool(t *testing.T) {
	server := newTestMCPServer(t)
	mcpserver.AddTool(server, &mcp.Tool{
		Name:        "todo_peek",
		Description: "Read.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *mcp.CallToolRequest, in echoIn) (*mcp.CallToolResult, echoOut, error) {
		return nil, echoOut{Echo: in.Text}, nil
	})
	svc := New(server, nil, nil)
	for name, want := range map[string]bool{
		"todo_peek":            true,
		"profile_get":          true,
		"profile_tokens_list":  true,
		"reminders_echo":       false, // no hint: counts as a write
		"profile_token_create": false,
		"unknown_tool":         false,
	} {
		if got := svc.ReadOnlyTool(context.Background(), name); got != want {
			t.Errorf("ReadOnlyTool(%s) = %v, want %v", name, got, want)
		}
	}
}
