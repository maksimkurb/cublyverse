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
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// voiceServers are scripted OpenAI-compatible endpoints: STT recognises every
// recording as "кончилось молоко", the agent proposes adding milk to the
// shopping list of the week on the screen.
func voiceServers(t *testing.T, week string) (sttURL, agentURL string) {
	t.Helper()
	stt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "кончилось молоко"})
	}))
	t.Cleanup(stt.Close)
	args, err := json.Marshal(map[string]any{
		"reply": "Записала.",
		"ops": []any{
			map[string]any{"op": "shop.add", "week": week, "name": "молоко"},
		},
		"memories": []any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"message": map[string]any{
			"content": nil,
			"tool_calls": []any{map[string]any{"function": map[string]any{
				"name":      "submit_proposal",
				"arguments": string(args),
			}}},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	chat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(payload)
	}))
	t.Cleanup(chat.Close)
	return stt.URL, chat.URL
}

// newVoiceServer wires the API with a real food service whose voice clients
// talk to the scripted endpoints above. With voiceOff the service has no
// voice clients and every request answers voice_disabled.
func newVoiceServer(t *testing.T, voiceOff bool) (*httptest.Server, string) {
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
	for _, q := range []string{
		`INSERT INTO food_sources (code, name) VALUES ('manual', 'Свои рецепты')`,
		`INSERT INTO food_aisles (code, name, sort) VALUES ('dairy', 'Молочное', 2), ('produce', 'Овощи', 1), ('other', 'Прочее', 9)`,
		`INSERT INTO food_cuisines (code, name, familiar) VALUES ('russian', 'Русская', true)`,
	} {
		if _, err := st.Pool().Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	var svc *food.Service
	if voiceOff {
		svc = food.New(st, wss, food.WithNotifier(food.NewPgNotifier(st)))
	} else {
		sttURL, agentURL := voiceServers(t, "2026-12-14")
		svc = food.New(st, wss, food.WithNotifier(food.NewPgNotifier(st)), food.WithVoice(
			agent.NewSTT(agent.Config{BaseURL: sttURL, Model: "stt", Timeout: 5 * time.Second}),
			agent.NewChat(agent.Config{BaseURL: agentURL, Model: "agent", Timeout: 5 * time.Second}),
		))
	}
	server := httptest.NewServer(New(Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:   streamAuth{user: user, stranger: stranger},
		Food:   svc,
	}))
	t.Cleanup(server.Close)
	return server, space.ID
}

func voicePost(t *testing.T, url, token, body string) *http.Response {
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

// voiceEvents reads the SSE answer into event type -> payload frames.
func voiceEvents(t *testing.T, resp *http.Response) []struct {
	Type string
	Data string
} {
	t.Helper()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var out []struct {
		Type string
		Data string
	}
	for _, frame := range strings.Split(string(raw), "\n\n") {
		frame = strings.TrimSpace(frame)
		if frame == "" {
			continue
		}
		var typ, data string
		for _, line := range strings.Split(frame, "\n") {
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				typ = strings.TrimSpace(v)
			}
			if v, ok := strings.CutPrefix(line, "data: "); ok {
				data = strings.TrimSpace(v)
			}
		}
		out = append(out, struct {
			Type string
			Data string
		}{Type: typ, Data: data})
	}
	return out
}

// TestFoodVoiceAuth checks the edge of the voice endpoint: no session is 401,
// a personal access token is 403, a foreign space is 404 and a broken body
// is 400.
func TestFoodVoiceAuth(t *testing.T) {
	server, space := newVoiceServer(t, false)
	base := server.URL + "/api/v1/workspaces/" + space + "/food/voice"
	body := `{"text":"привет","week":"2026-12-14"}`

	if resp := voicePost(t, base, "", body); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no session: status = %d, want 401", resp.StatusCode)
	}
	if resp := voicePost(t, base, "pat", body); resp.StatusCode != http.StatusForbidden {
		t.Errorf("PAT: status = %d, want 403", resp.StatusCode)
	}
	foreign := server.URL + "/api/v1/workspaces/00000000-0000-0000-0000-000000000000/food/voice"
	if resp := voicePost(t, foreign, "good", body); resp.StatusCode != http.StatusNotFound {
		t.Errorf("foreign space: status = %d, want 404", resp.StatusCode)
	}
	if resp := voicePost(t, base, "good", `{oops`); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("broken body: status = %d, want 400", resp.StatusCode)
	}
}

// TestFoodVoiceRequest answers a transcript and a proposal over SSE: the
// text path skips STT and the agent proposal is stored for the speaker.
func TestFoodVoiceRequest(t *testing.T) {
	server, space := newVoiceServer(t, false)
	base := server.URL + "/api/v1/workspaces/" + space + "/food/voice"

	resp := voicePost(t, base, "good", `{"text":"кончилось молоко","screen":"home","week":"2026-12-14"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}
	events := voiceEvents(t, resp)
	if len(events) != 2 || events[0].Type != "transcript" || events[1].Type != "proposal" {
		t.Fatalf("events = %+v, want transcript + proposal", events)
	}
	var transcript struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(events[0].Data), &transcript); err != nil || transcript.Text != "кончилось молоко" {
		t.Errorf("transcript = %q (%v), want the sent text", events[0].Data, err)
	}
	var proposal struct {
		Source     string  `json:"source"`
		Transcript *string `json:"transcript"`
		Ops        []struct {
			Op   string `json:"op"`
			Name string `json:"name"`
		} `json:"ops"`
	}
	if err := json.Unmarshal([]byte(events[1].Data), &proposal); err != nil {
		t.Fatalf("proposal is not JSON: %v", err)
	}
	if proposal.Source != "voice" || proposal.Transcript == nil || *proposal.Transcript != "кончилось молоко" {
		t.Errorf("proposal = %s, want source voice with the transcript", events[1].Data)
	}
	if len(proposal.Ops) != 1 || proposal.Ops[0].Op != "shop.add" {
		t.Errorf("ops = %s, want one shop.add", events[1].Data)
	}
}

// TestFoodVoiceDisabled answers voice_disabled when no endpoints are wired.
func TestFoodVoiceDisabled(t *testing.T) {
	server, space := newVoiceServer(t, true)
	base := server.URL + "/api/v1/workspaces/" + space + "/food/voice"

	resp := voicePost(t, base, "good", `{"text":"привет","week":"2026-12-14"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 with an error event", resp.StatusCode)
	}
	events := voiceEvents(t, resp)
	if len(events) != 1 || events[0].Type != "error" {
		t.Fatalf("events = %+v, want a single error", events)
	}
	var failure struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal([]byte(events[0].Data), &failure); err != nil || failure.Code != "voice_disabled" {
		t.Errorf("error = %q (%v), want voice_disabled", events[0].Data, err)
	}
}

// TestFoodVoiceTooLong answers too_long for oversized audio.
func TestFoodVoiceTooLong(t *testing.T) {
	server, space := newVoiceServer(t, false)
	base := server.URL + "/api/v1/workspaces/" + space + "/food/voice"

	huge := base64.StdEncoding.EncodeToString(make([]byte, 2<<20+1))
	raw, _ := json.Marshal(map[string]string{"audio_base64": huge, "mime": "audio/webm"})
	resp := voicePost(t, base, "good", string(raw))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 with an error event", resp.StatusCode)
	}
	events := voiceEvents(t, resp)
	if len(events) != 1 || events[0].Type != "error" || !strings.Contains(events[0].Data, "too_long") {
		t.Errorf("events = %+v, want too_long", events)
	}
}
