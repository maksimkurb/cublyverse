package httpapi

import (
	"context"
	"encoding/base64"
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

type internalVoiceSTT struct{}

func (internalVoiceSTT) Configured() bool { return true }
func (internalVoiceSTT) Transcribe(context.Context, []byte, string) (string, error) {
	return "", nil
}

type internalVoiceChat struct{}

func (internalVoiceChat) Configured() bool { return true }

func (internalVoiceChat) Complete(_ context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
	last := ""
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "user" {
			last = req.Messages[i].Content
			break
		}
	}
	switch {
	case strings.Contains(last, "хлеб"):
		return agent.ChatResponse{Content: "Добавлю хлеб.\n```proposal\n{\"ops\":[{\"op\":\"shop.add\",\"week\":\"2026-12-14\",\"name\":\"хлеб\"}]}\n```"}, nil
	default:
		return agent.ChatResponse{Content: "Добавлю молоко.\n```proposal\n{\"ops\":[{\"op\":\"shop.add\",\"week\":\"2026-12-14\",\"name\":\"молоко\",\"qty\":2}]}\n```"}, nil
	}
}

func newInternalVoiceServer(t *testing.T) (*httptest.Server, *food.Service, string, string) {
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
		food.WithVoice(internalVoiceSTT{}, internalVoiceChat{}),
		food.WithLiveKit(food.LiveKitConfig{
			URL:       "wss://livekit.example",
			APIKey:    "api-key",
			APISecret: "super-secret-value",
			AgentName: "voice",
		}))
	server := httptest.NewServer(New(Deps{
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:         streamAuth{user: user, stranger: stranger},
		Food:         svc,
		LiveKitVoice: true,
	}))
	t.Cleanup(server.Close)
	return server, svc, space.ID, user
}

func extractDialogToken(t *testing.T, liveKitToken string) string {
	t.Helper()
	parts := strings.Split(liveKitToken, ".")
	if len(parts) != 3 {
		t.Fatalf("session token has %d parts", len(parts))
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode token claims: %v", err)
	}
	var claims struct {
		RoomConfig struct {
			Agents []struct {
				Metadata string `json:"metadata"`
			} `json:"agents"`
		} `json:"roomConfig"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil {
		t.Fatalf("token claims JSON: %v", err)
	}
	if len(claims.RoomConfig.Agents) != 1 {
		t.Fatalf("token roomConfig agents = %+v", claims.RoomConfig.Agents)
	}
	var meta struct {
		DialogToken string `json:"dialog_token"`
		DialogID    string `json:"dialog_id"`
	}
	if err := json.Unmarshal([]byte(claims.RoomConfig.Agents[0].Metadata), &meta); err != nil {
		t.Fatalf("metadata JSON: %v", err)
	}
	if meta.DialogToken == "" || meta.DialogID == "" {
		t.Fatalf("metadata lacks dialog credentials: %+v", meta)
	}
	return meta.DialogToken
}

func postInternal(t *testing.T, url, token, body string) *http.Response {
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

func parseNDJSON(t *testing.T, raw []byte) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("NDJSON line %q: %v", line, err)
		}
		out = append(out, ev)
	}
	return out
}

func TestFoodVoiceInternalBridge(t *testing.T) {
	server, svc, spaceID, userID := newInternalVoiceServer(t)
	ctx := context.Background()

	// A session minted for the browser carries the dialog token in the
	// LiveKit dispatch metadata (the worker receives it from LiveKit).
	resp := liveKitPost(t, server.URL+"/api/v1/workspaces/"+spaceID+"/food/voice/livekit", "good", `{"screen":"shop","week":"2026-12-14"}`)
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("livekit session status = %d: %s", resp.StatusCode, raw)
	}
	var session struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(raw, &session); err != nil {
		t.Fatal(err)
	}
	dialogToken := extractDialogToken(t, session.Token)

	// No token: internal routes reject.
	if r := postInternal(t, server.URL+"/internal/food/voice/turn", "", `{"text":"надо купить молоко"}`); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("internal turn without token status = %d, want 401", r.StatusCode)
	}

	// Turn: NDJSON AG-UI events, streamed proposal.
	turn := postInternal(t, server.URL+"/internal/food/voice/turn", dialogToken, `{"text":"надо купить молоко"}`)
	raw, _ = io.ReadAll(turn.Body)
	if turn.StatusCode != http.StatusOK {
		t.Fatalf("internal turn status = %d: %s", turn.StatusCode, raw)
	}
	events := parseNDJSON(t, raw)
	var proposalID string
	sawTranscript, sawText, sawProposal, sawFinished := false, false, false, false
	for _, ev := range events {
		switch ev["type"] {
		case "CUSTOM":
			switch ev["name"] {
			case "transcript_final":
				sawTranscript = true
			case "proposal":
				sawProposal = true
				value, _ := ev["value"].(map[string]any)
				proposalID, _ = value["id"].(string)
			}
		case "TEXT_MESSAGE_CONTENT":
			sawText = true
		case "RUN_FINISHED":
			sawFinished = true
		}
	}
	if !sawTranscript || !sawText || !sawProposal || !sawFinished || proposalID == "" {
		t.Fatalf("turn events = %s", raw)
	}

	// Accept with an edited quantity through the internal resolve route.
	resolveBody := `{"proposal_id":"` + proposalID + `","action":"accept","ops":[{"op":"shop.add","week":"2026-12-14","name":"молоко","qty":5}],"memories":[]}`
	res := postInternal(t, server.URL+"/internal/food/voice/resolve", dialogToken, resolveBody)
	raw, _ = io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("internal resolve status = %d: %s", res.StatusCode, raw)
	}
	var resolved struct {
		ProposalID string `json:"proposal_id"`
		Status     string `json:"status"`
	}
	if err := json.Unmarshal(raw, &resolved); err != nil {
		t.Fatal(err)
	}
	if resolved.ProposalID != proposalID || resolved.Status != "applied" {
		t.Fatalf("resolve response = %+v, want proposal id + applied", resolved)
	}
	list, err := svc.ShoppingList(ctx, userID, spaceID, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, line := range list.Lines {
		if line.Name == "молоко" && line.Qty != nil && *line.Qty == 5 {
			found = true
		}
	}
	if !found {
		t.Errorf("shopping list after internal edit = %+v, want молоко qty 5", list.Lines)
	}

	// Close invalidates the token immediately.
	closed := postInternal(t, server.URL+"/internal/food/voice/close", dialogToken, `{}`)
	if closed.StatusCode != http.StatusNoContent {
		t.Fatalf("close status = %d, want 204", closed.StatusCode)
	}
	if r := postInternal(t, server.URL+"/internal/food/voice/turn", dialogToken, `{"text":"ещё"}`); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("turn after close status = %d, want 401", r.StatusCode)
	}
}
