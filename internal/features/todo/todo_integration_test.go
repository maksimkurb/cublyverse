package todo_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/features/todo"
	"github.com/maksimkurb/cublyverse/internal/httpapi"
	"github.com/maksimkurb/cublyverse/internal/outbox"
	"github.com/maksimkurb/cublyverse/internal/outbox/outboxtest"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

type fakeDelivery struct {
	sent   map[string][]unibot.Message
	broken map[string]bool
}

func (f *fakeDelivery) Send(_ context.Context, principalID string, message unibot.Message) ([]unibot.SentMessage, error) {
	if f.broken[principalID] {
		return nil, outbox.ErrNoRoute
	}
	f.sent[principalID] = append(f.sent[principalID], message)
	return []unibot.SentMessage{{}}, nil
}

type env struct {
	*todo.Service
	delivery         *fakeDelivery
	owner, anna, bob string
}

func newEnv(t *testing.T) env {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	databaseURL := testdb.StartMigrated(t)
	if err := store.Migrate(ctx, databaseURL, logger); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st, err := store.Open(ctx, databaseURL)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(st.Close)
	user := func(name string) string {
		email := name + "@example.com"
		row, err := st.Queries().CreateUser(ctx, db.CreateUserParams{
			OidcIssuer: "https://idp.example.com", OidcSubject: name, Email: &email, DisplayName: &name,
		})
		if err != nil {
			t.Fatalf("create user: %v", err)
		}
		return workspace.FormatID(row.ID)
	}
	delivery := &fakeDelivery{sent: map[string][]unibot.Message{}, broken: map[string]bool{}}
	return env{
		Service:  todo.New(st, outboxtest.New(delivery), "https://example.com/app/", logger),
		delivery: delivery, owner: user("<Иван>"), anna: user("Анна"), bob: user("Боб"),
	}
}

func must[T any](t *testing.T) func(T, error) T {
	return func(value T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return value
	}
}

func TestItems(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	list := must[todo.List](t)

	dacha := list(e.Create(ctx, e.owner, "  Дача  "))
	if dacha.Title != "Дача" || !dacha.IsOwner || len(dacha.Members) != 1 || len(dacha.Items) != 0 {
		t.Fatalf("new list = %+v", dacha)
	}
	list(e.AddItem(ctx, e.owner, dacha.ID, "Купить краску"))
	dacha = list(e.AddItem(ctx, e.owner, dacha.ID, "Покрасить забор"))
	if len(dacha.Items) != 2 || dacha.Items[0].Text != "Купить краску" || dacha.Items[0].DoneAt != nil {
		t.Fatalf("items = %+v", dacha.Items)
	}

	yes, no, text := true, false, "Купить белую краску"
	first := dacha.Items[0].ID
	done := list(e.UpdateItem(ctx, e.owner, dacha.ID, first, todo.ItemPatch{Done: &yes})).Items[0]
	if done.DoneAt == nil || done.DoneBy != e.owner {
		t.Fatalf("done item = %+v", done)
	}
	renamed := list(e.UpdateItem(ctx, e.owner, dacha.ID, first, todo.ItemPatch{Text: &text})).Items[0]
	if renamed.Text != text || renamed.DoneAt == nil {
		t.Fatalf("a new text must keep the mark: %+v", renamed)
	}
	open := list(e.UpdateItem(ctx, e.owner, dacha.ID, first, todo.ItemPatch{Done: &no})).Items[0]
	if open.DoneAt != nil || open.DoneBy != "" {
		t.Fatalf("reopened item = %+v", open)
	}
	list(e.UpdateItem(ctx, e.owner, dacha.ID, first, todo.ItemPatch{Done: &yes}))
	if left := list(e.ClearDone(ctx, e.owner, dacha.ID)).Items; len(left) != 1 || left[0].Text != "Покрасить забор" {
		t.Fatalf("after clearing = %+v", left)
	}
	if left := list(e.DeleteItem(ctx, e.owner, dacha.ID, dacha.Items[1].ID)).Items; len(left) != 0 {
		t.Fatalf("after deleting = %+v", left)
	}

	// An item of another list is unknown here.
	other := list(e.Create(ctx, e.owner, "Работа"))
	other = list(e.AddItem(ctx, e.owner, other.ID, "Отчёт"))
	if _, err := e.DeleteItem(ctx, e.owner, dacha.ID, other.Items[0].ID); !errors.Is(err, todo.ErrNotFound) {
		t.Fatalf("foreign item: %v", err)
	}

	for _, title := range []string{"  ", strings.Repeat("я", todo.MaxTitleRunes+1)} {
		var invalid *todo.ValidationError
		if _, err := e.Create(ctx, e.owner, title); !errors.As(err, &invalid) {
			t.Fatalf("title %q: %v", title, err)
		}
	}
}

func TestSharing(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	list := must[todo.List](t)
	share := must[todo.ShareResult](t)

	dacha := list(e.Create(ctx, e.owner, "Дача & дом"))
	list(e.AddItem(ctx, e.owner, dacha.ID, "Купить краску"))
	if _, err := e.AddItem(ctx, e.anna, dacha.ID, "Чужое"); !errors.Is(err, todo.ErrNotFound) {
		t.Fatalf("a private list must look unknown: %v", err)
	}

	e.delivery.broken[e.bob] = true
	result := share(e.Share(ctx, e.owner, dacha.ID, []string{e.anna, e.bob, e.anna, e.owner}))
	if len(result.List.Members) != 3 || result.List.Members[0].UserID != e.owner {
		t.Fatalf("members = %+v", result.List.Members)
	}
	if result.Notified != 1 || len(result.Unreached) != 1 || result.Unreached[0] != "Боб" {
		t.Fatalf("share result = %+v", result)
	}
	message := e.delivery.sent[e.anna][0]
	if want := "&lt;Иван&gt; делится с вами списком дел «<b>Дача &amp; дом</b>»."; message.HTML != want {
		t.Fatalf("html = %q, want %q", message.HTML, want)
	}
	if want := "https://example.com/app/reminders?tab=lists&list=" + dacha.ID; message.Actions[0][0].URL != want {
		t.Fatalf("link = %q, want %q", message.Actions[0][0].URL, want)
	}
	if len(e.delivery.sent[e.owner]) != 0 {
		t.Fatal("the owner must not be notified")
	}

	// Anna works with the list but does not manage it.
	seen := must[[]todo.List](t)(e.Lists(ctx, e.anna))
	if len(seen) != 1 || seen[0].IsOwner || len(seen[0].Items) != 1 {
		t.Fatalf("shared lists = %+v", seen)
	}
	yes := true
	marked := list(e.UpdateItem(ctx, e.anna, dacha.ID, seen[0].Items[0].ID, todo.ItemPatch{Done: &yes}))
	if marked.Items[0].DoneBy != e.anna {
		t.Fatalf("done by %q, want Anna", marked.Items[0].DoneBy)
	}
	again := list(e.UpdateItem(ctx, e.owner, dacha.ID, seen[0].Items[0].ID, todo.ItemPatch{Done: &yes}))
	if again.Items[0].DoneBy != e.anna {
		t.Fatal("a repeated mark must keep who did it first")
	}
	if _, err := e.Share(ctx, e.anna, dacha.ID, nil); !errors.Is(err, todo.ErrNotFound) {
		t.Fatalf("only the owner shares: %v", err)
	}
	if err := e.Delete(ctx, e.anna, dacha.ID); !errors.Is(err, todo.ErrNotFound) {
		t.Fatalf("only the owner deletes: %v", err)
	}
	if err := e.Leave(ctx, e.owner, dacha.ID); !errors.Is(err, todo.ErrOwner) {
		t.Fatalf("the owner cannot leave: %v", err)
	}

	// Taking Bob away tells nobody; Anna already knows.
	result = share(e.Share(ctx, e.owner, dacha.ID, []string{e.anna}))
	if result.Notified != 0 || len(result.Unreached) != 0 || len(e.delivery.sent[e.anna]) != 1 {
		t.Fatalf("second share = %+v", result)
	}
	if got := must[[]todo.List](t)(e.Lists(ctx, e.bob)); len(got) != 0 {
		t.Fatalf("Bob still sees %+v", got)
	}

	var invalid *todo.ValidationError
	if _, err := e.Share(ctx, e.owner, dacha.ID, []string{dacha.ID}); !errors.As(err, &invalid) {
		t.Fatalf("unknown person: %v", err)
	}
	if err := e.Leave(ctx, e.anna, dacha.ID); err != nil {
		t.Fatalf("leave: %v", err)
	}
	if err := e.Leave(ctx, e.anna, dacha.ID); !errors.Is(err, todo.ErrNotFound) {
		t.Fatalf("leave twice: %v", err)
	}
	if err := e.Delete(ctx, e.owner, dacha.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got := must[[]todo.List](t)(e.Lists(ctx, e.owner)); len(got) != 0 {
		t.Fatalf("after deleting = %+v", got)
	}
}

func TestPeople(t *testing.T) {
	e := newEnv(t)
	people := must[[]workspace.Candidate](t)
	if got := people(e.People(context.Background(), e.owner, "")); len(got) != 2 {
		t.Fatalf("people = %+v", got)
	}
	if got := people(e.People(context.Background(), e.owner, " анн ")); len(got) != 1 || got[0].UserID != e.anna {
		t.Fatalf("search = %+v", got)
	}
}

// tokenAuth signs in whoever the bearer token names.
type tokenAuth struct{ httpapi.AuthService }

func (tokenAuth) ResolveSession(_ context.Context, r *http.Request) (auth.Session, bool) {
	principal, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return auth.Session{PrincipalID: principal, Kind: auth.SessionKindBearer}, ok
}

func TestHTTP(t *testing.T) {
	e := newEnv(t)
	server := httptest.NewServer(httpapi.New(httpapi.Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Auth: tokenAuth{}, Todo: e.Service,
	}))
	defer server.Close()
	call := func(user, method, path, body string, want int) string {
		t.Helper()
		request, err := http.NewRequest(method, server.URL+"/api/v1/todo-lists"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		if user != "" {
			request.Header.Set("Authorization", "Bearer "+user)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = response.Body.Close() }()
		data, _ := io.ReadAll(response.Body)
		if response.StatusCode != want {
			t.Fatalf("%s %q = %d %s, want %d", method, path, response.StatusCode, data, want)
		}
		return string(data)
	}
	id := func(body, key string) string {
		t.Helper()
		_, rest, ok := strings.Cut(body, key)
		if !ok {
			t.Fatalf("no %s in %s", key, body)
		}
		_, rest, _ = strings.Cut(rest, `"id":"`)
		return rest[:36]
	}

	call("", "GET", "", "", 401)
	call("", "GET", "/people", "", 401)
	call(e.owner, "POST", "", `{"title":" "}`, 400)
	created := call(e.owner, "POST", "", `{"title":"Дача"}`, 201)
	list := "/" + id(created, "{")
	item := list + "/items/" + id(call(e.owner, "POST", list+"/items", `{"text":"Купить краску"}`, 201), `"items":`)
	call(e.anna, "PATCH", item, `{"done":true}`, 404)
	call(e.owner, "GET", "/people?query=анна", "", 200)
	if got := call(e.owner, "PUT", list+"/members", `{"user_ids":["`+e.anna+`"]}`, 200); !strings.Contains(got, `"notified":1`) {
		t.Fatalf("share = %s", got)
	}
	if got := call(e.anna, "PATCH", item, `{"done":true}`, 200); !strings.Contains(got, `"done_by":"`+e.anna+`"`) {
		t.Fatalf("done = %s", got)
	}
	call(e.owner, "PATCH", list, `{"title":"Дом"}`, 200)
	call(e.owner, "POST", list+"/leave", "", 409)
	call(e.anna, "POST", list+"/leave", "", 204)
	call(e.owner, "DELETE", item, "", 200)
	call(e.owner, "POST", list+"/clear-done", "", 200)
	call(e.anna, "DELETE", list, "", 404)
	call(e.owner, "DELETE", list, "", 204)
	call(e.owner, "DELETE", "/nope", "", 404)
}
