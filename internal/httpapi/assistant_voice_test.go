package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

type testVoiceModules struct{}

func (testVoiceModules) Tools(context.Context, string, string, string) ([]agent.Tool, error) {
	return []agent.Tool{{Name: "reminders_list", Description: "List reminders", Parameters: json.RawMessage(`{"type":"object"}`)}}, nil
}
func (testVoiceModules) Snapshot(context.Context, string, string, string, string) (string, error) {
	return `{"screen":"test"}`, nil
}
func (testVoiceModules) Run(context.Context, string, string, string, string, json.RawMessage) (string, error) {
	return `{}`, nil
}

func newAssistantVoiceServer(t *testing.T) (server *httptest.Server, foodSpace, remindersSpace, warehouseSpace, userID string) {
	t.Helper()
	ctx := context.Background()
	url := testdb.StartMigrated(t)
	if err := store.Migrate(ctx, url, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(st.Close)
	wss := workspace.New(st)
	mkUser := func(subject string) string {
		t.Helper()
		email := subject + "@example.com"
		u, err := st.Queries().CreateUser(ctx, db.CreateUserParams{
			OidcIssuer: "https://idp", OidcSubject: subject, Email: &email, DisplayName: &subject,
		})
		if err != nil {
			t.Fatalf("create user: %v", err)
		}
		return workspace.FormatID(u.ID)
	}
	user := mkUser("owner")
	stranger := mkUser("stranger")
	foodWS, err := wss.Create(ctx, user, workspace.AppFood, "Еда")
	if err != nil {
		t.Fatal(err)
	}
	foodSpace = foodWS.ID
	rem, err := wss.Create(ctx, user, workspace.AppReminders, "Дела")
	if err != nil {
		t.Fatal(err)
	}
	remindersSpace = rem.ID
	wh, err := wss.Create(ctx, user, workspace.AppWarehouse, "Бусины")
	if err != nil {
		t.Fatal(err)
	}
	warehouseSpace = wh.ID
	svc := food.New(st, wss,
		food.WithVoice(
			agent.NewSTT(agent.Config{BaseURL: "http://127.0.0.1:1", Model: "stt"}),
			agent.NewChat(agent.Config{BaseURL: "http://127.0.0.1:1", Model: "agent"}),
		),
		food.WithVoiceModules(testVoiceModules{}),
		food.WithLiveKit(food.LiveKitConfig{
			URL:       "wss://livekit.example",
			APIKey:    "api-key",
			APISecret: "super-secret-value",
			AgentName: "voice",
		}))
	server = httptest.NewServer(New(Deps{
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:         streamAuth{user: user, stranger: stranger},
		Food:         svc,
		LiveKitVoice: true,
	}))
	t.Cleanup(server.Close)
	return server, foodSpace, remindersSpace, warehouseSpace, user
}

func TestAssistantVoiceLiveKitSession(t *testing.T) {
	server, foodSpace, remindersSpace, warehouseSpace, userID := newAssistantVoiceServer(t)
	base := server.URL + "/api/v1/assistant/voice/livekit"

	tests := []struct {
		name, token, body string
		status            int
	}{
		{"no session", "", `{"screen":"profile"}`, http.StatusUnauthorized},
		{"personal access token", "pat", `{"screen":"profile"}`, http.StatusForbidden},
		{"broken body", "good", `{not json`, http.StatusBadRequest},
		{"unknown screen", "good", `{"screen":"settings"}`, http.StatusBadRequest},
		{"reminders needs reminders space", "good", `{"screen":"reminders","workspace_id":"` + foodSpace + `"}`, http.StatusNotFound},
		{"craft needs warehouse space", "good", `{"screen":"craft","workspace_id":"` + remindersSpace + `"}`, http.StatusNotFound},
		{"bad week", "good", `{"screen":"reminders","workspace_id":"` + remindersSpace + `","week":"2026-12-15"}`, http.StatusBadRequest},
		{"reminders session", "good", `{"screen":"reminders","workspace_id":"` + remindersSpace + `","timezone":"Europe/Moscow"}`, http.StatusOK},
		{"craft session", "good", `{"screen":"craft","workspace_id":"` + warehouseSpace + `"}`, http.StatusOK},
		{"profile session", "good", `{"screen":"profile","timezone":"Europe/Moscow"}`, http.StatusOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := liveKitPost(t, base, tc.token, tc.body)
			raw, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d; body: %s", resp.StatusCode, tc.status, raw)
			}
			if tc.status == http.StatusOK {
				var out struct {
					Room     string `json:"room"`
					Identity string `json:"identity"`
					Token    string `json:"token"`
				}
				if err := json.Unmarshal(raw, &out); err != nil {
					t.Fatalf("response JSON: %v (%s)", err, raw)
				}
				if out.Identity != userID || strings.Count(out.Token, ".") != 2 {
					t.Errorf("session = %+v", out)
				}
				if strings.Contains(string(raw), "super-secret-value") {
					t.Errorf("response leaks LiveKit credentials: %s", raw)
				}
			}
		})
	}
}
