package food_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// fakeHermes is an httptest OpenAI-compatible chat endpoint for the planner
// tests: it records the candidate batches it was sent and answers through a
// per-test closure.
type fakeHermes struct {
	mu       sync.Mutex
	calls    int
	batches  [][]string
	respond  func(call int, slots []map[string]any, cands []map[string]any) (string, int)
	entered  chan struct{}
	release  <-chan struct{}
	authKey  string
	lastTemp *float64
}

type plannerPayload struct {
	Slots      []map[string]any `json:"slots"`
	Candidates []map[string]any `json:"candidates"`
}

func (h *fakeHermes) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.authKey != "" && r.Header.Get("Authorization") != "Bearer "+h.authKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if h.entered != nil {
			select {
			case h.entered <- struct{}{}:
			default:
			}
		}
		if h.release != nil {
			select {
			case <-h.release:
			case <-r.Context().Done():
				return
			}
		}
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
			Temperature *float64 `json:"temperature"`
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &req)
		h.lastTemp = req.Temperature
		var payload plannerPayload
		for _, m := range req.Messages {
			if m.Role == "user" {
				_ = json.Unmarshal([]byte(m.Content), &payload)
			}
		}
		h.mu.Lock()
		h.calls++
		call := h.calls
		ids := make([]string, 0, len(payload.Candidates))
		for _, c := range payload.Candidates {
			if id, ok := c["id"].(string); ok {
				ids = append(ids, id)
			}
		}
		h.batches = append(h.batches, ids)
		h.mu.Unlock()
		content, status := h.respond(call, payload.Slots, payload.Candidates)
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": content}}},
		})
	})
}

func (h *fakeHermes) chat(t testing.TB, timeout time.Duration) *agent.Chat {
	srv := httptest.NewServer(h.handler())
	t.Cleanup(srv.Close)
	return agent.NewChat(agent.Config{BaseURL: srv.URL, APIKey: "test-key", Model: "hermes-agent", Timeout: timeout})
}

func (h *fakeHermes) callCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.calls
}

func (h *fakeHermes) batchIDs(i int) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if i < len(h.batches) {
		return h.batches[i]
	}
	return nil
}

func findID(cands []map[string]any, title string) string {
	for _, c := range cands {
		if c["title"] == title {
			if id, ok := c["id"].(string); ok {
				return id
			}
		}
	}
	return ""
}

func assignmentsJSON(assignments [][3]string, needMore bool) string {
	list := make([]map[string]any, 0, len(assignments))
	for _, a := range assignments {
		list = append(list, map[string]any{"day": a[0], "slot": a[1], "recipe_id": a[2]})
	}
	out := map[string]any{"assignments": list, "need_more": needMore}
	if needMore {
		out["reason"] = "too homogeneous"
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// withPlanner rebuilds the fixture service with a planner client and enables
// the «ИИ-планировщик» pref.
func (f *genFixture) withPlanner(t testing.TB, chat *agent.Chat) {
	t.Helper()
	if _, err := f.svc.UpdatePrefs(context.Background(), f.owner, f.space, food.PrefsPatch{AgentPlanner: ptr(true)}); err != nil {
		t.Fatalf("enable agent planner: %v", err)
	}
	f.svc = food.New(f.st, f.workspaces, food.WithNotifier(f.notify), food.WithClock(func() time.Time { return f.now }), food.WithPlanner(chat))
}

func TestAgentPlannerAssignsAndDropsInvalid(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.baseWeek(t)
	f.recipe(t, "dough", genRecipeOpts{Title: "Тесто для пельменей", Dish: "main", Protein: "beef", Rating: 4.9, Views: 10, Equip: []string{"stove"},
		Lines: []genLine{{Ing: "говядина", Raw: "говядина 200 г"}}, Key: "тесто:x9"})
	// Spare mains: the base pool holds only four lunch/dinner-capable dishes
	// for ten slots, so depending on the seed jitter (random recipe ids) the
	// deterministic fill could starve a late dinner slot entirely.
	for i, spare := range []string{"Запеканка запасная", "Гуляш запасной", "Жаркое запасное", "Рагу запасное"} {
		protein := []string{"pork", "beef", "chicken", "legume"}[i]
		ing := []string{"свинина", "говядина", "курица", "чечевица"}[i]
		dish := "main"
		if i == 3 {
			dish = "stew"
		}
		f.recipe(t, fmt.Sprintf("spare-%d", i+1), genRecipeOpts{Title: spare, Dish: dish, Protein: protein, Rating: 3.9, Views: 10, Equip: []string{"stove"},
			Lines: []genLine{{Ing: ing, Raw: ing + " 200 г"}}})
	}
	hermes := &fakeHermes{authKey: "test-key", respond: func(call int, slots []map[string]any, cands []map[string]any) (string, int) {
		return assignmentsJSON([][3]string{
			{"2026-12-14", "lunch", f.recipes["soup-chicken"]},              // valid, pinned
			{"2026-12-15", "lunch", "00000000-0000-4000-8000-000000000099"}, // invented id: dropped
			{"2026-12-16", "dinner", f.recipes["soup-beef"]},                // soup does not fit dinner: dropped
			{"2026-12-17", "dinner", f.recipes["dough"]},                    // dough component: dropped
		}, false), http.StatusOK
	}}
	f.withPlanner(t, hermes.chat(t, 5*time.Second))
	g, err := f.svc.GeneratePlan(context.Background(), f.owner, f.space, food.GenerateInput{Week: f.week(), Mode: food.GenerateEmpty, Seed: seed64(7)})
	if err != nil {
		t.Fatalf("GeneratePlan: %v", err)
	}
	if !g.AgentUsed || g.AgentRounds < 1 {
		t.Fatalf("agent_used=%v rounds=%d, want used with at least one round", g.AgentUsed, g.AgentRounds)
	}
	if hermes.lastTemp == nil || *hermes.lastTemp != 0.2 {
		t.Fatalf("temperature = %v, want 0.2", hermes.lastTemp)
	}
	mon := f.entryAt(t, "2026-12-14", "lunch")
	if mon == nil || mon.RecipeID == nil || *mon.RecipeID != f.recipes["soup-chicken"] {
		t.Fatalf("Monday lunch = %+v, want the agent-pinned soup-chicken", mon)
	}
	for _, slot := range []struct{ day, meal, notID string }{
		{"2026-12-15", "lunch", "00000000-0000-4000-8000-000000000099"},
		{"2026-12-16", "dinner", f.recipes["soup-beef"]},
		{"2026-12-17", "dinner", f.recipes["dough"]},
	} {
		e := f.entryAt(t, slot.day, slot.meal)
		if e == nil || e.RecipeID == nil || *e.RecipeID == slot.notID {
			t.Errorf("%s %s = %+v, want a deterministic fill", slot.day, slot.meal, e)
		}
	}
}

func TestAgentPlannerNeedMoreRoundTwo(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.ingredient(t, "говядина", "meat_fish", nil, "beef", false)
	// Batch 1 holds the top 140 mains (agentBatchMain): recipes past that
	// carry far lower ratings so jitter cannot lift them into batch 1.
	for i := 1; i <= 200; i++ {
		rating := 5.0
		if i > 140 {
			rating = float64(200-i) / 20 // 2.95 .. 0.0: far below the top batch
		}
		key := fmt.Sprintf("main-%03d", i)
		f.recipe(t, key, genRecipeOpts{
			Title: fmt.Sprintf("Горячее %03d", i), Dish: "main", Protein: "beef",
			Rating: rating, Views: int64(1000 - i), Equip: []string{"stove"},
			Lines: []genLine{{Ing: "говядина", Raw: "говядина 300 г"}}, Key: fmt.Sprintf("горячее %d:x%d", i, i),
		})
	}
	f.meals(t, []string{"dinner"}, []string{"dinner"})
	var lowID string
	hermes := &fakeHermes{authKey: "test-key", respond: func(call int, slots []map[string]any, cands []map[string]any) (string, int) {
		if call == 1 {
			return `{"need_more":true,"reason":"too homogeneous"}`, http.StatusOK
		}
		lowID = findID(cands, "Горячее 200")
		return assignmentsJSON([][3]string{{"2026-12-14", "dinner", lowID}}, false), http.StatusOK
	}}
	f.withPlanner(t, hermes.chat(t, 10*time.Second))
	g := f.generate(t, food.GenerateEmpty, seed64(7))
	if !g.AgentUsed || g.AgentRounds != 2 {
		t.Fatalf("agent_used=%v rounds=%d, want used with 2 rounds", g.AgentUsed, g.AgentRounds)
	}
	if lowID == "" || lowID != f.recipes["main-200"] {
		t.Fatalf("round-2 target = %q, want the low-ranked recipe", lowID)
	}
	for _, id := range hermes.batchIDs(0) {
		if id == f.recipes["main-200"] {
			t.Fatal("the low-ranked candidate leaked into batch 1")
		}
	}
	mon := f.entryAt(t, "2026-12-14", "dinner")
	if mon == nil || mon.RecipeID == nil || *mon.RecipeID != f.recipes["main-200"] {
		t.Fatalf("Monday dinner = %+v, want agent-pinned Горячее 200", mon)
	}
}

func TestAgentPlannerFallback(t *testing.T) {
	cases := []struct {
		name    string
		respond func(call int, slots []map[string]any, cands []map[string]any) (string, int)
		timeout time.Duration
		release chan struct{}
	}{
		{name: "http 500", respond: func(int, []map[string]any, []map[string]any) (string, int) {
			return "", http.StatusInternalServerError
		}, timeout: 5 * time.Second},
		{name: "garbage json", respond: func(int, []map[string]any, []map[string]any) (string, int) {
			return "это вообще не json", http.StatusOK
		}, timeout: 5 * time.Second},
		{name: "fenced json still parses", respond: func(int, []map[string]any, []map[string]any) (string, int) {
			return "```json\n{\"assignments\":[],\"need_more\":false}\n```", http.StatusOK
		}, timeout: 5 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
			f.baseWeek(t)
			hermes := &fakeHermes{authKey: "test-key", respond: tc.respond}
			f.withPlanner(t, hermes.chat(t, tc.timeout))
			g := f.generate(t, food.GenerateEmpty, seed64(7))
			if len(g.Entries) == 0 {
				t.Fatal("deterministic fallback generated nothing")
			}
			if tc.name != "fenced json still parses" && g.AgentUsed {
				t.Fatalf("agent_used = true on %s, want deterministic fallback", tc.name)
			}
		})
	}
	// Timeout: the endpoint never answers within the planner timeout.
	t.Run("timeout", func(t *testing.T) {
		f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
		f.baseWeek(t)
		release := make(chan struct{})
		defer close(release)
		hermes := &fakeHermes{authKey: "test-key", release: release, respond: func(int, []map[string]any, []map[string]any) (string, int) {
			return `{"assignments":[],"need_more":false}`, http.StatusOK
		}}
		f.withPlanner(t, hermes.chat(t, 100*time.Millisecond))
		g := f.generate(t, food.GenerateEmpty, seed64(7))
		if len(g.Entries) == 0 || g.AgentUsed {
			t.Fatalf("timeout fallback = entries %d used %v, want a deterministic week unused", len(g.Entries), g.AgentUsed)
		}
	})
}

func TestGenerationJobLifecycle(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.baseWeek(t)
	ctx := context.Background()
	job, created, err := f.svc.StartGenerationJob(ctx, f.owner, f.space, food.GenerateInput{Week: f.week(), Mode: food.GenerateEmpty, Seed: seed64(7)})
	if err != nil || !created || job.Status != "running" {
		t.Fatalf("StartGenerationJob = %+v created=%v err=%v", job, created, err)
	}
	var samples []float64
	deadline := time.Now().Add(15 * time.Second)
	for {
		cur, err := f.svc.GenerationJobByID(ctx, f.owner, f.space, job.ID)
		if err != nil {
			t.Fatalf("poll job: %v", err)
		}
		samples = append(samples, cur.Progress)
		if cur.Status == "done" {
			if cur.Progress != 1 {
				t.Fatalf("done job progress = %v, want 1", cur.Progress)
			}
			break
		}
		if cur.Status == "error" {
			t.Fatalf("job errored: %v", cur.Error)
		}
		if time.Now().After(deadline) {
			t.Fatalf("job never finished, samples %v", samples)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for i := 1; i < len(samples); i++ {
		if samples[i] < samples[i-1] {
			t.Fatalf("progress not monotonic: %v", samples)
		}
	}
	if len(f.entryAt(t, "2026-12-14", "lunch").Title) == 0 {
		t.Fatal("job wrote no plan")
	}
	// Current job resumes the finished run for the week.
	cur, err := f.svc.CurrentGenerationJob(ctx, f.owner, f.space, f.week())
	if err != nil || cur.ID != job.ID || cur.Status != "done" {
		t.Fatalf("CurrentGenerationJob = %+v err=%v", cur, err)
	}
	// A foreign workspace/user sees nothing.
	stranger := f.user(t, "job-stranger-"+uniq(t))
	if _, err := f.svc.GenerationJobByID(ctx, stranger, f.space, job.ID); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("foreign job read err = %v, want ErrNotFound", err)
	}
}

func TestGenerationJobConcurrentPostReturnsRunning(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.baseWeek(t)
	release := make(chan struct{})
	hermes := &fakeHermes{
		authKey: "test-key", entered: make(chan struct{}, 1), release: release,
		respond: func(int, []map[string]any, []map[string]any) (string, int) {
			return `{"assignments":[],"need_more":false}`, http.StatusOK
		},
	}
	f.withPlanner(t, hermes.chat(t, 30*time.Second))
	released := sync.Once{}
	doRelease := func() { released.Do(func() { close(release) }) }
	defer doRelease()
	t.Cleanup(doRelease)
	ctx := context.Background()
	in := food.GenerateInput{Week: f.week(), Mode: food.GenerateEmpty, Seed: seed64(7)}
	job1, created1, err := f.svc.StartGenerationJob(ctx, f.owner, f.space, in)
	if err != nil || !created1 {
		t.Fatalf("first start = %+v created=%v err=%v", job1, created1, err)
	}
	select {
	case <-hermes.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("planner was never called")
	}
	job2, created2, err := f.svc.StartGenerationJob(ctx, f.owner, f.space, in)
	if err != nil {
		t.Fatalf("second start: %v", err)
	}
	if created2 || job2.ID != job1.ID {
		t.Fatalf("second start = %+v created=%v, want the running job %s", job2, created2, job1.ID)
	}
	doRelease()
	deadline := time.Now().Add(15 * time.Second)
	for {
		cur, err := f.svc.GenerationJobByID(ctx, f.owner, f.space, job1.ID)
		if err != nil {
			t.Fatalf("poll: %v", err)
		}
		if cur.Status == "done" {
			if !cur.AgentUsed {
				t.Fatalf("done job agent_used = false, want true (valid empty round)")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job stuck at %+v", cur)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestGenerationJobStaleMarkedError(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.ingredient(t, "говядина", "meat_fish", nil, "beef", false)
	ctx := context.Background()
	var jobID string
	err := f.st.Pool().QueryRow(ctx, `
		INSERT INTO food_generation_jobs (workspace_id, user_id, week, mode, status, stage, progress, updated_at)
		VALUES ($1::uuid, $2::uuid, $3::date, 'empty', 'running', 'ИИ подбирает неделю…', 0.5, now() - interval '11 minutes')
		RETURNING id::text`, f.space, f.owner, f.week()).Scan(&jobID)
	if err != nil {
		t.Fatalf("insert stale job: %v", err)
	}
	job, err := f.svc.GenerationJobByID(ctx, f.owner, f.space, jobID)
	if err != nil {
		t.Fatalf("read stale job: %v", err)
	}
	if job.Status != "error" || job.Error == nil || *job.Error == "" {
		t.Fatalf("stale job = %+v, want error with text", job)
	}
}

func TestAgentPlannerPrefAndConfigured(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	ctx := context.Background()
	prefs, err := f.svc.Prefs(ctx, f.owner, f.space)
	if err != nil {
		t.Fatalf("Prefs: %v", err)
	}
	if prefs.AgentPlanner || prefs.AgentConfigured {
		t.Fatalf("defaults = planner %v configured %v, want false/false", prefs.AgentPlanner, prefs.AgentConfigured)
	}
	hermes := &fakeHermes{authKey: "test-key", respond: func(int, []map[string]any, []map[string]any) (string, int) {
		return `{"assignments":[],"need_more":false}`, http.StatusOK
	}}
	f.svc = food.New(f.st, f.workspaces, food.WithNotifier(f.notify), food.WithClock(func() time.Time { return f.now }), food.WithPlanner(hermes.chat(t, time.Second)))
	prefs, err = f.svc.Prefs(ctx, f.owner, f.space)
	if err != nil || !prefs.AgentConfigured || prefs.AgentPlanner {
		t.Fatalf("with planner = %+v err=%v, want configured true, planner still false", prefs, err)
	}
	if _, err := f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{AgentPlanner: ptr(true)}); err != nil {
		t.Fatalf("patch planner: %v", err)
	}
	prefs, err = f.svc.Prefs(ctx, f.owner, f.space)
	if err != nil || !prefs.AgentPlanner {
		t.Fatalf("after patch = %+v err=%v, want planner true", prefs, err)
	}
	// Untouched by a later unrelated patch.
	if _, err := f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{WeekdayMaxMin: ptr(30)}); err != nil {
		t.Fatalf("patch minutes: %v", err)
	}
	prefs, _ = f.svc.Prefs(ctx, f.owner, f.space)
	if !prefs.AgentPlanner {
		t.Fatal("unrelated patch reset agent_planner")
	}
	var stored bool
	if err := f.st.Pool().QueryRow(ctx, `SELECT agent_planner FROM food_prefs WHERE workspace_id = $1::uuid`, f.space).Scan(&stored); err != nil || !stored {
		t.Fatalf("stored agent_planner = %v err=%v", stored, err)
	}
	if _, err := f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{PlannerInstructions: ptr("  мясо можно \n")}); err != nil {
		t.Fatalf("patch instructions: %v", err)
	}
	if prefs, _ = f.svc.Prefs(ctx, f.owner, f.space); prefs.PlannerInstructions != "мясо можно" {
		t.Fatalf("instructions = %q", prefs.PlannerInstructions)
	}
	if _, err := f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{PlannerInstructions: ptr(strings.Repeat("я", 2001))}); err == nil {
		t.Fatal("too long instructions accepted")
	}
	if hermes.callCount() != 0 {
		t.Fatalf("planner called %d times during prefs, want 0", hermes.callCount())
	}
}
