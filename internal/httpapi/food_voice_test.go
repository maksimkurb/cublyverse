package httpapi

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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

// fakeWyomingStreamServer is a minimal Wyoming peer for the stream test:
// partial, final transcript, stop on audio-stop.
func fakeWyomingStreamServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				for {
					line, err := br.ReadBytes('\n')
					if err != nil {
						return
					}
					var header struct {
						Type          string `json:"type"`
						DataLength    int    `json:"data_length"`
						PayloadLength int    `json:"payload_length"`
					}
					if json.Unmarshal(line, &header) != nil {
						return
					}
					if header.DataLength > 0 {
						if _, err := io.CopyN(io.Discard, br, int64(header.DataLength)); err != nil {
							return
						}
					}
					if header.PayloadLength > 0 {
						if _, err := io.CopyN(io.Discard, br, int64(header.PayloadLength)); err != nil {
							return
						}
					}
					if header.Type != "audio-stop" {
						continue
					}
					write := func(typ, text string) {
						data, _ := json.Marshal(map[string]string{"text": text})
						head, _ := json.Marshal(map[string]any{"type": typ, "version": "1.8.0", "data_length": len(data)})
						_, _ = conn.Write(append(head, '\n'))
						_, _ = conn.Write(data)
					}
					write("transcript-chunk", "кончилось")
					write("transcript", "кончилось молоко")
					stop, _ := json.Marshal(map[string]any{"type": "transcript-stop", "version": "1.8.0"})
					_, _ = conn.Write(append(stop, '\n'))
					return
				}
			}(conn)
		}
	}()
	return ln.Addr().String()
}

// newVoiceStreamServer wires the API with a Wyoming STT and a chat endpoint
// that answers the given content as SSE deltas.
func newVoiceStreamServer(t *testing.T, chatContent string) (*httptest.Server, string, *store.Store) {
	contentHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		runes := []rune(chatContent)
		for i := 0; i < len(runes); i += 7 {
			end := min(i+7, len(runes))
			chunk, _ := json.Marshal(map[string]any{
				"choices": []any{map[string]any{"delta": map[string]any{"content": string(runes[i:end])}}},
			})
			fmt.Fprintf(w, "data: %s\n\n", chunk)
			if flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	})
	return newVoiceStreamServerWithChat(t, contentHandler)
}

// fakeWyomingUtteranceServer is a gigaam-like Wyoming peer for the
// segmentation test: each connection answers on audio-stop with only the
// final transcript (no transcript-chunk partials, like the real server),
// taken from texts by connection order. conns counts accepted connections.
func fakeWyomingUtteranceServer(t *testing.T, texts []string) (string, *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var conns atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			idx := int(conns.Add(1) - 1)
			go func(conn net.Conn, idx int) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				for {
					line, err := br.ReadBytes('\n')
					if err != nil {
						return
					}
					var header struct {
						Type          string `json:"type"`
						DataLength    int    `json:"data_length"`
						PayloadLength int    `json:"payload_length"`
					}
					if json.Unmarshal(line, &header) != nil {
						return
					}
					if header.DataLength > 0 {
						if _, err := io.CopyN(io.Discard, br, int64(header.DataLength)); err != nil {
							return
						}
					}
					if header.PayloadLength > 0 {
						if _, err := io.CopyN(io.Discard, br, int64(header.PayloadLength)); err != nil {
							return
						}
					}
					if header.Type != "audio-stop" {
						continue
					}
					text := texts[min(idx, len(texts)-1)]
					data, _ := json.Marshal(map[string]string{"text": text})
					head, _ := json.Marshal(map[string]any{"type": "transcript", "version": "1.8.0", "data_length": len(data)})
					_, _ = conn.Write(append(head, '\n'))
					_, _ = conn.Write(data)
					stop, _ := json.Marshal(map[string]any{"type": "transcript-stop", "version": "1.8.0"})
					_, _ = conn.Write(append(stop, '\n'))
					return
				}
			}(conn, idx)
		}
	}()
	return ln.Addr().String(), &conns
}

// voicePCM builds nSpeech loud 100 ms frames followed by nSilence silent
// frames of PCM16 mono 16 kHz (segmentation v2 test audio).
func voicePCM(nSpeech, nSilence int) []byte {
	var pcm []byte
	frame := make([]byte, 3200)
	for i := 0; i < 3200; i += 2 {
		binary.LittleEndian.PutUint16(frame[i:], 12000)
	}
	for i := 0; i < nSpeech; i++ {
		pcm = append(pcm, frame...)
	}
	pcm = append(pcm, make([]byte, nSilence*3200)...)
	return pcm
}

// newVoiceStreamServerWithChat is newVoiceStreamServer with a scripted chat
// SSE handler (reasoning/tool fixtures).
func newVoiceStreamServerWithChat(t *testing.T, chatHandler http.HandlerFunc) (*httptest.Server, string, *store.Store) {
	return newVoiceStreamServerWithChatSTT(t, chatHandler, fakeWyomingStreamServer(t))
}

// newVoiceStreamServerWithChatSTT is newVoiceStreamServerWithChat over the
// given Wyoming STT address.
func newVoiceStreamServerWithChatSTT(t *testing.T, chatHandler http.HandlerFunc, wyomingAddr string) (*httptest.Server, string, *store.Store) {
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
	email := "owner@example.com"
	dn := "owner"
	u, err := st.Queries().CreateUser(ctx, db.CreateUserParams{
		OidcIssuer: "https://idp", OidcSubject: "owner", Email: &email, DisplayName: &dn,
	})
	if err != nil {
		t.Fatal(err)
	}
	user := workspace.FormatID(u.ID)
	space, err := wss.Create(ctx, user, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO food_sources (code, name) VALUES ('manual', 'Свои рецепты')`,
		`INSERT INTO food_aisles (code, name, sort) VALUES ('dairy', 'Молочное', 2)`,
		`INSERT INTO food_cuisines (code, name, familiar) VALUES ('russian', 'Русская', true)`,
	} {
		if _, err := st.Pool().Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	chat := httptest.NewServer(chatHandler)
	t.Cleanup(chat.Close)
	svc := food.New(st, wss, food.WithNotifier(food.NewPgNotifier(st)), food.WithVoice(
		agent.NewSTT(agent.Config{BaseURL: "tcp://" + wyomingAddr, Protocol: "wyoming", Timeout: 5 * time.Second}),
		agent.NewChat(agent.Config{BaseURL: chat.URL, Model: "agent", Timeout: 5 * time.Second}),
	))
	server := httptest.NewServer(New(Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:   streamAuth{user: user, stranger: user},
		Food:   svc,
	}))
	t.Cleanup(server.Close)
	return server, space.ID, st
}

func voiceStreamPost(t *testing.T, url string) []map[string]any {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(string(voicePCM(10, 0))))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "audio/L16; rate=16000; channels=1")
	req.Header.Set("Authorization", "Bearer good")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, raw)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/x-ndjson" {
		t.Fatalf("Content-Type = %q, want application/x-ndjson", ct)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var lines []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var parsed map[string]any
		if err := json.Unmarshal([]byte(line), &parsed); err != nil {
			t.Fatalf("NDJSON line is not JSON: %q (%v)", line, err)
		}
		lines = append(lines, parsed)
	}
	return lines
}

func TestFoodVoiceStreamOrder(t *testing.T) {
	content, err := json.Marshal(map[string]any{
		"reply":    "Записала.",
		"ops":      []any{map[string]any{"op": "shop.add", "week": "2026-12-14", "name": "молоко"}},
		"memories": []any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	server, space, _ := newVoiceStreamServer(t, string(content))
	lines := voiceStreamPost(t, server.URL+"/api/v1/workspaces/"+space+"/food/voice/stream?screen=home&week=2026-12-14")

	var kinds []string
	for _, line := range lines {
		kinds = append(kinds, line["type"].(string))
	}
	if len(kinds) < 4 || kinds[0] != "partial" || kinds[1] != "transcript" || kinds[len(kinds)-1] != "done" {
		t.Fatalf("event order = %v, want partial → transcript → reply_delta… → done", kinds)
	}
	partial := lines[0]
	if partial["text"] != "кончилось" {
		t.Errorf("partial text = %v", partial["text"])
	}
	done := lines[len(lines)-1]
	outcome, _ := done["outcome"].(map[string]any)
	if outcome["transcript"] != "кончилось молоко" {
		t.Errorf("done transcript = %v", outcome["transcript"])
	}
	proposal, _ := outcome["proposal"].(map[string]any)
	ops, _ := proposal["ops"].([]any)
	if len(ops) != 1 {
		t.Fatalf("done proposal ops = %v, want one shop.add", proposal["ops"])
	}
}

func TestFoodVoiceStreamInvalidWritesNothing(t *testing.T) {
	server, space, st := newVoiceStreamServer(t, "это вообще не JSON")
	lines := voiceStreamPost(t, server.URL+"/api/v1/workspaces/"+space+"/food/voice/stream?screen=home&week=2026-12-14")
	last := lines[len(lines)-1]
	if last["type"] != "error" || last["code"] != "agent_invalid" || last["stage"] != "agent" {
		t.Fatalf("last line = %v, want agent_invalid error at the agent stage", last)
	}
	var n int
	if err := st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM food_proposals`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("proposals written = %d, want 0 on invalid answer", n)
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

// Reasoning and tool-call chunks of the agent stream are forwarded as
// typed NDJSON events before the reply.
func TestFoodVoiceStreamReasoningAndToolEvents(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		deltas := []map[string]any{
			{"reasoning_content": "смотрю, что дома"},
			{"tool_calls": []any{map[string]any{"index": 0, "function": map[string]any{"name": "food_pantry", "arguments": `{"q":`}}}},
			{"tool_calls": []any{map[string]any{"index": 0, "function": map[string]any{"arguments": `"молоко"}`}}}},
			{"content": `{"reply":"Записала.","ops":[],"memories":[]}`},
		}
		for _, delta := range deltas {
			chunk, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": delta}}})
			fmt.Fprintf(w, "data: %s\n\n", chunk)
			if flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	})
	server, space, _ := newVoiceStreamServerWithChat(t, handler)
	lines := voiceStreamPost(t, server.URL+"/api/v1/workspaces/"+space+"/food/voice/stream?screen=home&week=2026-12-14")

	var reasoning, toolName, toolArgs string
	var order []string
	for _, line := range lines {
		order = append(order, line["type"].(string))
		switch line["type"] {
		case "reasoning":
			reasoning += line["text"].(string)
		case "tool":
			toolName, _ = line["name"].(string)
			toolArgs, _ = line["args"].(string)
		}
	}
	if reasoning != "смотрю, что дома" {
		t.Fatalf("reasoning = %q, events %v", reasoning, order)
	}
	if toolName != "food_pantry" || toolArgs != `{"q":"молоко"}` {
		t.Fatalf("tool = %q %q, want name with accumulated args", toolName, toolArgs)
	}
	if len(order) == 0 || order[len(order)-1] != "done" {
		t.Fatalf("event order = %v, want done last", order)
	}
}

// TestFoodVoiceStreamSegmentedPartialBeforeEOF is the streaming voice v2
// core scenario: the STT never emits partials during speech (gigaam), so
// the server segments by silence — after the first utterance's hangover
// the client must already hold a cumulative partial while the upload is
// still open; closing the upload finalises the second segment, the full
// transcript and the agent answer.
func TestFoodVoiceStreamSegmentedPartialBeforeEOF(t *testing.T) {
	chatHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		content := `{"reply":"Записала.","ops":[{"op":"shop.add","week":"2026-12-14","name":"молоко"}],"memories":[]}`
		chunk, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"delta": map[string]any{"content": content}}},
		})
		fmt.Fprintf(w, "data: %s\n\n", chunk)
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	})
	addr, conns := fakeWyomingUtteranceServer(t, []string{"кончилось", "молоко"})
	server, space, _ := newVoiceStreamServerWithChatSTT(t, chatHandler, addr)

	pr, pw := io.Pipe()
	url := server.URL + "/api/v1/workspaces/" + space + "/food/voice/stream?screen=home&week=2026-12-14"
	req, err := http.NewRequest(http.MethodPost, url, pr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "audio/L16; rate=16000; channels=1")
	req.Header.Set("Authorization", "Bearer good")
	type respResult struct {
		resp *http.Response
		err  error
	}
	respCh := make(chan respResult, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		respCh <- respResult{resp: resp, err: err}
	}()
	writeErr := make(chan error, 1)
	go func() {
		// First utterance: 5 speech frames + 7 hangover silence frames.
		if _, err := pw.Write(voicePCM(5, 7)); err != nil {
			writeErr <- err
			return
		}
		writeErr <- nil
	}()
	var resp *http.Response
	select {
	case res := <-respCh:
		if res.err != nil {
			t.Fatalf("POST: %v", res.err)
		}
		resp = res.resp
	case <-time.After(15 * time.Second):
		t.Fatal("no response headers before upload EOF: partial was not streamed live")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, want 200: %s", resp.StatusCode, raw)
	}
	reader := bufio.NewReader(resp.Body)
	readLine := func() map[string]any {
		t.Helper()
		type lineResult struct {
			line string
			err  error
		}
		ch := make(chan lineResult, 1)
		go func() {
			line, err := reader.ReadString('\n')
			ch <- lineResult{line: line, err: err}
		}()
		select {
		case res := <-ch:
			if res.err != nil {
				t.Fatalf("read NDJSON line: %v (partial %q)", res.err, res.line)
			}
			var parsed map[string]any
			if err := json.Unmarshal([]byte(strings.TrimSpace(res.line)), &parsed); err != nil {
				t.Fatalf("NDJSON line is not JSON: %q (%v)", res.line, err)
			}
			return parsed
		case <-time.After(15 * time.Second):
			t.Fatal("timed out waiting for an NDJSON line")
			return nil
		}
	}

	// The cumulative partial for segment 1 arrives while the upload is
	// still open (pw not closed yet).
	first := readLine()
	if first["type"] != "partial" || first["text"] != "кончилось" {
		t.Fatalf("first line = %v, want cumulative partial of segment 1", first)
	}
	if err := <-writeErr; err != nil {
		t.Fatalf("write segment 1: %v", err)
	}

	// Second utterance, then EOF finalises it.
	if _, err := pw.Write(voicePCM(4, 0)); err != nil {
		t.Fatalf("write segment 2: %v", err)
	}
	if err := pw.Close(); err != nil {
		t.Fatal(err)
	}
	var transcript string
	var sawDone bool
	for i := 0; i < 10 && !sawDone; i++ {
		line := readLine()
		switch line["type"] {
		case "transcript":
			transcript, _ = line["text"].(string)
		case "done":
			sawDone = true
			outcome, _ := line["outcome"].(map[string]any)
			if outcome["transcript"] != "кончилось молоко" {
				t.Errorf("done transcript = %v, want the cumulative text", outcome["transcript"])
			}
		case "error":
			t.Fatalf("unexpected error line %v", line)
		}
	}
	if !sawDone {
		t.Fatal("no done line after upload EOF")
	}
	if transcript != "кончилось молоко" {
		t.Errorf("transcript line = %q, want full cumulative text", transcript)
	}
	if got := conns.Load(); got != 2 {
		t.Errorf("Wyoming connections = %d, want one per segment (2)", got)
	}
}
