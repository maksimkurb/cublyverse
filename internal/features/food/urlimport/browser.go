package urlimport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Browser is a Camofox REST client (the browser backend Hermes can also use):
// it opens the page in a real browser tab and returns the rendered HTML, for
// sites that refuse plain HTTP or draw the recipe with scripts. The instance
// is optional configuration (FOOD_IMPORT_BROWSER_URL/_KEY); without it the
// import fails cleanly at the fetch step.
type Browser struct {
	BaseURL string
	APIKey  string
	Client  *http.Client
}

// Configured reports whether a browser address is set.
func (b *Browser) Configured() bool { return b != nil && strings.TrimSpace(b.BaseURL) != "" }

func (b *Browser) client() *http.Client {
	if b.Client != nil {
		return b.Client
	}
	return &http.Client{Timeout: 60 * time.Second}
}

func (b *Browser) call(ctx context.Context, method, path string, body any) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("browser request: %w", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(b.BaseURL, "/")+path, reader)
	if err != nil {
		return nil, fmt.Errorf("browser request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if b.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+b.APIKey)
		req.Header.Set("X-API-Key", b.APIKey)
	}
	resp, err := b.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("browser request failed")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxPageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("browser answer: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &ErrStatus{Status: resp.StatusCode, URL: path}
	}
	return data, nil
}

// FetchPageBrowser opens raw in a browser tab and returns the rendered page:
// the full HTML via /evaluate when the instance allows it, else the snapshot
// text wrapped as a page (the parser then only finds text and images).
func (b *Browser) FetchPageBrowser(ctx context.Context, raw string) ([]byte, error) {
	if !b.Configured() {
		return nil, fmt.Errorf("browser is not configured")
	}
	tabRaw, err := b.call(ctx, http.MethodPost, "/tabs", map[string]any{"url": raw})
	if err != nil {
		return nil, err
	}
	var tab struct {
		TabID string `json:"tabId"`
		ID    string `json:"id"`
	}
	_ = json.Unmarshal(tabRaw, &tab)
	tabID := tab.TabID
	if tabID == "" {
		tabID = tab.ID
	}
	if tabID == "" {
		return nil, fmt.Errorf("browser: no tab id in the answer")
	}
	defer func() { _, _ = b.call(ctx, http.MethodDelete, "/tabs/"+tabID, nil) }()
	if _, err := b.call(ctx, http.MethodPost, "/tabs/"+tabID+"/navigate", map[string]any{"url": raw}); err != nil {
		return nil, err
	}
	// Preferred: the rendered HTML (JSON-LD included) via evaluate.
	evalRaw, err := b.call(ctx, http.MethodPost, "/tabs/"+tabID+"/evaluate", map[string]any{
		"expression": "document.documentElement.outerHTML",
	})
	if err == nil {
		var env struct {
			Result json.RawMessage `json:"result"`
			Value  json.RawMessage `json:"value"`
		}
		if json.Unmarshal(evalRaw, &env) == nil {
			for _, candidate := range []json.RawMessage{env.Result, env.Value} {
				var text string
				if json.Unmarshal(candidate, &text) == nil && strings.TrimSpace(text) != "" {
					return []byte(text), nil
				}
			}
		}
		// Some instances answer with the bare JSON string/HTML.
		var text string
		if json.Unmarshal(evalRaw, &text) == nil && strings.TrimSpace(text) != "" {
			return []byte(text), nil
		}
		if strings.Contains(string(evalRaw), "<html") {
			return evalRaw, nil
		}
	}
	// Fallback: the accessibility snapshot as text.
	snapRaw, err := b.call(ctx, http.MethodGet, "/tabs/"+tabID+"/snapshot", nil)
	if err != nil {
		return nil, err
	}
	return []byte("<html><body><pre>" + string(snapRaw) + "</pre></body></html>"), nil
}
