package food_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// Integration tests of the dictionary resolver job (F2-10, DESIGN §3
// "Разбор ингредиентов"): the daily pass over the real store with a scripted
// chat endpoint, and the wiring of the job behind FOOD_IMPORT_SYNC=1. Pure
// answer validation lives in importer/llm, pass behaviour in
// importer/resolve_integration_test.go.

// resolveJobFixture seeds one approved ingredient and one unmatched name.
type resolveJobFixture struct {
	*env
	svc        *food.Service
	chat       *fakeChat
	ingredient string
	unmatched  string
}

func newResolveJobFixture(t *testing.T, sync bool) *resolveJobFixture {
	t.Helper()
	e := newEnv(t)
	e.seedReference(t)
	ctx := context.Background()
	var id string
	if err := e.st.Pool().QueryRow(ctx,
		`INSERT INTO food_ingredients (name, synonyms, aisle, status) VALUES ('Лук репчатый', '{лучок}', 'produce', 'approved') RETURNING id::text`).Scan(&id); err != nil {
		t.Fatalf("insert ingredient: %v", err)
	}
	e.exec(t, `INSERT INTO food_ingredient_unmatched (raw_norm, example_raw, seen_count) VALUES ('luktest', 'Луктест', 7)`)
	chat := &fakeChat{}
	svc := food.New(e.st, e.workspaces, food.WithResolver(chat, sync))
	return &resolveJobFixture{env: e, svc: svc, chat: chat, ingredient: id, unmatched: "luktest"}
}

func resolveContent(t *testing.T, decisions ...any) agent.ChatResponse {
	t.Helper()
	out, err := json.Marshal(map[string]any{"decisions": decisions})
	if err != nil {
		t.Fatal(err)
	}
	return agent.ChatResponse{Content: string(out)}
}

// runJob runs the named job until the probe passes, then stops it.
func runJob(t *testing.T, svc *food.Service, name string, probe func() bool) {
	t.Helper()
	var target interface {
		Run(context.Context) error
		Name() string
	}
	for _, j := range food.NewFeature(svc).Jobs() {
		if j.Name() == name {
			target = j
		}
	}
	if target == nil {
		t.Fatalf("job %q is not registered", name)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- target.Run(ctx) }()
	deadline := time.Now().Add(10 * time.Second)
	for !probe() {
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatalf("job %q did not act in time", name)
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("job %q: %v", name, err)
	}
}

func jobNames(svc *food.Service) []string {
	var out []string
	for _, j := range food.NewFeature(svc).Jobs() {
		out = append(out, j.Name())
	}
	return out
}

func TestResolveJobPasses(t *testing.T) {
	f := newResolveJobFixture(t, true)
	f.chat.Configure(resolveContent(t, map[string]any{
		"name": f.unmatched, "ingredient_id": f.ingredient,
	}))
	runJob(t, f.svc, "food.resolve", func() bool { return f.chat.Calls() > 0 })
	var target *string
	if err := f.st.Pool().QueryRow(context.Background(),
		`SELECT resolved_ingredient_id::text FROM food_ingredient_unmatched WHERE raw_norm = $1`, f.unmatched).Scan(&target); err != nil {
		t.Fatalf("resolved mark: %v", err)
	}
	if target == nil || *target != f.ingredient {
		t.Fatalf("resolved = %v, want %q", target, f.ingredient)
	}
}

func TestResolveJobBadAnswerWritesNothing(t *testing.T) {
	f := newResolveJobFixture(t, true)
	f.chat.Configure(resolveContent(t, map[string]any{
		"name": f.unmatched, "new_ingredient": map[string]any{"name": "Луктест", "aisle": "cellar"},
	}))
	runJob(t, f.svc, "food.resolve", func() bool { return f.chat.Calls() > 0 })
	// The pass asked and failed: give the failed write a moment, then check.
	time.Sleep(500 * time.Millisecond)
	var target *string
	if err := f.st.Pool().QueryRow(context.Background(),
		`SELECT resolved_ingredient_id::text FROM food_ingredient_unmatched WHERE raw_norm = $1`, f.unmatched).Scan(&target); err != nil {
		t.Fatalf("resolved mark: %v", err)
	}
	if target != nil {
		t.Fatalf("resolved = %q: a bad answer must write nothing", *target)
	}
}

func TestResolveJobWiring(t *testing.T) {
	f := newResolveJobFixture(t, true)
	f.chat.Configure(resolveContent(t))
	contains := func(names []string, want string) bool {
		for _, n := range names {
			if n == want {
				return true
			}
		}
		return false
	}
	if names := jobNames(f.svc); !contains(names, "food.resolve") {
		t.Fatalf("jobs = %v, want food.resolve when sync is on and the endpoint is configured", names)
	}
	// Without FOOD_IMPORT_SYNC the job is not registered and never asks.
	off := food.New(f.st, f.workspaces, food.WithResolver(f.chat, false))
	if names := jobNames(off); contains(names, "food.resolve") {
		t.Fatalf("jobs = %v, want no food.resolve when sync is off", names)
	}
	// Without a configured endpoint the job is not registered either.
	bare := &fakeChat{}
	unconfigured := food.New(f.st, f.workspaces, food.WithResolver(bare, true))
	if names := jobNames(unconfigured); contains(names, "food.resolve") {
		t.Fatalf("jobs = %v, want no food.resolve without an endpoint", names)
	}
}
