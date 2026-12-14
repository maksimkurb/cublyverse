// Package agent holds the small clients of the OpenAI-compatible endpoints the
// food module talks to: speech to text and chat completions.
//
// Privacy (docs/food/DESIGN.md section 7): request and response texts, audio
// and API keys never reach a log or an error message. Only the duration and
// the status are logged.
package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// maxResponseBytes caps what is read from an endpoint.
const maxResponseBytes = 4 << 20

// ErrNotConfigured is returned when the endpoint has no address or model.
var ErrNotConfigured = errors.New("agent: endpoint is not configured")

// Config describes one endpoint.
type Config struct {
	// BaseURL is the server address without "/v1".
	BaseURL string
	// Profile is an optional Hermes gateway profile (FOOD_AGENT_PROFILE):
	// requests then go to {BaseURL}/p/{Profile}/v1/... — multiplexed
	// secondary profiles on one Hermes gateway.
	Profile string
	APIKey  string
	Model   string
	// Protocol selects the STT wire protocol ("openai" HTTP — the default —
	// or "wyoming" TCP for STT clients; chat clients ignore it).
	Protocol string
	// Timeout bounds one call, connection to last byte. Zero means 30 s.
	Timeout time.Duration
	// StreamIdleTimeout overrides the Wyoming streaming idle deadline
	// (the silence gap tolerated between transcript events). Zero means
	// max(Timeout, MinStreamIdleTimeout).
	StreamIdleTimeout time.Duration
	// HTTPClient is optional; tests may inject one.
	HTTPClient *http.Client
	Logger     *slog.Logger
}

type base struct {
	cfg    Config
	client *http.Client
	logger *slog.Logger
}

func newBase(cfg Config) base {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.Profile != "" {
		cfg.BaseURL += "/p/" + cfg.Profile
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{}
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return base{cfg: cfg, client: client, logger: logger}
}

func (b base) configured() bool { return b.cfg.BaseURL != "" && b.cfg.Model != "" }

// do sends req with the timeout and the bearer key and returns the body of a
// 2xx answer. Errors carry the status code only, never the body.
func (b base) do(ctx context.Context, op string, req *http.Request) ([]byte, error) {
	body, _, err := b.doFull(ctx, op, req)
	return body, err
}

// doFull is do plus the response headers (session id provenance).
func (b base) doFull(ctx context.Context, op string, req *http.Request) ([]byte, http.Header, error) {
	ctx, cancel := context.WithTimeout(ctx, b.cfg.Timeout)
	defer cancel()
	req = req.WithContext(ctx)
	if b.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+b.cfg.APIKey)
	}
	start := time.Now()
	resp, err := b.client.Do(req)
	if err != nil {
		b.logger.WarnContext(ctx, "food llm call failed", slog.String("op", op),
			slog.Duration("duration", time.Since(start)), slog.Bool("timeout", errors.Is(ctx.Err(), context.DeadlineExceeded)))
		// url.Error would repeat the address; keep only the cause kind.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, nil, fmt.Errorf("agent %s: %w", op, context.DeadlineExceeded)
		}
		return nil, nil, fmt.Errorf("agent %s: request failed", op)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	b.logger.InfoContext(ctx, "food llm call", slog.String("op", op),
		slog.Int("status", resp.StatusCode), slog.Duration("duration", time.Since(start)))
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, nil, fmt.Errorf("agent %s: %w", op, context.DeadlineExceeded)
		}
		return nil, nil, fmt.Errorf("agent %s: reading the answer failed", op)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, nil, &StatusError{Op: op, Status: resp.StatusCode}
	}
	return body, resp.Header, nil
}

// StatusError is a non-2xx answer. It carries no body on purpose.
type StatusError struct {
	Op     string
	Status int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("agent %s: status %d", e.Op, e.Status)
}
