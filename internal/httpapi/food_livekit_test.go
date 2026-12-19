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

func newLiveKitServer(t *testing.T) (server *httptest.Server, spaceID, userID string) {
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
	space, err := wss.Create(ctx, user, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	svc := food.New(st, wss, food.WithNotifier(food.NewPgNotifier(st)),
		food.WithVoice(
			agent.NewSTT(agent.Config{BaseURL: "http://127.0.0.1:1", Model: "stt"}),
			agent.NewChat(agent.Config{BaseURL: "http://127.0.0.1:1", Model: "agent"}),
		),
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
	return server, space.ID, user
}

func liveKitPost(t *testing.T, url, token, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func TestFoodVoiceLiveKitAuthAndValidation(t *testing.T) {
	server, spaceID, _ := newLiveKitServer(t)
	base := server.URL + "/api/v1/workspaces/" + spaceID + "/food/voice/livekit"

	tests := []struct {
		name   string
		token  string
		body   string
		status int
	}{
		{"no session", "", `{}`, http.StatusUnauthorized},
		{"personal access token", "pat", `{}`, http.StatusForbidden},
		{"foreign space", "good-stranger", `{}`, http.StatusNotFound},
		{"broken body", "good", `{not json`, http.StatusBadRequest},
		{"unknown screen", "good", `{"screen":"settings"}`, http.StatusBadRequest},
		{"bad week", "good", `{"week":"17.12.2026"}`, http.StatusBadRequest},
		{"not monday", "good", `{"week":"2026-12-15"}`, http.StatusBadRequest},
		{"empty body", "good", ``, http.StatusOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := liveKitPost(t, base, tc.token, tc.body)
			raw, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d; body: %s", resp.StatusCode, tc.status, raw)
			}
			if tc.token == "pat" && !strings.Contains(string(raw), "только входу") {
				t.Errorf("PAT error body = %s", raw)
			}
		})
	}
}

func TestFoodVoiceLiveKitSession(t *testing.T) {
	server, spaceID, userID := newLiveKitServer(t)
	base := server.URL + "/api/v1/workspaces/" + spaceID + "/food/voice/livekit"

	resp := liveKitPost(t, base, "good", `{"screen":"week","week":"2026-12-14"}`)
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", resp.StatusCode, raw)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want JSON", ct)
	}
	if strings.Contains(string(raw), "super-secret-value") || strings.Contains(string(raw), `"api-key"`) {
		t.Errorf("response leaks LiveKit credentials: %s", raw)
	}
	var out struct {
		URL       string `json:"url"`
		Token     string `json:"token"`
		Room      string `json:"room"`
		Identity  string `json:"identity"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("response JSON: %v (%s)", err, raw)
	}
	if out.URL != "wss://livekit.example" || out.Identity != userID || !strings.HasPrefix(out.Room, "cublyverse-"+spaceID+"-") {
		t.Errorf("session = %+v", out)
	}
	if parts := strings.Split(out.Token, "."); len(parts) != 3 {
		t.Errorf("token is not a three-part JWT: %q", out.Token)
	}
	if out.ExpiresAt == "" {
		t.Error("expires_at is empty")
	}
}
