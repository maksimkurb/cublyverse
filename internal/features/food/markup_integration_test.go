package food_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Integration tests of the step markup (F2-7, DESIGN §3 "Разметка шагов"):
// the background markup on PUT /plan, the daily limit, the reset on edit and
// the card exposure. Pure validation lives in markup_test.go.

// markupFixture is a space with one recipe of two lines and two steps and a
// fake LLM endpoint answering chat completions.
type markupFixture struct {
	*env
	owner   string
	space   string
	recipe  string
	srv     *httptest.Server
	hits    *atomic.Int64
	body    *atomic.Value // func() string or string
	delay   *atomic.Int64 // artificial answer latency, milliseconds
	timeout time.Duration
	// bodyFn, when set, produces the answer content (used by the retry
	// tests, whose answer differs per call).
	bodyFn atomic.Value // func() string
	// drop, when set, closes the connection without answering (transport
	// error); reqs records every request body for the retry assertions.
	drop  atomic.Bool
	reqMu sync.Mutex
	reqs  []string
}

func newMarkupFixture(t *testing.T) *markupFixture {
	t.Helper()
	e := newEnv(t)
	e.seedReference(t)
	ctx := context.Background()
	e.exec(t, `INSERT INTO food_cuisines (code, name, familiar) VALUES
		('russian', 'Русская', true), ('kazakh', 'Казахская', true), ('uzbek', 'Узбекская', true),
		('ukrainian', 'Украинская', false), ('belarusian', 'Белорусская', false),
		('georgian', 'Грузинская', false), ('caucasian', 'Кавказская', false),
		('european', 'Европейская', true), ('italian', 'Итальянская', false),
		('asian', 'Азиатская', false), ('other', 'Другая', false)
		ON CONFLICT (code) DO NOTHING`)
	e.exec(t, `INSERT INTO food_equipment (code, name, sort) VALUES
		('stove', 'Плита', 1), ('oven', 'Духовка', 2), ('blender', 'Блендер', 3),
		('mixer', 'Миксер', 4)`)
	owner := e.user(t, "owner-markup")
	space, err := e.workspaces.Create(ctx, owner, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	var recipe string
	err = e.st.Pool().QueryRow(ctx,
		`INSERT INTO food_recipes (workspace_id, source, source_id, title, servings) VALUES ($1, 'manual', 'm1', 'Каша', 2) RETURNING id::text`,
		space.ID).Scan(&recipe)
	if err != nil {
		t.Fatalf("insert recipe: %v", err)
	}
	e.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, raw, qty, unit, grams) VALUES ($1::uuid, 0, 'крупа 200 г', 200, 'g', 200)`, recipe)
	e.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, raw, qty, unit, grams) VALUES ($1::uuid, 1, 'молоко 500 мл', 500, 'ml', 500)`, recipe)
	e.exec(t, `INSERT INTO food_recipe_steps (recipe_id, pos, text) VALUES ($1::uuid, 0, 'Всыпьте 200 г крупы.')`, recipe)
	e.exec(t, `INSERT INTO food_recipe_steps (recipe_id, pos, text) VALUES ($1::uuid, 1, 'Влейте 500 мл молока и варите 15 минут.')`, recipe)
	f := &markupFixture{env: e, owner: owner, space: space.ID, recipe: recipe,
		hits: &atomic.Int64{}, body: &atomic.Value{}, delay: &atomic.Int64{}, timeout: 5 * time.Second}
	f.body.Store("")
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		bodyBytes, _ := io.ReadAll(r.Body)
		f.reqMu.Lock()
		f.reqs = append(f.reqs, string(bodyBytes))
		f.reqMu.Unlock()
		if f.drop.Load() {
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Error("response writer cannot hijack")
				return
			}
			conn, _, err := hj.Hijack()
			if err != nil {
				t.Errorf("hijack: %v", err)
				return
			}
			_ = conn.Close()
			return
		}
		if ms := f.delay.Load(); ms > 0 {
			time.Sleep(time.Duration(ms) * time.Millisecond)
		}
		var content string
		if fn, ok := f.bodyFn.Load().(func() string); ok && fn != nil {
			content = fn()
		} else if fn, ok := f.body.Load().(func() string); ok {
			content = fn()
		} else {
			content = f.body.Load().(string)
		}
		// The chat client speaks the OpenAI envelope; the markup is the
		// content of the first choice.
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

// markupService builds the service with the fake LLM and the given clock and
// daily limit.
func (f *markupFixture) markupService(t *testing.T, now time.Time, limit int) *food.Service {
	t.Helper()
	chat := agent.NewChat(agent.Config{BaseURL: f.srv.URL, Model: "m", Timeout: f.timeout})
	return food.New(f.st, f.workspaces,
		food.WithNotifier(&recNotifier{}),
		food.WithClock(func() time.Time { return now }),
		food.WithMarkupEnricher(chat, limit))
}

// cannedMarkup is the valid answer for the fixture steps: bracketed badges
// whose quantities match the ingredient lines.
func cannedMarkup() string {
	answer := map[string]any{"steps": []any{
		map[string]any{
			"pos": 0, "text_annotated": "Всыпьте [200 г] крупы.",
			"refs": []any{
				map[string]any{"ingredient_pos": 0, "share": 1.0, "span": []int{8, 15}},
			},
			"timers": []any{},
		},
		map[string]any{
			"pos": 1, "text_annotated": "Влейте [500 мл] молока и варите 15 минут.",
			"refs": []any{
				map[string]any{"ingredient_pos": 1, "share": 1.0, "span": []int{7, 15}},
			},
			"timers": []any{
				map[string]any{"seconds": 900, "span": []int{32, 40}},
			},
		},
	}}
	out, err := json.Marshal(answer)
	if err != nil {
		panic(err)
	}
	return string(out)
}

// requests returns the recorded request bodies, in order.
func (f *markupFixture) requests() []string {
	f.reqMu.Lock()
	defer f.reqMu.Unlock()
	return append([]string{}, f.reqs...)
}

// waitAnnotated polls the markup stamp until it is set or the timeout ends.
func (f *markupFixture) waitAnnotated(t *testing.T, recipe string, want bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var valid bool
		err := f.st.Pool().QueryRow(context.Background(),
			`SELECT steps_annotated_at IS NOT NULL FROM food_recipes WHERE id = $1`, recipe).Scan(&valid)
		if err != nil {
			t.Fatalf("read stamp: %v", err)
		}
		if valid == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("steps_annotated_at = %v, want %v", valid, want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (f *markupFixture) stepAnnotated(t *testing.T, recipe string, pos int32) *string {
	t.Helper()
	var out *string
	if err := f.st.Pool().QueryRow(context.Background(),
		`SELECT text_annotated FROM food_recipe_steps WHERE recipe_id = $1 AND pos = $2`, recipe, pos).Scan(&out); err != nil {
		t.Fatalf("read step: %v", err)
	}
	return out
}

func markupDay(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 12, 0, 0, 0, time.UTC)
}

// markupToday pins the service clock to the real current day (noon UTC): the
// daily counter compares the service day window against the database now(),
// so a fixed past date would never match it. day+1 is a second service on
// the same store for the deferral test.
func markupToday(t *testing.T) time.Time {
	t.Helper()
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)
}

func TestMarkupOnPlanPlacement(t *testing.T) {
	f := newMarkupFixture(t)
	ctx := context.Background()
	f.body.Store(cannedMarkup())
	svc := f.markupService(t, markupDay(2026, 12, 14), 500)
	if _, err := svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "lunch", f.recipe, nil, nil, false, nil); err != nil {
		t.Fatalf("SetPlanSlot: %v", err)
	}
	f.waitAnnotated(t, f.recipe, true)
	if got := f.hits.Load(); got != 1 {
		t.Fatalf("llm hits = %d, want 1", got)
	}
	card, err := svc.RecipeCard(ctx, f.owner, f.space, f.recipe, nil)
	if err != nil {
		t.Fatalf("RecipeCard: %v", err)
	}
	if len(card.Steps) != 2 || card.Steps[0].Annotated == nil || *card.Steps[0].Annotated != "Всыпьте [200 г] крупы." {
		t.Fatalf("steps = %+v", card.Steps)
	}
	if len(card.Steps[0].Refs) != 1 || card.Steps[0].Refs[0].IngredientPos != 0 || card.Steps[0].Refs[0].Share != 1 {
		t.Fatalf("refs = %+v", card.Steps[0].Refs)
	}
	if len(card.Steps[1].Timers) != 1 || card.Steps[1].Timers[0].Seconds != 900 {
		t.Fatalf("timers = %+v", card.Steps[1].Timers)
	}
	// A repeat placement of the same recipe does not call the LLM again.
	entry, err := svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "lunch", f.recipe, nil, pint(1), false, nil)
	_ = entry
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	if got := f.hits.Load(); got != 1 {
		t.Fatalf("llm hits = %d, want 1", got)
	}
}

func TestMarkupInvalidAnswerDropped(t *testing.T) {
	for _, body := range []string{
		`{"steps": [`,
		`{"steps":[{"pos":0,"text_annotated":"ok","refs":[],"timers":[]}]}`,
		`{"steps":[{"pos":0,"text_annotated":"Всыпьте 200 г крупы (всю).","refs":[{"ingredient_pos":99,"share":1,"span":[0,5]}],"timers":[]},{"pos":1,"text_annotated":"Влейте 500 мл молока (все) и варите 15 минут (таймер).","refs":[],"timers":[]}]}`,
	} {
		f := newMarkupFixture(t)
		ctx := context.Background()
		f.body.Store(body)
		svc := f.markupService(t, markupDay(2026, 12, 14), 500)
		if _, err := svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "lunch", f.recipe, nil, nil, false, nil); err != nil {
			t.Fatalf("SetPlanSlot: %v", err)
		}
		f.waitAnnotated(t, f.recipe, false)
		time.Sleep(300 * time.Millisecond)
		if got := f.stepAnnotated(t, f.recipe, 0); got != nil {
			t.Fatalf("step markup = %q, want none", *got)
		}
		// An invalid answer never breaks the recipe: the card shows the
		// plain steps.
		card, err := svc.RecipeCard(ctx, f.owner, f.space, f.recipe, nil)
		if err != nil {
			t.Fatalf("RecipeCard: %v", err)
		}
		if len(card.Steps) != 2 || card.Steps[0].Annotated != nil || card.Steps[0].Text != "Всыпьте 200 г крупы." {
			t.Fatalf("steps = %+v", card.Steps)
		}
	}
}

func TestMarkupLimitDefersToTomorrow(t *testing.T) {
	f := newMarkupFixture(t)
	ctx := context.Background()
	f.body.Store(cannedMarkup())
	// A second recipe with the same steps, so the canned answer fits both.
	var second string
	err := f.st.Pool().QueryRow(ctx,
		`INSERT INTO food_recipes (workspace_id, source, source_id, title, servings) VALUES ($1, 'manual', 'm2', 'Каша вторая', 2) RETURNING id::text`,
		f.space).Scan(&second)
	if err != nil {
		t.Fatalf("insert recipe: %v", err)
	}
	f.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, raw, qty, unit, grams) VALUES ($1::uuid, 0, 'крупа 200 г', 200, 'g', 200)`, second)
	f.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, raw, qty, unit, grams) VALUES ($1::uuid, 1, 'молоко 500 мл', 500, 'ml', 500)`, second)
	f.exec(t, `INSERT INTO food_recipe_steps (recipe_id, pos, text) VALUES ($1::uuid, 0, 'Всыпьте 200 г крупы.')`, second)
	f.exec(t, `INSERT INTO food_recipe_steps (recipe_id, pos, text) VALUES ($1::uuid, 1, 'Влейте 500 мл молока и варите 15 минут.')`, second)

	day1 := f.markupService(t, markupToday(t), 1)
	if _, err := day1.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "lunch", f.recipe, nil, nil, false, nil); err != nil {
		t.Fatalf("put first: %v", err)
	}
	f.waitAnnotated(t, f.recipe, true)
	if _, err := day1.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", second, nil, nil, false, nil); err != nil {
		t.Fatalf("put second: %v", err)
	}
	// The limit is out: the second recipe waits for the next trigger.
	time.Sleep(500 * time.Millisecond)
	f.waitAnnotated(t, second, false)
	if got := f.hits.Load(); got != 1 {
		t.Fatalf("llm hits = %d, want 1", got)
	}
	// Tomorrow the counter starts over: replacing the slot retries.
	day2 := f.markupService(t, markupToday(t).Add(24*time.Hour), 1)
	entry, err := day2.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", second, nil, pint(1), false, nil)
	_ = entry
	if err != nil {
		t.Fatalf("replace second: %v", err)
	}
	f.waitAnnotated(t, second, true)
	if got := f.hits.Load(); got != 2 {
		t.Fatalf("llm hits = %d, want 2", got)
	}
}

func TestMarkupNotOnOpen(t *testing.T) {
	f := newMarkupFixture(t)
	ctx := context.Background()
	svc := f.markupService(t, markupDay(2026, 12, 14), 500)
	for range 3 {
		if _, err := svc.RecipeCard(ctx, f.owner, f.space, f.recipe, nil); err != nil {
			t.Fatalf("RecipeCard: %v", err)
		}
		if _, err := svc.WeekPlan(ctx, f.owner, f.space, ""); err != nil {
			t.Fatalf("WeekPlan: %v", err)
		}
	}
	if got := f.hits.Load(); got != 0 {
		t.Fatalf("llm hits = %d, want 0: opening a recipe must never call the LLM", got)
	}
}

func TestMarkupSingleFlight(t *testing.T) {
	f := newMarkupFixture(t)
	ctx := context.Background()
	f.body.Store(cannedMarkup())
	f.delay.Store(500)
	svc := f.markupService(t, markupDay(2026, 12, 14), 500)
	slots := []string{"breakfast", "lunch", "dinner", "snack"}
	done := make(chan error, len(slots))
	for _, slot := range slots {
		go func(slot string) {
			_, err := svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", slot, f.recipe, nil, nil, false, nil)
			done <- err
		}(slot)
	}
	for range slots {
		if err := <-done; err != nil {
			t.Fatalf("SetPlanSlot: %v", err)
		}
	}
	f.waitAnnotated(t, f.recipe, true)
	time.Sleep(600 * time.Millisecond)
	if got := f.hits.Load(); got != 1 {
		t.Fatalf("llm hits = %d, want 1: one markup per recipe at a time", got)
	}
}

func TestMarkupResetOnOwnRecipeEdit(t *testing.T) {
	f := newMarkupFixture(t)
	ctx := context.Background()
	recipe, err := food.New(f.st, f.workspaces).CreateOwnRecipe(ctx, f.owner, f.space, food.OwnRecipeInput{
		Title: "Каша своя", Servings: pint(2),
		Ingredients: []string{"крупа 200 г", "молоко 500 мл"},
		Steps:       []string{"Всыпьте 200 г крупы.", "Влейте 500 мл молока и варите 15 минут."},
	})
	if err != nil {
		t.Fatalf("CreateOwnRecipe: %v", err)
	}
	rid := recipe.ID
	f.body.Store(cannedMarkup())
	svc := f.markupService(t, markupDay(2026, 12, 14), 500)
	if _, err := svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "lunch", rid, nil, nil, false, nil); err != nil {
		t.Fatalf("SetPlanSlot: %v", err)
	}
	f.waitAnnotated(t, rid, true)
	title := "Каша своя исправленная"
	if _, err := svc.UpdateOwnRecipe(ctx, f.owner, f.space, rid, food.OwnRecipePatch{Title: &title}); err != nil {
		t.Fatalf("UpdateOwnRecipe: %v", err)
	}
	f.waitAnnotated(t, rid, false)
	if got := f.stepAnnotated(t, rid, 0); got != nil {
		t.Fatalf("step markup = %q, want none after the edit", *got)
	}
	card, err := svc.RecipeCard(ctx, f.owner, f.space, rid, nil)
	if err != nil {
		t.Fatalf("RecipeCard: %v", err)
	}
	if card.Steps[0].Annotated != nil {
		t.Fatalf("annotated = %q, want none after the edit", *card.Steps[0].Annotated)
	}
}

// invalidLostNumber is an answer that fails validation (the step numbers
// are dropped), used by the retry tests.
const invalidLostNumber = `{"steps":[{"pos":0,"text_annotated":"Всыпьте крупы.","refs":[],"timers":[]},{"pos":1,"text_annotated":"Влейте молока и варите минут.","refs":[],"timers":[]}]}`

func TestMarkupRetryRecovers(t *testing.T) {
	f := newMarkupFixture(t)
	ctx := context.Background()
	f.bodyFn.Store(func() string {
		if f.hits.Load() <= 1 {
			return invalidLostNumber
		}
		return cannedMarkup()
	})
	svc := f.markupService(t, markupDay(2026, 12, 14), 500)
	if _, err := svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "lunch", f.recipe, nil, nil, false, nil); err != nil {
		t.Fatalf("SetPlanSlot: %v", err)
	}
	f.waitAnnotated(t, f.recipe, true)
	if got := f.hits.Load(); got != 2 {
		t.Fatalf("llm hits = %d, want 2 (one retry)", got)
	}
	reqs := f.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	// The retry resends the prompt with the rejection reason.
	if !strings.Contains(reqs[1], "Previous answer rejected") || !strings.Contains(reqs[1], "lost number") {
		t.Fatalf("second request misses the rejection reason:\n%s", reqs[1])
	}
	if got := f.stepAnnotated(t, f.recipe, 0); got == nil || *got != "Всыпьте [200 г] крупы." {
		t.Fatalf("stored annotated = %v, want the valid retry answer", got)
	}
}

func TestMarkupRetryDropsAfterSecondInvalid(t *testing.T) {
	f := newMarkupFixture(t)
	ctx := context.Background()
	f.body.Store(invalidLostNumber)
	svc := f.markupService(t, markupDay(2026, 12, 14), 500)
	if _, err := svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "lunch", f.recipe, nil, nil, false, nil); err != nil {
		t.Fatalf("SetPlanSlot: %v", err)
	}
	f.waitAnnotated(t, f.recipe, false)
	time.Sleep(500 * time.Millisecond)
	if got := f.hits.Load(); got != 2 {
		t.Fatalf("llm hits = %d, want 2 (initial + one retry)", got)
	}
	if got := f.stepAnnotated(t, f.recipe, 0); got != nil {
		t.Fatalf("step markup = %q, want none after two invalid answers", *got)
	}
}

func TestMarkupTransportErrorNoRetry(t *testing.T) {
	f := newMarkupFixture(t)
	ctx := context.Background()
	f.drop.Store(true)
	svc := f.markupService(t, markupDay(2026, 12, 14), 500)
	if _, err := svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "lunch", f.recipe, nil, nil, false, nil); err != nil {
		t.Fatalf("SetPlanSlot: %v", err)
	}
	time.Sleep(700 * time.Millisecond)
	if got := f.hits.Load(); got != 1 {
		t.Fatalf("llm hits = %d, want 1 (transport errors are not retried)", got)
	}
	if got := f.stepAnnotated(t, f.recipe, 0); got != nil {
		t.Fatalf("step markup = %q, want none", *got)
	}
}

// A dish placed by an applied proposal gets its markup too, not only one
// placed by hand (DESIGN §3: any placement in the plan).
func TestMarkupOnProposalApply(t *testing.T) {
	f := newMarkupFixture(t)
	ctx := context.Background()
	f.body.Store(cannedMarkup())
	svc := f.markupService(t, markupDay(2026, 12, 14), 500)
	p, err := svc.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Explanation: "каша на обед",
		Ops: []food.ProposalOp{{Op: food.OpPlanSet, Day: pStr("2026-12-14"), Slot: pStr("lunch"), RecipeID: pStr(f.recipe)}},
	})
	if err != nil {
		t.Fatalf("CreateProposal: %v", err)
	}
	if _, err := svc.ApplyProposal(ctx, f.owner, f.space, p.ID, nil); err != nil {
		t.Fatalf("ApplyProposal: %v", err)
	}
	f.waitAnnotated(t, f.recipe, true)
}
