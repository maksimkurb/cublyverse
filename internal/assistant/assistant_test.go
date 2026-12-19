package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/maksimkurb/cublyverse/internal/features/food"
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

func TestAllModuleToolsAreOfferedOnEveryScreen(t *testing.T) {
	svc := New(newTestMCPServer(t), nil, nil)
	rem, err := svc.Tools(context.Background(), "u1", "w1", food.VoiceScreenReminders)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range rem {
		names[tool.Name] = true
	}
	if !names["reminders_echo"] || !names["spaces_list"] {
		t.Errorf("reminders tools = %v, want reminders_echo and spaces_list", names)
	}
	if !names["craft_echo"] || !names["profile_get"] {
		t.Errorf("reminders screen lacks other module tools: %v", names)
	}
	if names["profile_token_create"] || names["profile_token_revoke"] {
		t.Errorf("credential tools offered outside the profile screen: %v", names)
	}
	craft, err := svc.Tools(context.Background(), "u1", "w1", food.VoiceScreenCraft)
	if err != nil {
		t.Fatal(err)
	}
	craftNames := map[string]bool{}
	for _, tool := range craft {
		craftNames[tool.Name] = true
	}
	if !craftNames["craft_echo"] || !craftNames["reminders_echo"] {
		t.Errorf("craft tools = %v, want craft_echo and reminders_echo", craftNames)
	}
	profile, err := svc.Tools(context.Background(), "u1", "", food.VoiceScreenProfile)
	if err != nil {
		t.Fatal(err)
	}
	profileNames := map[string]bool{}
	for _, tool := range profile {
		profileNames[tool.Name] = true
	}
	for _, want := range []string{"profile_get", "profile_tokens_list", "profile_token_create", "whoami"} {
		if !profileNames[want] {
			t.Errorf("profile tools = %v, want %s", profileNames, want)
		}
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
