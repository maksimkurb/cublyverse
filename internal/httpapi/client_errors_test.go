package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/httpapi"
)

// reportAuth resolves "good" and "good-stranger" to two users and "pat" to a
// personal access token.
type reportAuth struct{ httpapi.AuthService }

func (reportAuth) ResolveSession(_ context.Context, r *http.Request) (auth.Session, bool) {
	switch auth.BearerToken(r) {
	case "good":
		return auth.Session{ID: "s1", PrincipalID: "user-1"}, true
	case "good-stranger":
		return auth.Session{ID: "s2", PrincipalID: "user-2"}, true
	case "pat":
		return auth.Session{ID: "p1", PrincipalID: "user-1", APITokenID: "t1", Scopes: []string{"profile:read"}}, true
	}
	return auth.Session{}, false
}

// logLine is one decoded log record. The handler logs before it answers, so the
// buffer is read only after the response arrived.
type logLine map[string]any

func clientErrorLines(t *testing.T, logs *bytes.Buffer) []logLine {
	t.Helper()
	var out []logLine
	for _, raw := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var line logLine
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			t.Fatalf("log line %q is not one JSON object: %v", raw, err)
		}
		if line["msg"] == "web client error" {
			out = append(out, line)
		}
	}
	return out
}

func postClientError(t *testing.T, url, token, body string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url+"/api/v1/client-errors", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "TestBrowser/1.0")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func clientErrorServer(t *testing.T) (string, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	server := newServer(t, httpapi.Deps{
		Auth:   reportAuth{},
		Logger: slog.New(slog.NewJSONHandler(logs, nil)),
	})
	return server.URL, logs
}

func TestClientErrorIsLogged(t *testing.T) {
	url, logs := clientErrorServer(t)
	body, err := json.Marshal(map[string]any{
		"kind":            "render",
		"message":         "TypeError: ops is not iterable\nlevel=ERROR msg=forged\u001b[31m",
		"stack":           "at x (https://verse.test/app/assets/index-1.js?sig=abc:1:2)\nat y Bearer secret.token",
		"component_stack": "at ProposalCard",
		"path":            "/app/food?invite=secret#tgWebAppData=secret",
		"app_version":     "/app/assets/index-1.js",
	})
	if err != nil {
		t.Fatal(err)
	}
	if status := postClientError(t, url, "good", string(body)); status != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", status)
	}
	lines := clientErrorLines(t, logs)
	if len(lines) != 1 {
		t.Fatalf("lines = %d, want 1: %s", len(lines), logs.String())
	}
	line := lines[0]
	want := map[string]string{
		"level":           "ERROR",
		"user_id":         "user-1",
		"kind":            "render",
		"path":            "/app/food",
		"message":         "TypeError: ops is not iterable level=ERROR msg=forged[31m",
		"stack":           "at x (https://verse.test/app/assets/index-1.js:1:2)\nat y Bearer ***",
		"component_stack": "at ProposalCard",
		"user_agent":      "TestBrowser/1.0",
		"app_version":     "/app/assets/index-1.js",
	}
	for key, value := range want {
		if line[key] != value {
			t.Errorf("%s = %q, want %q", key, line[key], value)
		}
	}
	if strings.Contains(logs.String(), "secret") {
		t.Errorf("a secret reached the log: %s", logs.String())
	}
}

func TestClientErrorCutsLongValues(t *testing.T) {
	url, logs := clientErrorServer(t)
	long := strings.Repeat("ф", 9000)
	body := `{"kind":"other","message":"` + long + `","stack":"` + long + `","path":"/app"}`
	if status := postClientError(t, url, "good", body); status != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", status)
	}
	line := clientErrorLines(t, logs)[0]
	if got := len([]rune(line["message"].(string))); got != 1000 {
		t.Errorf("message length = %d, want 1000", got)
	}
	if got := len([]rune(line["stack"].(string))); got != 8000 {
		t.Errorf("stack length = %d, want 8000", got)
	}
	if line["kind"] != "error" {
		t.Errorf("unknown kind = %q, want error", line["kind"])
	}
}

func TestClientErrorRefusals(t *testing.T) {
	const ok = `{"kind":"error","message":"boom","stack":"","path":"/app"}`
	tests := []struct {
		name, token, body string
		status            int
	}{
		{"anonymous", "", ok, http.StatusUnauthorized},
		{"personal access token", "pat", ok, http.StatusForbidden},
		{"empty message", "good", `{"kind":"error","message":" ","stack":"","path":"/app"}`, http.StatusBadRequest},
		{"not json", "good", `nope`, http.StatusBadRequest},
		{"too large", "good", `{"kind":"error","message":"` + strings.Repeat("a", 70<<10) + `","stack":"","path":"/app"}`, http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			url, logs := clientErrorServer(t)
			if status := postClientError(t, url, tc.token, tc.body); status != tc.status {
				t.Fatalf("status = %d, want %d", status, tc.status)
			}
			if lines := clientErrorLines(t, logs); len(lines) != 0 {
				t.Fatalf("logged %v", lines)
			}
		})
	}
}

func TestClientErrorRateLimitIsPerUser(t *testing.T) {
	url, logs := clientErrorServer(t)
	const body = `{"kind":"error","message":"boom","stack":"","path":"/app"}`
	for i := range 10 {
		if status := postClientError(t, url, "good", body); status != http.StatusNoContent {
			t.Fatalf("report %d: status = %d", i, status)
		}
	}
	if status := postClientError(t, url, "good", body); status != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", status)
	}
	if status := postClientError(t, url, "good-stranger", body); status != http.StatusNoContent {
		t.Fatalf("another user: status = %d", status)
	}
	if got := len(clientErrorLines(t, logs)); got != 11 {
		t.Fatalf("lines = %d, want 11", got)
	}
}
