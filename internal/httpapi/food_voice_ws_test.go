package httpapi

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// voiceWsAgentServer is a scripted streaming chat endpoint: the first
// completion emits a food_propose tool call (in two argument fragments),
// any completion whose history already holds a tool result answers with
// streamed text.
func voiceWsAgentServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Stream bool `json:"stream"`
			Tools  []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
			Messages []struct {
				Role string `json:"role"`
			} `json:"messages"`
		}
		// A cancelled request may be read mid-body: only a complete request
		// with stream off is a protocol error.
		if err := json.Unmarshal(raw, &req); err == nil && !req.Stream {
			t.Errorf("voice dialog must stream: body = %s", raw)
		}
		hasToolResult := false
		for _, m := range req.Messages {
			if m.Role == "tool" {
				hasToolResult = true
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		emit := func(delta string) {
			_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":%s}]}\n\n", delta)
			if flusher != nil {
				flusher.Flush()
			}
		}
		if hasToolResult {
			emit(`{"content":"Записала."}`)
		} else {
			args := `{"explanation":"Добавлю молоко.","ops":[{"op":"shop.add","week":"2026-12-14","name":"молоко","qty":2}]}`
			half := len(args) / 2
			emit(fmt.Sprintf(`{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"food_propose","arguments":%q}}]}`, args[:half]))
			emit(fmt.Sprintf(`{"tool_calls":[{"index":0,"function":{"arguments":%q}}]}`, args[half:]))
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// newVoiceWsServer wires the API like newVoiceServer but with the
// streaming dialog agent above (and a dummy STT the text turns skip).
func newVoiceWsServer(t *testing.T) (*httptest.Server, string) {
	srv, space := newVoiceWsServerWith(t, voiceWsAgentServer(t), food.VoiceToolsOpenAI)
	return srv, space
}

func newVoiceWsServerWith(t *testing.T, agentURL, protocol string) (*httptest.Server, string) {
	t.Helper()
	sttURL, _ := voiceServers(t, "2026-12-14")
	return newVoiceWsServerSTT(t, agentURL, protocol, agent.NewSTT(agent.Config{BaseURL: sttURL, Model: "stt", Timeout: 5 * time.Second}))
}

// wsSTT is the speech-to-text surface the service accepts.
type wsSTT interface {
	Transcribe(ctx context.Context, audio []byte, mimeType string) (string, error)
	Configured() bool
}

func newVoiceWsServerSTT(t *testing.T, agentURL, protocol string, stt wsSTT) (*httptest.Server, string) {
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
	} {
		if _, err := st.Pool().Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	svc := food.New(st, wss, food.WithNotifier(food.NewPgNotifier(st)), food.WithVoice(
		stt,
		agent.NewChat(agent.Config{BaseURL: agentURL, Model: "agent", Timeout: 5 * time.Second}),
	), food.WithVoiceToolsProtocol(protocol))
	server := httptest.NewServer(New(Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:   streamAuth{user: user, stranger: stranger},
		Food:   svc,
	}))
	t.Cleanup(server.Close)
	return server, space.ID
}

func voiceWsDial(t *testing.T, serverURL, space, originHost, protocol string) (*websocket.Conn, error) {
	t.Helper()
	loc, err := url.Parse(serverURL + "/api/v1/workspaces/" + space + "/food/voice/ws?screen=shop&week=2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &websocket.Config{Location: loc, Version: websocket.ProtocolVersionHybi13}
	if originHost != "" {
		cfg.Origin, _ = url.Parse("https://" + originHost)
	}
	if protocol != "" {
		cfg.Protocol = []string{protocol}
	}
	wsURL := "ws" + strings.TrimPrefix(loc.String(), "http")
	cfg.Location, _ = url.Parse(wsURL)
	return websocket.DialConfig(cfg)
}

func voiceWsReadEvent(t *testing.T, conn *websocket.Conn) map[string]any {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var raw string
	if err := websocket.Message.Receive(conn, &raw); err != nil {
		t.Fatalf("receive: %v", err)
	}
	var ev map[string]any
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		t.Fatalf("event is not JSON: %q (%v)", raw, err)
	}
	return ev
}

func voiceWsSend(t *testing.T, conn *websocket.Conn, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := websocket.Message.Send(conn, string(raw)); err != nil {
		t.Fatalf("send: %v", err)
	}
}

// TestFoodVoiceWsDialog drives a whole dialog over the socket: text turn,
// tool call, proposal card, edited accept, application — plus the origin,
// PAT and one-per-user refusals.
func TestFoodVoiceWsDialog(t *testing.T) {
	server, space := newVoiceWsServer(t)
	host := strings.TrimPrefix(server.URL, "http://")

	// Foreign and missing origins are refused at the handshake.
	if conn, err := voiceWsDial(t, server.URL, space, "evil.example", "good"); err == nil {
		_ = conn.Close()
		t.Error("foreign origin: dial succeeded, want refusal")
	}
	if conn, err := voiceWsDial(t, server.URL, space, "", "good"); err == nil {
		_ = conn.Close()
		t.Error("missing origin: dial succeeded, want refusal")
	}
	// A personal access token (subprotocol "pat") is session-refused.
	if conn, err := voiceWsDial(t, server.URL, space, host, "pat"); err == nil {
		_ = conn.Close()
		t.Error("PAT: dial succeeded, want refusal")
	}

	conn, err := voiceWsDial(t, server.URL, space, host, "good")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// A second socket of the same user is accepted (phone + desktop, a
	// reconnect after a silent drop); the dialog cap evicts the oldest.
	conn2, err := voiceWsDial(t, server.URL, space, host, "good")
	if err != nil {
		t.Fatalf("second dialog: %v", err)
	}
	_ = conn2.Close()

	voiceWsSend(t, conn, map[string]any{"type": "text", "text": "надо купить молоко"})
	var proposalID string
	var sawTool, sawText bool
	for i := 0; i < 20 && proposalID == ""; i++ {
		ev := voiceWsReadEvent(t, conn)
		switch ev["type"] {
		case "TOOL_CALL_START":
			if ev["toolCallName"] == "food_propose" {
				sawTool = true
			}
		case "CUSTOM":
			if ev["name"] == "proposal" {
				value, _ := ev["value"].(map[string]any)
				proposalID, _ = value["id"].(string)
			}
		case "RUN_ERROR":
			t.Fatalf("unexpected RUN_ERROR: %v", ev)
		}
	}
	if !sawTool {
		t.Error("no TOOL_CALL_START food_propose")
	}
	if proposalID == "" {
		t.Fatal("no proposal CUSTOM event")
	}
	// Drain to RUN_FINISHED (the streamed «Записала.» text round).
	for i := 0; i < 20; i++ {
		ev := voiceWsReadEvent(t, conn)
		if ev["type"] == "TEXT_MESSAGE_CONTENT" {
			sawText = true
		}
		if ev["type"] == "RUN_FINISHED" {
			break
		}
		if ev["type"] == "RUN_ERROR" {
			t.Fatalf("unexpected RUN_ERROR: %v", ev)
		}
	}
	if !sawText {
		t.Error("no streamed assistant text")
	}

	// Accept with an edited quantity (2 → 3).
	voiceWsSend(t, conn, map[string]any{
		"type": "accept", "proposal_id": proposalID,
		"ops": []any{map[string]any{"op": "shop.add", "week": "2026-12-14", "name": "молоко", "qty": 3}},
	})
	resolved := false
	for i := 0; i < 10 && !resolved; i++ {
		ev := voiceWsReadEvent(t, conn)
		if ev["type"] == "CUSTOM" && ev["name"] == "proposal_resolved" {
			value, _ := ev["value"].(map[string]any)
			if value["status"] != "applied" {
				t.Errorf("resolved = %v, want applied", value)
			}
			resolved = true
		}
	}
	if !resolved {
		t.Fatal("no proposal_resolved event")
	}
	_ = conn.Close()

	// The socket freed the dialog: a fresh dial works again.
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn2, err := voiceWsDial(t, server.URL, space, host, "good")
		if err == nil {
			_ = conn2.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("redial after close: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// voiceWsTextAgentServer is a Hermes-like endpoint: streaming is fine but
// client tools are ignored — the answer is plain text ending with a
// ```proposal block, split across chunks inside both fences.
func voiceWsTextAgentServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Stream bool  `json:"stream"`
			Tools  []any `json:"tools"`
		}
		// A cancelled request may be read mid-body: only a complete request
		// with stream off is a protocol error.
		if err := json.Unmarshal(raw, &req); err == nil && !req.Stream {
			t.Errorf("voice dialog must stream: body = %s", raw)
		}
		if len(req.Tools) > 0 {
			t.Errorf("text protocol must not send tools: body = %s", raw)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for _, chunk := range []string{
			"Добавлю молоко.\n``",
			"`proposal\n{\"ops\":[{\"op\":\"shop.add\",\"week\":\"2026-12-14\",\"name\":\"молоко\",\"qty\":2}]}\n``",
			"`",
		} {
			delta, _ := json.Marshal(map[string]any{"content": chunk})
			_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":%s}]}\n\n", delta)
			if flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// TestFoodVoiceWsTextDialog drives the text protocol (FOOD_AGENT_TOOLS=text,
// the default) over the socket: streamed visible text without the block, a
// proposal card, and an unedited accept applying it.
func TestFoodVoiceWsTextDialog(t *testing.T) {
	server, space := newVoiceWsServerWith(t, voiceWsTextAgentServer(t), food.VoiceToolsText)
	host := strings.TrimPrefix(server.URL, "http://")
	conn, err := voiceWsDial(t, server.URL, space, host, "good")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	voiceWsSend(t, conn, map[string]any{"type": "text", "text": "надо купить молоко"})
	var proposalID, visible string
	for i := 0; i < 30; i++ {
		ev := voiceWsReadEvent(t, conn)
		switch ev["type"] {
		case "TEXT_MESSAGE_CONTENT":
			visible += ev["delta"].(string)
		case "TOOL_CALL_START":
			t.Errorf("unexpected tool call in text mode: %v", ev)
		case "CUSTOM":
			if ev["name"] == "proposal" {
				value, _ := ev["value"].(map[string]any)
				proposalID, _ = value["id"].(string)
			}
		case "RUN_ERROR":
			t.Fatalf("unexpected RUN_ERROR: %v", ev)
		}
		if ev["type"] == "RUN_FINISHED" {
			break
		}
	}
	if visible != "Добавлю молоко.\n" {
		t.Errorf("visible = %q, want only the answer text (no block)", visible)
	}
	if strings.Contains(visible, "ops") {
		t.Errorf("visible leaked proposal JSON: %q", visible)
	}
	if proposalID == "" {
		t.Fatal("no proposal CUSTOM event")
	}

	// Unedited accept applies the stored proposal.
	voiceWsSend(t, conn, map[string]any{"type": "accept", "proposal_id": proposalID})
	resolved := false
	for i := 0; i < 10 && !resolved; i++ {
		ev := voiceWsReadEvent(t, conn)
		if ev["type"] == "CUSTOM" && ev["name"] == "proposal_resolved" {
			value, _ := ev["value"].(map[string]any)
			if value["status"] != "applied" {
				t.Errorf("resolved = %v, want applied", value)
			}
			resolved = true
		}
	}
	if !resolved {
		t.Fatal("no proposal_resolved event")
	}
}

// TestFoodVoiceWsHeartbeat: the server pings; a client that answers keeps its
// dialog alive past the dead-after limit, and one that goes silent (a peer
// that died without a close) is closed by the server on its own.
func TestFoodVoiceWsHeartbeat(t *testing.T) {
	oldPing, oldDead := voiceWsPingInterval, voiceWsDeadAfter
	voiceWsPingInterval, voiceWsDeadAfter = 80*time.Millisecond, 400*time.Millisecond
	t.Cleanup(func() { voiceWsPingInterval, voiceWsDeadAfter = oldPing, oldDead })

	server, space := newVoiceWsServer(t)
	host := strings.TrimPrefix(server.URL, "http://")

	t.Run("answering client stays open", func(t *testing.T) {
		conn, err := voiceWsDial(t, server.URL, space, host, "good")
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		voiceWsSend(t, conn, map[string]any{"type": "hello"})
		deadline := time.Now().Add(1500 * time.Millisecond) // > 3x voiceWsDeadAfter
		pings := 0
		for time.Now().Before(deadline) {
			_ = conn.SetReadDeadline(time.Now().Add(time.Second))
			var raw string
			if err := websocket.Message.Receive(conn, &raw); err != nil {
				t.Fatalf("socket closed while answering pings after %d pings: %v", pings, err)
			}
			var ev map[string]any
			if json.Unmarshal([]byte(raw), &ev) == nil && ev["type"] == "CUSTOM" && ev["name"] == "ping" {
				pings++
				voiceWsSend(t, conn, map[string]any{"type": "pong"})
			}
		}
		if pings < 5 {
			t.Fatalf("pings = %d, want a steady heartbeat", pings)
		}
	})

	t.Run("silent client is closed", func(t *testing.T) {
		conn, err := voiceWsDial(t, server.URL, space, host, "good")
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		// Answer one ping (this opts in to the short limit), then go silent
		// without closing: no reads from the application, no writes.
		for {
			_ = conn.SetReadDeadline(time.Now().Add(time.Second))
			var raw string
			if err := websocket.Message.Receive(conn, &raw); err != nil {
				t.Fatalf("no ping before silence: %v", err)
			}
			var ev map[string]any
			if json.Unmarshal([]byte(raw), &ev) == nil && ev["name"] == "ping" {
				voiceWsSend(t, conn, map[string]any{"type": "pong"})
				break
			}
		}
		start := time.Now()
		// The server must end the connection on its own; wait for that.
		for {
			_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			var raw string
			if err := websocket.Message.Receive(conn, &raw); err != nil {
				if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
					t.Fatalf("server kept a silent socket open for %v", time.Since(start))
				}
				break
			}
		}
		if took := time.Since(start); took > 2*time.Second {
			t.Fatalf("silent socket closed after %v, want about voiceWsDeadAfter", took)
		}
	})
}

// liveSTT is a streaming engine that reports a partial as soon as audio
// arrives, long before the frames channel closes.
type liveSTT struct{}

func (liveSTT) Configured() bool { return true }
func (liveSTT) Transcribe(context.Context, []byte, string) (string, error) {
	return "", nil
}
func (liveSTT) TranscribeStream(ctx context.Context, _ agent.AudioFormat, frames <-chan []byte, events chan<- agent.TranscriptEvent) error {
	// The contract: the engine closes events when it returns.
	defer close(events)
	sent := false
	for {
		select {
		case _, ok := <-frames:
			if !ok {
				events <- agent.TranscriptEvent{Text: "надо купить молоко", Final: true}
				return nil
			}
			if !sent {
				sent = true
				events <- agent.TranscriptEvent{Text: "надо купить"}
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// TestFoodVoiceWsLivePartials: the turn starts with «start», so a partial
// transcript reaches the client while it is still recording (before «stop»).
func TestFoodVoiceWsLivePartials(t *testing.T) {
	server, space := newVoiceWsServerSTT(t, voiceWsAgentServer(t), food.VoiceToolsOpenAI, liveSTT{})
	host := strings.TrimPrefix(server.URL, "http://")
	conn, err := voiceWsDial(t, server.URL, space, host, "good")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	voiceWsSend(t, conn, map[string]any{"type": "start"})
	loud := make([]byte, 3200)
	for i := 0; i < len(loud); i += 2 {
		binary.LittleEndian.PutUint16(loud[i:], 12000)
	}
	for i := 0; i < 8; i++ {
		if err := websocket.Message.Send(conn, loud); err != nil {
			t.Fatalf("send audio: %v", err)
		}
	}
	// No «stop» yet: the partial must arrive on its own.
	gotPartial := false
	for i := 0; i < 20 && !gotPartial; i++ {
		ev := voiceWsReadEvent(t, conn)
		if ev["type"] == "CUSTOM" && ev["name"] == "transcript_partial" {
			gotPartial = true
		}
	}
	if !gotPartial {
		t.Fatal("no transcript_partial before stop")
	}
	voiceWsSend(t, conn, map[string]any{"type": "stop"})
	gotFinal := false
	for i := 0; i < 20 && !gotFinal; i++ {
		ev := voiceWsReadEvent(t, conn)
		if ev["type"] == "CUSTOM" && ev["name"] == "transcript_final" {
			gotFinal = true
		}
	}
	if !gotFinal {
		t.Fatal("no transcript_final after stop")
	}
	// Let the agent turn run to completion before the test tears the server
	// down: closing the socket mid-request races the scripted handler.
	for i := 0; i < 20; i++ {
		ev := voiceWsReadEvent(t, conn)
		if ev["type"] == "RUN_FINISHED" {
			break
		}
	}
}
