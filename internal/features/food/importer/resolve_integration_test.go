package importer_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
	"github.com/maksimkurb/cublyverse/internal/store"
)

// Integration tests of the dictionary resolver (F2-10, DESIGN §3 "Разбор
// ингредиентов"). The model is a fake HTTP endpoint answering chat
// completions; the store is real. Pure answer validation lives in
// llm/llm_test.go.

// resolveFake is a seeded store with a fake LLM endpoint answering chat
// completions with the canned content.
type resolveFake struct {
	st   *store.Store
	srv  *httptest.Server
	hits *atomic.Int64
	body *atomic.Value
}

func newResolveFake(t *testing.T) *resolveFake {
	t.Helper()
	f := &resolveFake{st: newStore(t), hits: &atomic.Int64{}, body: &atomic.Value{}}
	f.body.Store("")
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		content := f.body.Load().(string)
		envelope, err := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
		})
		if err != nil {
			t.Errorf("envelope: %v", err)
		}
		_, _ = w.Write(envelope)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *resolveFake) client() *agent.Chat {
	return agent.NewChat(agent.Config{BaseURL: f.srv.URL, Model: "m"})
}

func (f *resolveFake) resolver() *importer.Resolver {
	return &importer.Resolver{Store: f.st, Log: quiet(), LockClass: food.LockClassFood}
}

// resolveAnswer encodes decisions the way the model would send them.
func resolveAnswer(t *testing.T, decisions ...any) string {
	t.Helper()
	out, err := json.Marshal(map[string]any{"decisions": decisions})
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func resolveMapping(name, id string) any {
	return map[string]any{"name": name, "ingredient_id": id}
}

// approvedID returns one approved ingredient id of the seeded dictionary.
func approvedID(t *testing.T, f *resolveFake) string {
	t.Helper()
	var id string
	if err := f.st.Pool().QueryRow(context.Background(),
		`SELECT id::text FROM food_ingredients WHERE status = 'approved' ORDER BY id LIMIT 1`).Scan(&id); err != nil {
		t.Fatalf("approved ingredient: %v", err)
	}
	return id
}

// seedUnmatched writes unresolved names with their frequencies.
func seedUnmatched(t *testing.T, f *resolveFake, rows ...[3]any) {
	t.Helper()
	ctx := context.Background()
	for _, r := range rows {
		if _, err := f.st.Pool().Exec(ctx,
			`INSERT INTO food_ingredient_unmatched (raw_norm, example_raw, seen_count) VALUES ($1, $2, $3)
			 ON CONFLICT (raw_norm) DO UPDATE SET example_raw = excluded.example_raw, seen_count = excluded.seen_count`,
			r[0], r[1], r[2]); err != nil {
			t.Fatalf("seed unmatched: %v", err)
		}
	}
}

// resolvedTarget returns the ingredient id an unmatched name points at, or
// empty when it is still unresolved.
func resolvedTarget(t *testing.T, f *resolveFake, rawNorm string) string {
	t.Helper()
	var id *string
	if err := f.st.Pool().QueryRow(context.Background(),
		`SELECT resolved_ingredient_id::text FROM food_ingredient_unmatched WHERE raw_norm = $1`, rawNorm).Scan(&id); err != nil {
		t.Fatalf("resolved target: %v", err)
	}
	if id == nil {
		return ""
	}
	return *id
}

// dayNames reads the daily budget row.
func dayNames(t *testing.T, f *resolveFake) int {
	t.Helper()
	var n *int
	day := time.Now().UTC().Truncate(24 * time.Hour)
	if err := f.st.Pool().QueryRow(context.Background(),
		`SELECT names FROM food_resolve_runs WHERE day = $1`, day).Scan(&n); err != nil {
		return -1
	}
	if n == nil {
		return -1
	}
	return *n
}

func TestResolveMapsAndDrafts(t *testing.T) {
	f := newResolveFake(t)
	ctx := context.Background()
	seedUnmatched(t, f, [3]any{"testzluk", "Тестзлук", 10}, [3]any{"testzkurkuma", "Тестзкуркума", 5})
	id := approvedID(t, f)
	f.body.Store(resolveAnswer(t,
		resolveMapping("testzluk", id),
		map[string]any{"name": "testzkurkuma", "new_ingredient": map[string]any{
			"name": "Тестзкуркума настоящая", "synonyms": []string{"тестзкуркума"}, "aisle": "produce",
		}},
	))

	rep, err := f.resolver().Resolve(ctx, f.client(), 200)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if rep.Sent != 2 || rep.Mapped != 1 || rep.Drafts != 1 {
		t.Fatalf("report = %+v, want sent 2, mapped 1, drafts 1", rep)
	}
	if got := resolvedTarget(t, f, "testzluk"); got != id {
		t.Errorf("testzluk resolves to %q, want %q", got, id)
	}
	draftID := resolvedTarget(t, f, "testzkurkuma")
	if draftID == "" {
		t.Fatal("testzkurkuma is still unresolved")
	}
	var name, status, aisle string
	if err := f.st.Pool().QueryRow(ctx,
		`SELECT name, status, aisle FROM food_ingredients WHERE id = $1`, draftID).Scan(&name, &status, &aisle); err != nil {
		t.Fatalf("draft row: %v", err)
	}
	if name != "Тестзкуркума настоящая" || status != "draft" || aisle != "produce" {
		t.Errorf("draft = %q %q %q", name, status, aisle)
	}
	if n := dayNames(t, f); n != 2 {
		t.Errorf("daily budget = %d, want 2", n)
	}
	if f.hits.Load() != 1 {
		t.Errorf("model calls = %d, want 1", f.hits.Load())
	}
}

func TestResolveInvalidAnswerWritesNothing(t *testing.T) {
	f := newResolveFake(t)
	ctx := context.Background()
	seedUnmatched(t, f, [3]any{"testzluk", "Тестзлук", 10}, [3]any{"testzkurkuma", "Тестзкуркума", 5})
	id := approvedID(t, f)
	// One valid mapping next to one draft with an unknown aisle: the whole
	// answer is discarded.
	f.body.Store(resolveAnswer(t,
		resolveMapping("testzluk", id),
		map[string]any{"name": "testzkurkuma", "new_ingredient": map[string]any{
			"name": "Тестзкуркума настоящая", "aisle": "cellar",
		}},
	))
	if _, err := f.resolver().Resolve(ctx, f.client(), 200); err == nil {
		t.Fatal("resolve accepted an answer with an unknown aisle")
	}
	if got := resolvedTarget(t, f, "testzluk"); got != "" {
		t.Errorf("testzluk resolves to %q: a bad answer must write nothing", got)
	}
	if n := count(t, f.st, `SELECT count(*) FROM food_ingredients WHERE status = 'draft'`); n != 0 {
		t.Errorf("drafts = %d, want 0", n)
	}
	if n := dayNames(t, f); n != -1 {
		t.Errorf("daily budget = %d, want no row", n)
	}
	// A truncated answer is discarded the same way.
	f.body.Store(`{"decisions": [`)
	if _, err := f.resolver().Resolve(ctx, f.client(), 200); err == nil {
		t.Fatal("resolve accepted a truncated answer")
	}
	if n := dayNames(t, f); n != -1 {
		t.Errorf("daily budget = %d, want no row", n)
	}
	if f.hits.Load() != 2 {
		t.Errorf("model calls = %d, want 2", f.hits.Load())
	}
}

func TestResolveDailyBudget(t *testing.T) {
	f := newResolveFake(t)
	ctx := context.Background()
	seedUnmatched(t, f, [3]any{"testzluk", "Тестзлук", 10}, [3]any{"testzkurkuma", "Тестзкуркума", 5})
	id := approvedID(t, f)
	f.body.Store(resolveAnswer(t, resolveMapping("testzluk", id)))
	day := time.Now().UTC().Truncate(24 * time.Hour)
	if _, err := f.st.Pool().Exec(ctx,
		`INSERT INTO food_resolve_runs (day, names) VALUES ($1, 199)`, day); err != nil {
		t.Fatalf("seed budget: %v", err)
	}
	rep, err := f.resolver().Resolve(ctx, f.client(), 200)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if rep.Sent != 1 || rep.Mapped != 1 || rep.BudgetLeft != 0 {
		t.Fatalf("report = %+v, want the last name of the budget", rep)
	}
	if got := resolvedTarget(t, f, "testzluk"); got != id {
		t.Errorf("testzluk resolves to %q, want %q", got, id)
	}
	// The budget is spent: the next pass asks nothing.
	rep, err = f.resolver().Resolve(ctx, f.client(), 200)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if !rep.Budgeted {
		t.Fatalf("report = %+v, want the budgeted flag", rep)
	}
	if got := resolvedTarget(t, f, "testzkurkuma"); got != "" {
		t.Errorf("testzkurkuma resolves to %q: the budget was spent", got)
	}
	if f.hits.Load() != 1 {
		t.Errorf("model calls = %d, want 1: the budgeted pass asks nothing", f.hits.Load())
	}
}

func TestResolveSkipsEmptyAndUnconfigured(t *testing.T) {
	f := newResolveFake(t)
	ctx := context.Background()
	rep, err := f.resolver().Resolve(ctx, f.client(), 200)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if rep.Sent != 0 || f.hits.Load() != 0 {
		t.Fatalf("report = %+v, calls = %d: no unmatched names means no call", rep, f.hits.Load())
	}
	if _, err := f.resolver().Resolve(ctx, agent.NewChat(agent.Config{}), 200); err == nil {
		t.Fatal("resolve accepted an unconfigured client")
	}
	if _, err := f.resolver().Resolve(ctx, f.client(), 0); err == nil {
		t.Fatal("resolve accepted a non-positive limit")
	}
	// A limit above the daily cap is capped, not rejected.
	seedUnmatched(t, f, [3]any{"testzluk", "Тестзлук", 10})
	id := approvedID(t, f)
	f.body.Store(resolveAnswer(t, resolveMapping("testzluk", id)))
	rep, err = f.resolver().Resolve(ctx, f.client(), 10000)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if rep.Sent != 1 {
		t.Fatalf("report = %+v, want one sent name", rep)
	}
}
