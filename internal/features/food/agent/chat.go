package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
)

// Message is one chat message.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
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
	Name      string
	Arguments json.RawMessage
}

// ChatResponse is the first choice of the answer.
type ChatResponse struct {
	Content   string
	ToolCalls []ToolCall
	// SessionID is the Hermes session this call ran in, from the
	// X-Hermes-Session-Id response header (empty when the gateway sends
	// none). Stateless callers delete it via DeleteSession so one-shot
	// calls (step markup, planner rounds) do not accumulate threads.
	SessionID string
}

// Chat calls POST {base}/v1/chat/completions.
type Chat struct{ b base }

// NewChat builds a chat completions client.
func NewChat(cfg Config) *Chat { return &Chat{b: newBase(cfg)} }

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
	if len(r.Tools) > 0 {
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
	raw, err := json.Marshal(payload)
	if err != nil {
		return ChatResponse{}, errors.New("agent chat: request is not encodable")
	}
	req, err := http.NewRequest(http.MethodPost, c.b.cfg.BaseURL+"/v1/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return ChatResponse{}, errors.New("agent chat: bad endpoint address")
	}
	req.Header.Set("Content-Type", "application/json")
	body, header, err := c.b.doFull(ctx, "chat", req)
	if err != nil {
		return ChatResponse{}, err
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content   *string `json:"content"`
				ToolCalls []struct {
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
	msg := out.Choices[0].Message
	resp := ChatResponse{SessionID: header.Get("X-Hermes-Session-Id")}
	if msg.Content != nil {
		resp.Content = *msg.Content
	}
	for _, tc := range msg.ToolCalls {
		resp.ToolCalls = append(resp.ToolCalls, ToolCall{Name: tc.Function.Name, Arguments: json.RawMessage(tc.Function.Arguments)})
	}
	return resp, nil
}
