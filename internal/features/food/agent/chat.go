package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// Message is one chat message. ToolCalls and ToolCallID carry the
// assistant tool-call / tool-result turns of a tool-using conversation
// (the voice dialog keeps them in its in-memory history).
type Message struct {
	Role       string            `json:"role"`
	Content    string            `json:"content,omitempty"`
	ToolCalls  []MessageToolCall `json:"tool_calls,omitempty"`
	ToolCallID string            `json:"tool_call_id,omitempty"`
}

// MessageToolCall is one assistant tool call inside a history Message.
type MessageToolCall struct {
	ID       string              `json:"id"`
	Type     string              `json:"type"`
	Function MessageToolFunction `json:"function"`
}

// MessageToolFunction is the function payload of a MessageToolCall.
type MessageToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// Tool is a function the model may call; Parameters is a JSON Schema.
type Tool struct {
	Name        string
	Description string
	Parameters  json.RawMessage
}

// ChatRequest is one chat completion request.
type ChatRequest struct {
	// Model overrides the configured model (for example FOOD_ENRICH_MODEL).
	Model    string
	Messages []Message
	// Tools, when set, are offered to the model.
	Tools []Tool
	// ForceTool makes the model call Tools[0]: tool_choice names it.
	ForceTool bool
	// JSONMode asks for a JSON object answer (response_format json_object).
	JSONMode bool
	// Temperature is sent when not nil.
	Temperature *float64
}

// ToolCall is a function call made by the model; Arguments is raw JSON.
type ToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
}

// ChatResponse is the first choice of the answer.
type ChatResponse struct {
	Content   string
	Reasoning string
	ToolCalls []ToolCall
	// FinishReason is the provider's finish_reason (stop, length,
	// tool_calls, ...), empty when the gateway sends none.
	FinishReason string
	// SessionID is the Hermes session this call ran in, from the
	// X-Hermes-Session-Id response header (empty when the gateway sends
	// none). Stateless callers delete it via DeleteSession so one-shot
	// calls (step markup, planner rounds) do not accumulate threads.
	SessionID string
}

// Usage is the token accounting a provider reports with an answer; zero
// fields mean the gateway sent none.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	// CachedTokens is the part of the prompt served from the prefix cache.
	CachedTokens int
}

// usageWire is the OpenAI `usage` object.
type usageWire struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	PromptDetails    struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

func (u *usageWire) usage() Usage {
	if u == nil {
		return Usage{}
	}
	return Usage{PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, CachedTokens: u.PromptDetails.CachedTokens}
}

// requestShape is what a request weighs, in bytes: what to look at when the
// prompt tokens grow. Texts never reach a log, only sizes.
type requestShape struct {
	messages    int
	systemBytes int
	toolsCount  int
	toolsBytes  int
	bodyBytes   int
}

func shapeOf(r ChatRequest, body []byte) requestShape {
	shape := requestShape{messages: len(r.Messages), toolsCount: len(r.Tools), bodyBytes: len(body)}
	for _, m := range r.Messages {
		if m.Role == "system" {
			shape.systemBytes += len(m.Content)
		}
	}
	for _, t := range r.Tools {
		shape.toolsBytes += len(t.Name) + len(t.Description) + len(t.Parameters)
	}
	return shape
}

// logUsage records the weight of a request and the tokens the provider
// reported for it (0 when the gateway reports none).
func (c *Chat) logUsage(ctx context.Context, op string, shape requestShape, usage Usage) {
	c.b.logger.InfoContext(ctx, "food llm usage", slog.String("op", op),
		slog.Int("messages", shape.messages), slog.Int("system_bytes", shape.systemBytes),
		slog.Int("tools", shape.toolsCount), slog.Int("tools_bytes", shape.toolsBytes),
		slog.Int("body_bytes", shape.bodyBytes),
		slog.Int("prompt_tokens", usage.PromptTokens), slog.Int("completion_tokens", usage.CompletionTokens),
		slog.Int("cached_tokens", usage.CachedTokens))
}

// Paths of the Hermes client-tools-proxy plugin. Where it is installed, the
// endpoint forwards client OpenAI tools to the provider as they are, so the
// tool-using voice dialog is sent there instead of to the agent loop.
const (
	chatPath      = "/v1/chat/completions"
	proxyChatPath = "/v1/proxy/chat/completions"
	proxyCapsPath = "/v1/proxy/capabilities"
)

// Chat calls POST {base}/v1/chat/completions, or the client-tools proxy path
// once ClientToolsSupport has found the proxy on the endpoint.
type Chat struct {
	b     base
	proxy atomic.Bool
}

// NewChat builds a chat completions client.
func NewChat(cfg Config) *Chat { return &Chat{b: newBase(cfg)} }

// chatURL is the completions address: the proxy path when it was detected.
func (c *Chat) chatURL() string {
	if c.proxy.Load() {
		return c.b.cfg.BaseURL + proxyChatPath
	}
	return c.b.cfg.BaseURL + chatPath
}

// Configured reports whether the endpoint has an address and a model.
func (c *Chat) Configured() bool { return c.b.configured() }

// DeleteSession deletes one Hermes session thread created by a stateless
// call: DELETE {base}/api/sessions/{id} (the profile prefix, when set, is
// already part of the base URL). Best-effort cleanup — callers ignore the
// error so a failed delete never fails the meal feature.
func (c *Chat) DeleteSession(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	req, err := http.NewRequest(http.MethodDelete, c.b.cfg.BaseURL+"/api/sessions/"+url.PathEscape(id), nil)
	if err != nil {
		return errors.New("agent chat: bad endpoint address")
	}
	_, err = c.b.do(ctx, "session-delete", req)
	return err
}

// Complete sends the request and returns the first choice.
func (c *Chat) Complete(ctx context.Context, r ChatRequest) (ChatResponse, error) {
	if !c.Configured() {
		return ChatResponse{}, ErrNotConfigured
	}
	model := r.Model
	if model == "" {
		model = c.b.cfg.Model
	}
	payload := map[string]any{"model": model, "messages": r.Messages}
	if r.Temperature != nil {
		payload["temperature"] = *r.Temperature
	}
	if r.JSONMode {
		payload["response_format"] = map[string]string{"type": "json_object"}
	}
	addTools(payload, r)
	raw, err := json.Marshal(payload)
	if err != nil {
		return ChatResponse{}, errors.New("agent chat: request is not encodable")
	}
	req, err := http.NewRequest(http.MethodPost, c.chatURL(), bytes.NewReader(raw))
	if err != nil {
		return ChatResponse{}, errors.New("agent chat: bad endpoint address")
	}
	req.Header.Set("Content-Type", "application/json")
	body, header, err := c.b.doFull(ctx, "chat", req)
	if err != nil {
		return ChatResponse{}, err
	}
	var out struct {
		Usage   *usageWire `json:"usage"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content          *string `json:"content"`
				ReasoningContent *string `json:"reasoning_content"`
				Reasoning        *string `json:"reasoning"`
				ToolCalls        []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Choices) == 0 {
		return ChatResponse{}, errors.New("agent chat: answer has no choices")
	}
	c.logUsage(ctx, "chat", shapeOf(r, raw), out.Usage.usage())
	choice := out.Choices[0]
	msg := choice.Message
	resp := ChatResponse{SessionID: header.Get("X-Hermes-Session-Id"), FinishReason: choice.FinishReason}
	if msg.Content != nil {
		resp.Content = *msg.Content
	}
	if msg.ReasoningContent != nil && *msg.ReasoningContent != "" {
		resp.Reasoning = *msg.ReasoningContent
	} else if msg.Reasoning != nil {
		resp.Reasoning = *msg.Reasoning
	}
	for _, tc := range msg.ToolCalls {
		resp.ToolCalls = append(resp.ToolCalls, ToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: json.RawMessage(tc.Function.Arguments)})
	}
	return resp, nil
}

// addTools puts the OpenAI tools payload (and the forced tool choice, when
// asked) into a request body. Shared by Complete and StreamComplete so both
// can run a tool-using conversation.
func addTools(payload map[string]any, r ChatRequest) {
	if len(r.Tools) == 0 {
		return
	}
	tools := make([]map[string]any, len(r.Tools))
	for i, t := range r.Tools {
		params := t.Parameters
		if len(params) == 0 {
			params = json.RawMessage(`{"type":"object"}`)
		}
		tools[i] = map[string]any{"type": "function", "function": map[string]any{
			"name": t.Name, "description": t.Description, "parameters": params,
		}}
	}
	payload["tools"] = tools
	if r.ForceTool {
		payload["tool_choice"] = map[string]any{"type": "function", "function": map[string]string{"name": r.Tools[0].Name}}
	}
}

// StreamDelta is one typed fragment of a streaming completion: content,
// reasoning (delta.reasoning_content or delta.reasoning, when the gateway
// forwards it — some do not) or one tool-call fragment. Tool calls are
// accumulated by ToolIndex: ToolName is the name-so-far (usually whole on
// the first fragment) and ToolArgsDelta is this chunk's arguments piece.
type StreamDelta struct {
	Content       string
	Reasoning     string
	ToolIndex     int
	ToolID        string
	ToolName      string
	ToolArgsDelta string
	// FinishReason is the provider's finish_reason when a chunk carries
	// one (empty on ordinary deltas).
	FinishReason string
}

// StreamComplete sends the request with stream:true and returns a channel
// of typed deltas in arrival order; the channel closes when the stream
// ends ([DONE] or EOF). A non-streaming endpoint (no text/event-stream
// answer) is an error before any delta, so the caller can fall back to
// Complete. The configured timeout bounds the whole stream. Texts never
// reach a log.
func (c *Chat) StreamComplete(ctx context.Context, r ChatRequest) (<-chan StreamDelta, error) {
	if !c.Configured() {
		return nil, ErrNotConfigured
	}
	model := r.Model
	if model == "" {
		model = c.b.cfg.Model
	}
	payload := map[string]any{"model": model, "messages": r.Messages, "stream": true,
		"stream_options": map[string]any{"include_usage": true}}
	if r.Temperature != nil {
		payload["temperature"] = *r.Temperature
	}
	if r.JSONMode {
		payload["response_format"] = map[string]string{"type": "json_object"}
	}
	addTools(payload, r)
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, errors.New("agent chat: request is not encodable")
	}
	ctx, cancel := context.WithTimeout(ctx, c.b.cfg.Timeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.chatURL(), bytes.NewReader(raw))
	if err != nil {
		cancel()
		return nil, errors.New("agent chat: bad endpoint address")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if c.b.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.b.cfg.APIKey)
	}
	start := time.Now()
	respBody, err := func() (io.ReadCloser, error) {
		resp, err := c.b.client.Do(req)
		if err != nil {
			c.b.logger.WarnContext(ctx, "food llm call failed", slog.String("op", "chat"), slog.Duration("duration", time.Since(start)))
			cancel()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, context.DeadlineExceeded
			}
			return nil, errors.New("agent chat: request failed")
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))
			_ = resp.Body.Close()
			c.b.logger.InfoContext(ctx, "food llm call", slog.String("op", "chat"), slog.Int("status", resp.StatusCode), slog.Duration("duration", time.Since(start)))
			cancel()
			return nil, &StatusError{Op: "chat", Status: resp.StatusCode}
		}
		c.b.logger.InfoContext(ctx, "food llm call", slog.String("op", "chat"), slog.Int("status", resp.StatusCode), slog.Duration("duration", time.Since(start)))
		return resp.Body, nil
	}()
	if err != nil {
		return nil, err
	}
	out := make(chan StreamDelta, 8)
	shape := shapeOf(r, raw)
	go func() {
		defer close(out)
		var usage Usage
		defer func() {
			_ = respBody.Close()
			cancel()
			c.logUsage(context.WithoutCancel(ctx), "chat_stream", shape, usage)
		}()
		scanner := bufio.NewScanner(respBody)
		scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
		tools := map[int]*streamToolAcc{}
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			data, ok := strings.CutPrefix(line, "data:")
			if !ok {
				continue
			}
			data = strings.TrimSpace(data)
			if data == "[DONE]" {
				return
			}
			if u := parseStreamUsage(data); u != (Usage{}) {
				usage = u
			}
			for _, delta := range parseStreamDelta(data, tools) {
				select {
				case out <- delta:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

// parseStreamUsage reads the `usage` object of a chunk (the last chunk of a
// stream asked with include_usage); zero when the chunk has none.
func parseStreamUsage(data string) Usage {
	if !strings.Contains(data, `"usage"`) {
		return Usage{}
	}
	var chunk struct {
		Usage *usageWire `json:"usage"`
	}
	if err := json.Unmarshal([]byte(data), &chunk); err != nil {
		return Usage{}
	}
	return chunk.Usage.usage()
}

// streamToolAcc accumulates one streamed tool call by its index.
type streamToolAcc struct {
	id   string
	name string
	args string
}

// parseStreamDelta extracts the typed deltas of one SSE chunk
// (choices[0].delta): reasoning (reasoning_content, falling back to
// reasoning), content and tool_calls fragments accumulated by index.
// Unparseable chunks yield nothing (skipped, never fatal).
func parseStreamDelta(data string, tools map[int]*streamToolAcc) []StreamDelta {
	var chunk struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Delta        struct {
				Content          *string `json:"content"`
				ReasoningContent *string `json:"reasoning_content"`
				Reasoning        *string `json:"reasoning"`
				ToolCalls        []struct {
					Index    *int   `json:"index"`
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
		} `json:"choices"`
	}
	if err := json.Unmarshal([]byte(data), &chunk); err != nil || len(chunk.Choices) == 0 {
		return nil
	}
	choice := chunk.Choices[0]
	delta := choice.Delta
	var out []StreamDelta
	if delta.ReasoningContent != nil && *delta.ReasoningContent != "" {
		out = append(out, StreamDelta{Reasoning: *delta.ReasoningContent})
	} else if delta.Reasoning != nil && *delta.Reasoning != "" {
		out = append(out, StreamDelta{Reasoning: *delta.Reasoning})
	}
	if delta.Content != nil && *delta.Content != "" {
		out = append(out, StreamDelta{Content: *delta.Content})
	}
	for pos, tc := range delta.ToolCalls {
		if tc.Function.Name == "" && tc.Function.Arguments == "" {
			// Placeholder tool-call chunks (some providers send an empty
			// entry first): nothing to accumulate or emit.
			continue
		}
		index := pos
		if tc.Index != nil {
			index = *tc.Index
		}
		acc := tools[index]
		if acc == nil {
			acc = &streamToolAcc{}
			tools[index] = acc
		}
		if tc.ID != "" {
			acc.id = tc.ID
		}
		acc.name += tc.Function.Name
		acc.args += tc.Function.Arguments
		out = append(out, StreamDelta{ToolIndex: index, ToolID: acc.id, ToolName: acc.name, ToolArgsDelta: tc.Function.Arguments})
	}
	if choice.FinishReason != "" {
		out = append(out, StreamDelta{FinishReason: choice.FinishReason})
	}
	return out
}

// ClientToolsSupport reports whether the endpoint passes client OpenAI tools
// through. It reads {base}/v1/capabilities, which Hermes serves: a server
// that runs tools itself (runtime.tool_execution "server") ignores client
// tools. A plain OpenAI-compatible provider has no such route (404/405), so
// its tools work. known is false when the answer says nothing (network
// error, auth failure, unparsable body); callers keep the safe text mode.
func (c *Chat) ClientToolsSupport(ctx context.Context) (supported, known bool) {
	if c.probeProxy(ctx) {
		return true, true
	}
	req, err := http.NewRequest(http.MethodGet, c.b.cfg.BaseURL+"/v1/capabilities", nil)
	if err != nil {
		return false, false
	}
	body, err := c.b.do(ctx, "capabilities", req)
	if err != nil {
		var se *StatusError
		if errors.As(err, &se) && (se.Status == http.StatusNotFound || se.Status == http.StatusMethodNotAllowed) {
			return true, true
		}
		return false, false
	}
	var caps struct {
		Runtime struct {
			ToolExecution string `json:"tool_execution"`
		} `json:"runtime"`
	}
	if json.Unmarshal(body, &caps) != nil {
		return false, false
	}
	// A capabilities document without a tool_execution field is not
	// Hermes' (or says nothing about tools): do not guess.
	if caps.Runtime.ToolExecution == "" {
		return false, false
	}
	return caps.Runtime.ToolExecution != "server", true
}

// probeProxy looks for the client-tools-proxy plugin on the endpoint
// (GET {base}/v1/proxy/capabilities). When it answers, later chat calls go to
// its chat route, which passes client tools through. Any other answer (404 on
// a plain Hermes or provider, a network error) leaves the default path.
func (c *Chat) probeProxy(ctx context.Context) bool {
	req, err := http.NewRequest(http.MethodGet, c.b.cfg.BaseURL+proxyCapsPath, nil)
	if err != nil {
		return false
	}
	body, err := c.b.do(ctx, "proxy capabilities", req)
	if err != nil {
		return false
	}
	var caps struct {
		ClientTools bool `json:"client_tools"`
	}
	if json.Unmarshal(body, &caps) != nil || !caps.ClientTools {
		return false
	}
	if !c.proxy.Swap(true) {
		c.b.logger.Info("food agent: client-tools proxy found, voice dialog uses " + proxyChatPath)
	}
	return true
}
