package httpapi

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// streamAuth is the minimal AuthService stub for the stream tests: "good"
// resolves to the fixture user, "good-stranger" to a non-member, "pat" to a
// personal access token (session middleware must answer 403 for it).
type streamAuth struct {
	user     string
	stranger string
}

func (a streamAuth) ResolveSession(_ context.Context, r *http.Request) (auth.Session, bool) {
	token := auth.BearerToken(r)
	switch token {
	case "good":
		return auth.Session{ID: "s1", PrincipalID: a.user}, true
	case "good-stranger":
		return auth.Session{ID: "s2", PrincipalID: a.stranger}, true
	case "pat":
		return auth.Session{ID: "p1", PrincipalID: a.user, APITokenID: "t1", Scopes: []string{"profile:read"}}, true
	}
	return auth.Session{}, false
}

func (a streamAuth) Profile(context.Context, string) (auth.Profile, error) {
	return auth.Profile{}, nil
}

func (a streamAuth) UpdateSettings(context.Context, string, auth.Settings) (auth.Profile, error) {
	return auth.Profile{}, nil
}

func (a streamAuth) RevokeSession(context.Context, string) error { return nil }

func (a streamAuth) AuthenticateTelegram(context.Context, string) (auth.TelegramAuthResult, error) {
	return auth.TelegramAuthResult{}, nil
}

func (a streamAuth) ClearedSessionCookie() string { return "" }

func (a streamAuth) ListAPITokens(context.Context, string) ([]auth.APIToken, error) {
	return nil, nil
}

func (a streamAuth) CreateAPIToken(context.Context, string, string, []string, *int) (auth.APIToken, string, error) {
	return auth.APIToken{}, "", nil
}

func (a streamAuth) RevokeAPIToken(context.Context, string, string) error { return nil }

func newStreamServer(t *testing.T) (*httptest.Server, string) {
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
	svc := food.New(st, wss, food.WithNotifier(food.NewPgNotifier(st)))
	hub := food.NewHub(st, wss, food.StreamConfig{
		KeepaliveInterval: time.Hour,
		PresenceInterval:  time.Hour,
		PresenceTTL:       75 * time.Second,
		ShoppingDelay:     300 * time.Millisecond,
		QueueSize:         256,
	})
	hub.AttachService(svc)
	hub.Start(context.Background())
	t.Cleanup(hub.Close)
	server := httptest.NewServer(New(Deps{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:    streamAuth{user: user, stranger: stranger},
		Food:    svc,
		FoodHub: hub,
	}))
	t.Cleanup(server.Close)
	return server, space.ID
}

func streamGet(t *testing.T, url, token string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// TestFoodStreamAuth checks the edge of the stream: no session is 401, a
// personal access token is 403 (the middleware closes unmapped paths for
// tokens), a foreign space is 404 and a non-Monday week is 400.
func TestFoodStreamAuth(t *testing.T) {
	server, space := newStreamServer(t)
	base := server.URL + "/api/v1/workspaces/" + space + "/food/stream"

	if resp := streamGet(t, base+"?week=2026-12-14", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no session: status = %d, want 401", resp.StatusCode)
	}
	if resp := streamGet(t, base+"?week=2026-12-14", "pat"); resp.StatusCode != http.StatusForbidden {
		t.Errorf("PAT: status = %d, want 403", resp.StatusCode)
	}
	if resp := streamGet(t, server.URL+"/api/v1/workspaces/00000000-0000-0000-0000-000000000000/food/stream?week=2026-12-14", "good"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown space: status = %d, want 404", resp.StatusCode)
	}
	if resp := streamGet(t, base+"?week=2026-12-15", "good"); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("non-Monday: status = %d, want 400", resp.StatusCode)
	}
	if resp := streamGet(t, base+"", "good"); resp.StatusCode != http.StatusOK {
		t.Errorf("default week: status = %d, want 200", resp.StatusCode)
		_ = resp.Body.Close()
	} else {
		_ = resp.Body.Close()
	}
}

// TestFoodStreamFirstFrame checks that a connected stream starts with the
// snapshot and speaks SSE.
func TestFoodStreamFirstFrame(t *testing.T) {
	server, space := newStreamServer(t)
	resp := streamGet(t, server.URL+"/api/v1/workspaces/"+space+"/food/stream?week=2026-12-14", "good")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	reader := bufio.NewReader(resp.Body)
	var first string
	done := make(chan struct{})
	go func() {
		defer close(done)
		line, _ := reader.ReadString('\n')
		first = strings.TrimSpace(line)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the snapshot frame")
	}
	if !strings.HasPrefix(first, "data: ") || !strings.Contains(first, `"snapshot"`) {
		t.Errorf("first frame = %q, want a snapshot data frame", first)
	}
}
