package food_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// genFixture is a space with a controlled catalogue for the planner: every
// recipe is inserted by the test with its features, so the pool, the scoring
// and the writes are all deterministic.
type genFixture struct {
	*env
	svc     *food.Service
	notify  *recNotifier
	now     time.Time
	recipes map[string]string
	ings    map[string]string
	owner   string
	anna    string
	space   string
}

func newGenFixture(t testing.TB, now time.Time) *genFixture {
	t.Helper()
	e := newEnv(t)
	e.seedReference(t)
	e.exec(t, `INSERT INTO food_aisles (code, name, sort) VALUES ('meat_fish', 'Мясо', 3), ('grocery', 'Бакалея', 4) ON CONFLICT (code) DO NOTHING`)
	e.exec(t, `INSERT INTO food_cuisines (code, name, familiar) VALUES ('italian', 'Итальянская', false) ON CONFLICT (code) DO NOTHING`)
	f := &genFixture{env: e, now: now, recipes: map[string]string{}, ings: map[string]string{}, notify: &recNotifier{}}
	f.svc = food.New(e.st, e.workspaces, food.WithNotifier(f.notify), food.WithClock(func() time.Time { return now }))
	ctx := context.Background()
	f.owner = f.user(t, "gen-owner-"+uniq(t))
	space, err := f.workspaces.Create(ctx, f.owner, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	f.space = space.ID
	f.anna = f.user(t, "gen-anna-"+uniq(t))
	if err := f.workspaces.AddMember(ctx, f.owner, f.space, f.anna); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *genFixture) ingredient(t testing.TB, name, aisle string, allergens []string, protein string, spicy bool) {
	t.Helper()
	if allergens == nil {
		allergens = []string{}
	}
	var id string
	err := f.st.Pool().QueryRow(context.Background(),
		`INSERT INTO food_ingredients (name, synonyms, aisle, allergens, protein_kind, spicy) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id::text`,
		name, []string{name}, aisle, allergens, protein, spicy).Scan(&id)
	if err != nil {
		t.Fatalf("insert ingredient %s: %v", name, err)
	}
	f.ings[name] = id
}

type genLine struct {
	Ing string
	Raw string
}

type genRecipeOpts struct {
	Title    string
	Dish     string
	Protein  string
	Cuisine  string
	Course   []string
	Rubrics  []string
	Labels   []string
	Rating   float64
	Views    int64
	TotalMin *int
	Fat      *float64
	Fiber    *float64
	ProteinG *float64
	Kcal     *float64
	Allergy  []string
	Matched  *bool
	Equip    []string
	Lines    []genLine
	Key      string
}

func (f *genFixture) recipe(t testing.TB, key string, o genRecipeOpts) {
	t.Helper()
	matched := true
	if o.Matched != nil {
		matched = *o.Matched
	}
	cuisine := o.Cuisine
	if cuisine == "" {
		cuisine = "russian"
	}
	course := o.Course
	if course == nil {
		course = []string{}
	}
	var id string
	err := f.st.Pool().QueryRow(context.Background(),
		`INSERT INTO food_recipes (source, source_id, title, servings, total_min, dish_type, protein_kind, cuisine, course, labels, rating_bayes, rating_count, views, fat, fiber, protein, kcal, allergens, all_matched, dedupe_key, source_rubrics)
		 VALUES ('manual', $1, $2, 4, $3, $4, $5, $6, $7, $8, $9, 10, $10, $11, $12, $13, $14, $15, $16, $17, $18) RETURNING id::text`,
		key, o.Title, o.TotalMin, o.Dish, o.Protein, cuisine, course, orStrings(o.Labels),
		o.Rating, o.Views, o.Fat, o.Fiber, o.ProteinG, o.Kcal, orStrings(o.Allergy), matched, nullKey(o.Key), orStrings(o.Rubrics)).Scan(&id)
	if err != nil {
		t.Fatalf("insert recipe %s: %v", key, err)
	}
	f.recipes[key] = id
	for i, l := range o.Lines {
		var ing any
		if l.Ing != "" {
			ing = f.ings[l.Ing]
		}
		f.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw) VALUES ($1::uuid, $2, $3::uuid, $4)`,
			id, i, ing, l.Raw)
	}
	f.exec(t, `INSERT INTO food_recipe_steps (recipe_id, pos, text) VALUES ($1::uuid, 0, 'Шаг один.')`, id)
	for _, code := range o.Equip {
		f.exec(t, `INSERT INTO food_equipment (code, name, sort) VALUES ($1, $1, 99) ON CONFLICT (code) DO NOTHING`, code)
		f.exec(t, `INSERT INTO food_recipe_equipment (recipe_id, equipment_code) VALUES ($1::uuid, $2)`, id, code)
	}
}

func orStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func nullKey(key string) any {
	if key == "" {
		return nil
	}
	return key
}

func (f *genFixture) week() string { return "2026-12-14" }

func (f *genFixture) generate(t testing.TB, mode string, seed *int64) food.Generation {
	t.Helper()
	g, err := f.svc.GeneratePlan(context.Background(), f.owner, f.space, food.GenerateInput{
		Week: f.week(), Mode: mode, Seed: seed,
	})
	if err != nil {
		t.Fatalf("GeneratePlan: %v", err)
	}
	return g
}

func (f *genFixture) entryAt(t testing.TB, day, slot string) *food.PlanEntry {
	t.Helper()
	plan, err := f.svc.WeekPlan(context.Background(), f.owner, f.space, f.week())
	if err != nil {
		t.Fatalf("WeekPlan: %v", err)
	}
	for _, e := range plan.Entries {
		if e.Day == day && e.Slot == slot {
			out := e
			return &out
		}
	}
	return nil
}

func seed64(v int64) *int64 { return &v }

// baseWeek seeds a week-friendly catalogue: soups for lunch cook-ahead, mains
// for dinner, a fish and a legume dish for the weekly promise.
func (f *genFixture) baseWeek(t testing.TB) {
	t.Helper()
	f.ingredient(t, "говядина", "meat_fish", nil, "beef", false)
	f.ingredient(t, "курица", "meat_fish", nil, "chicken", false)
	f.ingredient(t, "свинина", "meat_fish", nil, "pork", false)
	f.ingredient(t, "треска", "meat_fish", []string{"fish"}, "fish", false)
	f.ingredient(t, "чечевица", "grocery", nil, "legume", false)
	f.ingredient(t, "картошка", "produce", nil, "none", true)
	// The soups outrate everything by more than the seed jitter (±0.3), so
	// Monday lunch is always a soup cook-ahead however the seed shuffles.
	f.recipe(t, "soup-beef", genRecipeOpts{Title: "Борщ", Dish: "soup", Protein: "beef", Rating: 5.0, Views: 100, Equip: []string{"stove"},
		Lines: []genLine{{Ing: "говядина", Raw: "говядина 300 г"}}, Key: "борщ:x1"})
	f.recipe(t, "soup-chicken", genRecipeOpts{Title: "Суп куриный", Dish: "soup", Protein: "chicken", Rating: 4.9, Views: 90, Equip: []string{"stove"},
		Lines: []genLine{{Ing: "курица", Raw: "курица 300 г"}}, Key: "суп куриный:x2"})
	f.recipe(t, "main-pork", genRecipeOpts{Title: "Жаркое", Dish: "main", Protein: "pork", Rating: 4.0, Views: 95, Equip: []string{"stove"},
		Lines: []genLine{{Ing: "свинина", Raw: "свинина 400 г"}}, Key: "жаркое:x3"})
	f.recipe(t, "main-fish", genRecipeOpts{Title: "Треска запечённая", Dish: "main", Protein: "fish", Rating: 4.0, Views: 80, Equip: []string{"oven"}, Allergy: []string{"fish"},
		Lines: []genLine{{Ing: "треска", Raw: "треска 300 г"}}, Key: "треска:x4"})
	f.recipe(t, "stew-legume", genRecipeOpts{Title: "Рагу чечевичное", Dish: "stew", Protein: "legume", Rating: 4.0, Views: 70, Equip: []string{"stove"},
		Lines: []genLine{{Ing: "чечевица", Raw: "чечевица 200 г"}}, Key: "рагу:x5"})
	f.recipe(t, "main-beef", genRecipeOpts{Title: "Гуляш", Dish: "main", Protein: "beef", Rating: 4.0, Views: 85, Equip: []string{"stove"},
		Lines: []genLine{{Ing: "говядина", Raw: "говядина 400 г"}}, Key: "гуляш:x6"})
	f.meals(t, []string{"lunch", "dinner"}, []string{"lunch", "dinner"})
}

func (f *genFixture) meals(t testing.TB, weekday, weekend []string) {
	t.Helper()
	days := [][]string{weekday, weekday, weekday, weekday, weekday, weekend, weekend}
	f.mealsByDay(t, days)
}

// mealsByDay sets the per-day schedule (Monday..Sunday).
func (f *genFixture) mealsByDay(t testing.TB, days [][]string) {
	t.Helper()
	if _, err := f.svc.UpdatePrefs(context.Background(), f.owner, f.space, food.PrefsPatch{
		Meals: &food.MealsPatch{Days: &days},
	}); err != nil {
		t.Fatalf("set meals: %v", err)
	}
}

func TestGenerateWeek(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.baseWeek(t)
	g := f.generate(t, food.GenerateEmpty, seed64(7))
	if g.Week != f.week() || g.Seed != 7 {
		t.Fatalf("generation = %+v, want week %s seed 7", g, f.week())
	}
	if len(g.Entries) == 0 {
		t.Fatal("empty week generated")
	}
	plan, err := f.svc.WeekPlan(context.Background(), f.owner, f.space, f.week())
	if err != nil {
		t.Fatalf("WeekPlan: %v", err)
	}
	bySlot := map[string]food.PlanEntry{}
	for _, e := range plan.Entries {
		bySlot[e.Day+" "+e.Slot] = e
	}
	// Lunch soups become cook with leftovers: Monday soup covers its days.
	mon := bySlot["2026-12-14 lunch"]
	if mon.CookMode != "cook" || mon.Servings != 2*(1+2) {
		t.Errorf("Monday lunch = %+v, want a cook with the portions of three days", mon)
	}
	tue := bySlot["2026-12-15 lunch"]
	wed := bySlot["2026-12-16 lunch"]
	if tue.CookMode != "leftover" || wed.CookMode != "leftover" {
		t.Errorf("Tue/Wed lunch are not leftovers: %+v %+v", tue, wed)
	}
	if tue.LeftoverOf == nil || *tue.LeftoverOf != mon.ID {
		t.Errorf("Tue leftover points at %v, want Monday %s", tue.LeftoverOf, mon.ID)
	}
	// No protein twice in a row, fish and legumes are in the week.
	var proteins []string
	for _, e := range plan.Entries {
		if e.Status != food.PlanPlanned || e.RecipeID == nil {
			continue
		}
		row := f.st.Pool().QueryRow(context.Background(),
			`SELECT protein_kind FROM food_recipes WHERE id = $1::uuid`, *e.RecipeID)
		var p string
		if err := row.Scan(&p); err != nil {
			t.Fatal(err)
		}
		proteins = append(proteins, p)
	}
	var fish, legume bool
	for _, p := range proteins {
		switch p {
		case "fish":
			fish = true
		case "legume":
			legume = true
		}
	}
	if !fish || !legume {
		t.Errorf("week proteins = %v, want fish and legumes", proteins)
	}
	if f.notify.count(food.NotifyPlan) != 1 {
		t.Errorf("notifier got %d plan events, want 1", f.notify.count(food.NotifyPlan))
	}
}

func TestGenerateDeterministic(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.baseWeek(t)
	a := f.generate(t, food.GenerateEmpty, seed64(7))
	// A fresh space with the same seed: wipe the week and run again.
	f.exec(t, `DELETE FROM food_plan_entries WHERE workspace_id = $1::uuid`, f.space)
	b := f.generate(t, food.GenerateEmpty, seed64(7))
	if fmt.Sprint(entriesKey(a)) != fmt.Sprint(entriesKey(b)) {
		t.Fatal("the same seed gave different weeks")
	}
	seen := map[string]bool{}
	for s := int64(1); s <= 9; s++ {
		f.exec(t, `DELETE FROM food_plan_entries WHERE workspace_id = $1::uuid`, f.space)
		g := f.generate(t, food.GenerateEmpty, seed64(s))
		seen[fmt.Sprint(entriesKey(g))] = true
	}
	if len(seen) < 2 {
		t.Fatal("nine seeds gave the same week, want another variant for «Собрать заново»")
	}
	// Without a seed the run is random but echoes the seed it used.
	f.exec(t, `DELETE FROM food_plan_entries WHERE workspace_id = $1::uuid`, f.space)
	ctx := context.Background()
	out, err := f.svc.GeneratePlan(ctx, f.owner, f.space, food.GenerateInput{Week: f.week(), Mode: food.GenerateEmpty})
	if err != nil {
		t.Fatalf("GeneratePlan without seed: %v", err)
	}
	if len(out.Entries) == 0 {
		t.Fatal("no entries without a seed")
	}
}

func entriesKey(g food.Generation) []string {
	var out []string
	for _, e := range g.Entries {
		id := ""
		if e.RecipeID != nil {
			id = *e.RecipeID
		}
		out = append(out, e.Day+" "+e.Slot+"="+id)
	}
	return out
}

func TestGenerateModes(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)) // Wednesday
	f.baseWeek(t)
	ctx := context.Background()
	// Past days never change: Monday and Tuesday are already behind.
	past, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "lunch", f.recipes["main-pork"], nil, nil, false, nil)
	if err != nil {
		t.Fatalf("prefill past: %v", err)
	}
	// A cooked and a skipped entry of the future stay as they are.
	if _, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-17", "lunch", f.recipes["main-beef"], nil, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	cooked, err := f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-17", "lunch", food.CookInput{})
	if err != nil {
		t.Fatalf("cook: %v", err)
	}
	if _, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-18", "lunch", f.recipes["main-pork"], nil, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	skipped, err := f.svc.SkipPlanSlot(ctx, f.owner, f.space, "2026-12-18", "lunch", nil)
	if err != nil {
		t.Fatalf("skip: %v", err)
	}
	planned, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-19", "lunch", f.recipes["main-pork"], nil, nil, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.AddPlanComment(ctx, f.owner, f.space, "2026-12-19", nil, "побыстрее"); err != nil {
		t.Fatalf("comment: %v", err)
	}
	f.generate(t, food.GenerateEmpty, seed64(11))
	if got := f.entryAt(t, "2026-12-19", "lunch"); got == nil || got.RecipeID == nil || planned.RecipeID == nil || *got.RecipeID != *planned.RecipeID {
		t.Errorf("mode empty replaced a planned dish: %+v", got)
	}
	after := f.entryAt(t, "2026-12-17", "lunch")
	if after == nil || after.Status != food.PlanCooked || after.Version != cooked.Version {
		t.Errorf("mode empty touched a cooked dish: %+v", after)
	}
	if got := f.entryAt(t, "2026-12-18", "lunch"); got == nil || got.Status != food.PlanSkipped || got.Version != skipped.Version {
		t.Errorf("mode empty touched a skipped dish: %+v", got)
	}
	if got := f.entryAt(t, "2026-12-14", "lunch"); got == nil || got.Version != past.Version {
		t.Errorf("mode empty touched a past day: %+v", got)
	}
	// The empty Thursday lunch is filled, comments stay.
	if got := f.entryAt(t, "2026-12-17", "dinner"); got == nil || got.RecipeID == nil {
		t.Errorf("mode empty did not fill an empty slot: %+v", got)
	}
	comments, err := f.svc.PlanComments(ctx, f.owner, f.space, f.week())
	if err != nil || len(comments) != 1 {
		t.Fatalf("comments = %v, %v; want the note kept", comments, err)
	}
	f.generate(t, food.GenerateAll, seed64(12))
	if got := f.entryAt(t, "2026-12-19", "lunch"); got == nil || got.RecipeID == nil || planned.RecipeID == nil || *got.RecipeID == *planned.RecipeID {
		t.Errorf("mode all did not replace a planned dish: %+v", got)
	}
	if got := f.entryAt(t, "2026-12-17", "lunch"); got == nil || got.Status != food.PlanCooked {
		t.Errorf("mode all touched a cooked dish: %+v", got)
	}
	if got := f.entryAt(t, "2026-12-18", "lunch"); got == nil || got.Status != food.PlanSkipped {
		t.Errorf("mode all touched a skipped dish: %+v", got)
	}
	if got := f.entryAt(t, "2026-12-14", "lunch"); got == nil || got.Version != past.Version {
		t.Errorf("mode all touched a past day: %+v", got)
	}
	comments, err = f.svc.PlanComments(ctx, f.owner, f.space, f.week())
	if err != nil || len(comments) != 1 {
		t.Fatalf("comments = %v, %v; want the note kept", comments, err)
	}
}

func TestGenerateDayScope(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)) // Monday
	f.baseWeek(t)
	ctx := context.Background()
	// A full week first: Monday lunch is a soup cook-ahead, Tuesday lunch
	// one of its leftovers.
	f.generate(t, food.GenerateEmpty, seed64(7))
	tueLunch := f.entryAt(t, "2026-12-15", "lunch")
	if tueLunch == nil || tueLunch.CookMode != food.CookModeLeftover {
		t.Fatalf("Tuesday lunch = %+v, want a leftover of Monday", tueLunch)
	}
	wedLunch := f.entryAt(t, "2026-12-16", "lunch")
	if wedLunch == nil {
		t.Fatal("no Wednesday lunch after the week run")
	}
	// Wednesday dinner is cooked history; Tuesday dinner is a planned soup (not
	// in the dinner pool, so a rewrite always changes it) the scoped run may
	// replace.
	if _, err := f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-16", "dinner", food.CookInput{}); err != nil {
		t.Fatalf("cook Wednesday dinner: %v", err)
	}
	cookedWed := f.entryAt(t, "2026-12-16", "dinner")
	existingTueDinner := f.entryAt(t, "2026-12-15", "dinner")
	if existingTueDinner == nil {
		t.Fatal("no Tuesday dinner after the week run")
	}
	tueDinner, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-15", "dinner", f.recipes["soup-beef"], nil, &existingTueDinner.Version, false, nil)
	if err != nil {
		t.Fatalf("prefill Tuesday dinner: %v", err)
	}
	// A day outside the week is a client error, sync and async alike.
	for _, day := range []string{"2026-12-13", "2026-12-21"} {
		_, err := f.svc.GeneratePlan(ctx, f.owner, f.space, food.GenerateInput{Week: f.week(), Day: day, Mode: food.GenerateAll})
		var ve *food.ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("day %s: err = %v, want a validation error", day, err)
		}
	}
	if _, _, err := f.svc.StartGenerationJob(ctx, f.owner, f.space, food.GenerateInput{Week: f.week(), Day: "2026-12-21", Mode: food.GenerateAll}); err == nil {
		t.Error("StartGenerationJob accepted a day outside the week")
	}
	// Mode empty scoped to Tuesday fills its empty slots but keeps the
	// planned Tuesday dinner.
	g, err := f.svc.GeneratePlan(ctx, f.owner, f.space, food.GenerateInput{Week: f.week(), Day: "2026-12-15", Mode: food.GenerateEmpty, Seed: seed64(11)})
	if err != nil {
		t.Fatalf("day-scoped empty run: %v", err)
	}
	for _, e := range g.Entries {
		if e.Day != "2026-12-15" {
			t.Errorf("day-scoped run wrote %s %s, want Tuesday only", e.Day, e.Slot)
		}
	}
	if got := f.entryAt(t, "2026-12-15", "dinner"); got == nil || got.RecipeID == nil || *got.RecipeID != *tueDinner.RecipeID {
		t.Errorf("day-scoped empty run replaced the planned Tuesday dinner: %+v", got)
	}
	// Mode all scoped to Tuesday rewrites its planned dinner but leaves the
	// leftover lunch (its cook is Monday) and every other day untouched.
	g, err = f.svc.GeneratePlan(ctx, f.owner, f.space, food.GenerateInput{Week: f.week(), Day: "2026-12-15", Mode: food.GenerateAll, Seed: seed64(12)})
	if err != nil {
		t.Fatalf("day-scoped all run: %v", err)
	}
	for _, e := range g.Entries {
		if e.Day != "2026-12-15" {
			t.Errorf("day-scoped run wrote %s %s, want Tuesday only", e.Day, e.Slot)
		}
		if e.Slot == "lunch" {
			t.Errorf("day-scoped run rewrote the Tuesday leftover lunch: %+v", e)
		}
	}
	if got := f.entryAt(t, "2026-12-15", "dinner"); got == nil || got.Version <= tueDinner.Version {
		t.Errorf("mode all did not rewrite the planned Tuesday dinner: %+v (was version %d)", got, tueDinner.Version)
	}
	if got := f.entryAt(t, "2026-12-15", "lunch"); got == nil || got.CookMode != food.CookModeLeftover || got.Version != tueLunch.Version ||
		got.RecipeID == nil || tueLunch.RecipeID == nil || *got.RecipeID != *tueLunch.RecipeID {
		t.Errorf("day-scoped run touched the leftover Tuesday lunch: %+v (was %+v)", got, tueLunch)
	}
	if got := f.entryAt(t, "2026-12-16", "lunch"); got == nil || got.Version != wedLunch.Version {
		t.Errorf("day-scoped run touched Wednesday lunch: %+v", got)
	}
	if got := f.entryAt(t, "2026-12-16", "dinner"); got == nil || got.Status != food.PlanCooked || got.Version != cookedWed.Version {
		t.Errorf("day-scoped run touched the cooked Wednesday dinner: %+v", got)
	}
}

func TestGenerateNoRepeats(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.ingredient(t, "говядина", "meat_fish", nil, "beef", false)
	proteins := []string{"beef", "chicken", "pork", "fish", "legume", "none", "beef", "chicken"}
	// Ratings are spread wider than twice the seed jitter: the jitter hashes
	// the random recipe ids, so a narrow spread made the top dish drop out of
	// the three alternatives in some runs.
	for i := 0; i < 8; i++ {
		f.recipe(t, fmt.Sprintf("soup-%d", i), genRecipeOpts{Title: fmt.Sprintf("Суп %d", i),
			Dish: "soup", Protein: proteins[i], Rating: 5.0 - float64(i)*0.5, Views: int64(100 + i),
			Equip: []string{"stove"},
			Lines: []genLine{{Ing: "говядина", Raw: "говядина 300 г"}}, Key: fmt.Sprintf("суп %d:x%d", i, i)})
	}
	f.meals(t, []string{"lunch"}, []string{"lunch"})
	ctx := context.Background()
	top := f.recipes["soup-0"]
	// Last week's top soup must not return for two weeks: the pool is big
	// enough that the strict window never empties.
	if _, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-07", "lunch", top, nil, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	g := f.generate(t, food.GenerateEmpty, seed64(21))
	for _, e := range g.Entries {
		if e.RecipeID != nil && *e.RecipeID == top {
			t.Fatalf("repeat of last week's dish at %s %s", e.Day, e.Slot)
		}
	}
	// A favourite ignores the window and may return.
	if err := f.svc.SetFavorite(ctx, f.owner, f.space, top); err != nil {
		t.Fatal(err)
	}
	alts, err := f.svc.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", "lunch", seed64(21))
	if err != nil {
		t.Fatalf("alternatives: %v", err)
	}
	found := false
	for _, a := range alts.Items {
		if a.RecipeID == top {
			found = true
		}
	}
	if !found {
		t.Error("favourite dish not offered despite the repeat window")
	}
	// A skipped dish does not count: clear the standing entry, skip an older
	// one, and the dish is eligible again.
	if err := f.svc.RemoveFavorite(ctx, f.owner, f.space, top); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ClearPlanSlot(ctx, f.owner, f.space, "2026-12-07", "lunch", nil); err != nil {
		t.Fatal(err)
	}
	skipped, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-06", "lunch", top, nil, nil, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SkipPlanSlot(ctx, f.owner, f.space, "2026-12-06", "lunch", &skipped.Version); err != nil {
		t.Fatal(err)
	}
	alts, err = f.svc.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", "lunch", seed64(21))
	if err != nil {
		t.Fatalf("alternatives: %v", err)
	}
	found = false
	for _, a := range alts.Items {
		if a.RecipeID == top {
			found = true
		}
	}
	if !found {
		t.Error("skipped dish not offered")
	}
}

func TestGenerateSafety(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.ingredient(t, "молоко", "dairy", []string{"milk"}, "dairy", false)
	f.baseWeek(t)
	f.recipe(t, "porridge", genRecipeOpts{Title: "Каша молочная", Dish: "porridge", Protein: "none", Rating: 4.9, Views: 500, Equip: []string{"stove"},
		Lines: []genLine{{Ing: "молоко", Raw: "молоко 500 мл"}}, Allergy: []string{"milk"}})
	f.meals(t, []string{"breakfast", "lunch", "dinner"}, []string{"breakfast", "lunch", "dinner"})
	ctx := context.Background()
	if _, err := f.svc.UpdateMemberPrefs(ctx, f.anna, f.space, food.MemberPrefsPatch{Allergens: &[]string{"milk"}}); err != nil {
		t.Fatal(err)
	}
	g := f.generate(t, food.GenerateEmpty, seed64(31))
	for _, e := range g.Entries {
		if e.RecipeID != nil && *e.RecipeID == f.recipes["porridge"] {
			t.Fatalf("unsafe dish placed at %s %s", e.Day, e.Slot)
		}
	}
	alts, err := f.svc.SlotAlternativesWithLimit(ctx, f.owner, f.space, "2026-12-14", "breakfast", seed64(31), 10)
	if err != nil {
		t.Fatalf("alternatives: %v", err)
	}
	for _, a := range alts.Items {
		if a.RecipeID == f.recipes["porridge"] {
			t.Fatal("unsafe dish offered as an alternative")
		}
	}
	// Never-eat by id and by raw text both exclude.
	never := []string{f.ings["курица"]}
	if _, err := f.svc.UpdateMemberPrefs(ctx, f.anna, f.space, food.MemberPrefsPatch{NeverIngredients: &never}); err != nil {
		t.Fatal(err)
	}
	g = f.generate(t, food.GenerateEmpty, seed64(32))
	for _, e := range g.Entries {
		if e.RecipeID != nil && (*e.RecipeID == f.recipes["soup-chicken"]) {
			t.Fatalf("never-eat dish placed at %s %s", e.Day, e.Slot)
		}
	}
}

func TestGenerateNeverSuggestAndText(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.baseWeek(t)
	f.ingredient(t, "перец", "grocery", nil, "none", false)
	// The raw line names pepper while matching chicken: the text check drops it.
	// Prefix matching is literal: the nominative "перец" matches, an inflected
	// "перцем" would not (the same rule the search uses).
	f.recipe(t, "pepper-chicken", genRecipeOpts{Title: "Курица с перцем", Dish: "main", Protein: "chicken",
		Rating: 4.9, Views: 900, Equip: []string{"stove"},
		Lines: []genLine{{Ing: "курица", Raw: "курица, перец 300 г"}}, Key: "курица перец:x7"})
	ctx := context.Background()
	never := []string{f.ings["перец"]}
	if _, err := f.svc.UpdateMemberPrefs(ctx, f.anna, f.space, food.MemberPrefsPatch{NeverIngredients: &never}); err != nil {
		t.Fatal(err)
	}
	g := f.generate(t, food.GenerateEmpty, seed64(41))
	for _, e := range g.Entries {
		if e.RecipeID != nil && *e.RecipeID == f.recipes["pepper-chicken"] {
			t.Fatalf("dish named by never-eat text placed at %s %s", e.Day, e.Slot)
		}
	}
	// "Never suggest" hides the dish for the whole space, like the search.
	_, err := f.svc.SetFeedback(ctx, f.owner, f.space, f.recipes["main-pork"], food.FeedbackInput{NeverSuggest: true})
	if err != nil {
		t.Fatalf("feedback: %v", err)
	}
	g = f.generate(t, food.GenerateEmpty, seed64(42))
	for _, e := range g.Entries {
		if e.RecipeID != nil && *e.RecipeID == f.recipes["main-pork"] {
			t.Fatalf("never-suggest dish placed at %s %s", e.Day, e.Slot)
		}
	}
	alts, err := f.svc.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", "dinner", seed64(42))
	if err != nil {
		t.Fatalf("alternatives: %v", err)
	}
	for _, a := range alts.Items {
		if a.RecipeID == f.recipes["main-pork"] {
			t.Fatal("never-suggest dish offered as an alternative")
		}
	}
}

func TestGenerateDislikeAndTags(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.ingredient(t, "говядина", "meat_fish", nil, "beef", false)
	f.ingredient(t, "свинина", "meat_fish", nil, "pork", false)
	fat := 25.0
	f.recipe(t, "fatty-beef", genRecipeOpts{Title: "Гуляш жирный", Dish: "main", Protein: "beef",
		Rating: 4.5, Views: 100, Equip: []string{"stove"}, Fat: &fat,
		Lines: []genLine{{Ing: "говядина", Raw: "говядина 400 г"}}})
	f.recipe(t, "lean-pork", genRecipeOpts{Title: "Свинина постная", Dish: "main", Protein: "pork",
		Rating: 4.5, Views: 100, Equip: []string{"stove"},
		Lines: []genLine{{Ing: "свинина", Raw: "свинина 400 г"}}})
	f.meals(t, []string{"dinner"}, []string{"dinner"})
	ctx := context.Background()
	// "Fatty" about one dish downranks every fatty dish (DESIGN §4).
	if _, err := f.svc.SetFeedback(ctx, f.owner, f.space, f.recipes["fatty-beef"],
		food.FeedbackInput{Reason: genStrp("fatty")}); err != nil {
		t.Fatalf("feedback: %v", err)
	}
	alts, err := f.svc.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", "dinner", seed64(51))
	if err != nil {
		t.Fatalf("alternatives: %v", err)
	}
	if len(alts.Items) != 2 {
		t.Fatalf("alternatives = %d, want 2", len(alts.Items))
	}
	if alts.Items[0].RecipeID != f.recipes["lean-pork"] {
		t.Errorf("first alternative = %s, want the lean dish", alts.Items[0].Title)
	}
	// Dislike by ingredient downranks the same way.
	dislike := []string{f.ings["свинина"]}
	if _, err := f.svc.UpdateMemberPrefs(ctx, f.anna, f.space, food.MemberPrefsPatch{DislikeIngredients: &dislike}); err != nil {
		t.Fatal(err)
	}
	alts, err = f.svc.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", "dinner", seed64(51))
	if err != nil {
		t.Fatalf("alternatives: %v", err)
	}
	if len(alts.Items) == 0 || alts.Items[0].RecipeID == f.recipes["lean-pork"] {
		t.Errorf("disliked dish still first: %+v", alts.Items)
	}
}

func genStrp(s string) *string { return &s }

func TestGenerateCuisine(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.ingredient(t, "говядина", "meat_fish", nil, "beef", false)
	mk := func(key, title, cuisine string) {
		f.recipe(t, key, genRecipeOpts{Title: title, Dish: "main", Protein: "beef", Cuisine: cuisine,
			Rating: 4.5, Views: 100, Equip: []string{"stove"},
			Lines: []genLine{{Ing: "говядина", Raw: "говядина 400 г"}}})
	}
	mk("ru", "Гуляш", "russian")
	mk("it", "Рагу по-итальянски", "italian")
	f.meals(t, []string{"dinner"}, []string{"dinner"})
	ctx := context.Background()
	prefer := []string{"italian"}
	if _, err := f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{CuisinesPrefer: &prefer}); err != nil {
		t.Fatal(err)
	}
	alts, err := f.svc.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", "dinner", seed64(61))
	if err != nil {
		t.Fatal(err)
	}
	if len(alts.Items) != 2 || alts.Items[0].RecipeID != f.recipes["it"] {
		t.Fatalf("preferred cuisine not first: %+v", alts.Items)
	}
	// An avoided cuisine loses but is not excluded: alone it is still placed.
	avoid := []string{"italian"}
	if _, err := f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{CuisinesAvoid: &avoid}); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `DELETE FROM food_recipes WHERE id = $1::uuid`, f.recipes["ru"])
	g := f.generate(t, food.GenerateEmpty, seed64(61))
	found := false
	for _, e := range g.Entries {
		if e.RecipeID != nil && *e.RecipeID == f.recipes["it"] {
			found = true
		}
	}
	if !found {
		t.Error("avoided cuisine excluded entirely, want it placed when alone")
	}
}

func TestGeneratePantry(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.ingredient(t, "говядина", "meat_fish", nil, "beef", false)
	f.ingredient(t, "свинина", "meat_fish", nil, "pork", false)
	f.recipe(t, "beef-home", genRecipeOpts{Title: "Гуляш", Dish: "main", Protein: "beef",
		Rating: 4.0, Views: 100, Equip: []string{"stove"},
		Lines: []genLine{{Ing: "говядина", Raw: "говядина 400 г"}}})
	f.recipe(t, "pork-shop", genRecipeOpts{Title: "Жаркое", Dish: "main", Protein: "pork",
		Rating: 4.9, Views: 500, Equip: []string{"stove"},
		Lines: []genLine{{Ing: "свинина", Raw: "свинина 400 г"}}})
	f.meals(t, []string{"dinner"}, []string{"dinner"})
	ctx := context.Background()
	// Beef expires the day after tomorrow: the planner uses it first.
	if _, err := f.svc.AddPantryItem(ctx, f.owner, f.space, food.PantryInput{
		Name: "говядина", Qty: floatp(500), Unit: "g",
		ExpiresOn: dateOf("2026-12-16"),
	}); err != nil {
		t.Fatalf("pantry: %v", err)
	}
	alts, err := f.svc.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", "dinner", seed64(71))
	if err != nil {
		t.Fatal(err)
	}
	if len(alts.Items) != 2 || alts.Items[0].RecipeID != f.recipes["beef-home"] {
		t.Fatalf("pantry dish not first: %+v", alts.Items)
	}
	// An expired row does not count: with only expired beef the rated dish wins.
	f.exec(t, `UPDATE food_pantry_items SET expires_on = '2026-12-10'`)
	alts, err = f.svc.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", "dinner", seed64(71))
	if err != nil {
		t.Fatal(err)
	}
	if len(alts.Items) != 2 || alts.Items[0].RecipeID != f.recipes["pork-shop"] {
		t.Fatalf("expired pantry still boosts: %+v", alts.Items)
	}
}

func TestGenerateKnownDishes(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.ingredient(t, "говядина", "meat_fish", nil, "beef", false)
	f.ingredient(t, "свинина", "meat_fish", nil, "pork", false)
	f.recipe(t, "liked-soup", genRecipeOpts{Title: "Борщ домашний", Dish: "soup", Protein: "beef",
		Rating: 3.5, Views: 10, Equip: []string{"stove"},
		Lines: []genLine{{Ing: "говядина", Raw: "говядина 300 г"}}, Key: "борщ домашний:k1"})
	f.recipe(t, "plain-soup", genRecipeOpts{Title: "Щи", Dish: "soup", Protein: "pork",
		Rating: 4.9, Views: 900, Equip: []string{"stove"},
		Lines: []genLine{{Ing: "свинина", Raw: "свинина 300 г"}}, Key: "щи:k2"})
	f.meals(t, []string{"lunch"}, []string{"lunch"})
	f.exec(t, `INSERT INTO food_known_dishes (dedupe_key, title, kind) VALUES ('борщ', 'борщ', 'liked')`)
	ctx := context.Background()
	alts, err := f.svc.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", "lunch", seed64(81))
	if err != nil {
		t.Fatal(err)
	}
	if len(alts.Items) != 2 || alts.Items[0].RecipeID != f.recipes["liked-soup"] {
		t.Fatalf("liked known dish did not beat a higher rating: %+v", alts.Items)
	}
	// Avoided known dishes lose but stay in the pool.
	f.exec(t, `DELETE FROM food_known_dishes WHERE kind = 'liked'`)
	f.exec(t, `INSERT INTO food_known_dishes (dedupe_key, title, kind) VALUES ('борщ', 'борщ', 'avoid')`)
	alts, err = f.svc.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", "lunch", seed64(81))
	if err != nil {
		t.Fatal(err)
	}
	if len(alts.Items) != 2 || alts.Items[0].RecipeID != f.recipes["plain-soup"] {
		t.Fatalf("avoided known dish still first: %+v", alts.Items)
	}
}

func TestGenerateAlternatives(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.baseWeek(t)
	ctx := context.Background()
	alts, err := f.svc.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", "dinner", seed64(91))
	if err != nil {
		t.Fatalf("alternatives: %v", err)
	}
	if alts.Entry != nil {
		t.Fatalf("empty slot reports an entry: %+v", alts.Entry)
	}
	if len(alts.Items) != 3 {
		t.Fatalf("alternatives = %d, want 3", len(alts.Items))
	}
	seen := map[string]bool{}
	for _, a := range alts.Items {
		if a.RecipeID == "" || a.Title == "" || a.ProteinKind == "" {
			t.Errorf("alternative misses fields: %+v", a)
		}
		if len(a.Reasons) == 0 || len(a.Reasons) > 2 {
			t.Errorf("alternative %s has %d reasons, want 1–2", a.RecipeID, len(a.Reasons))
		}
		if a.ProteinKind != "none" {
			if seen[a.ProteinKind] {
				t.Errorf("protein %q twice in alternatives", a.ProteinKind)
			}
			seen[a.ProteinKind] = true
		}
	}
	// A larger limit returns more than the classic three, without repeats.
	many, err := f.svc.SlotAlternativesWithLimit(ctx, f.owner, f.space, "2026-12-14", "dinner", seed64(91), 8)
	if err != nil {
		t.Fatalf("alternatives with limit: %v", err)
	}
	if len(many.Items) <= 3 || len(many.Items) > 8 {
		t.Fatalf("alternatives with limit = %d, want more than 3 and at most 8", len(many.Items))
	}
	seenMany := map[string]bool{}
	for _, a := range many.Items {
		if seenMany[a.RecipeID] {
			t.Fatalf("candidate %q twice with a larger limit", a.RecipeID)
		}
		seenMany[a.RecipeID] = true
	}
	for _, bad := range []int{-1, 51} {
		if _, err := f.svc.SlotAlternativesWithLimit(ctx, f.owner, f.space, "2026-12-14", "dinner", seed64(91), bad); err == nil {
			t.Errorf("alternatives with limit %d = nil error, want invalid", bad)
		}
	}
	// The standing dish is excluded from its own replacements.
	if _, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["main-pork"], nil, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	alts, err = f.svc.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", "dinner", seed64(91))
	if err != nil {
		t.Fatal(err)
	}
	if alts.Entry == nil || alts.Entry.RecipeID == nil || *alts.Entry.RecipeID != f.recipes["main-pork"] {
		t.Fatalf("standing entry not reported: %+v", alts.Entry)
	}
	for _, a := range alts.Items {
		if a.RecipeID == f.recipes["main-pork"] {
			t.Fatal("standing dish offered as its own alternative")
		}
	}
}

func TestGenerateFishSkipped(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.ingredient(t, "говядина", "meat_fish", nil, "beef", false)
	f.recipe(t, "only-beef", genRecipeOpts{Title: "Гуляш", Dish: "main", Protein: "beef",
		Rating: 4.5, Views: 100, Equip: []string{"stove"},
		Lines: []genLine{{Ing: "говядина", Raw: "говядина 400 г"}}})
	f.meals(t, []string{"dinner"}, []string{"dinner"})
	g := f.generate(t, food.GenerateEmpty, seed64(101))
	if len(g.Reasons) == 0 {
		t.Fatal("no reasons reported")
	}
	// No fish candidate: the rule is skipped, the week still fills.
	found := false
	for _, e := range g.Entries {
		if e.RecipeID != nil && *e.RecipeID == f.recipes["only-beef"] {
			found = true
		}
	}
	if !found {
		t.Error("single beef dish not placed without any fish candidate")
	}
}

func TestGenerateInvalid(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.baseWeek(t)
	ctx := context.Background()
	for _, in := range []food.GenerateInput{
		{Week: f.week(), Mode: "sometimes", Seed: seed64(1)},
		{Week: "2026-12-15", Mode: food.GenerateEmpty},
		{Week: "not-a-day", Mode: food.GenerateEmpty},
	} {
		if _, err := f.svc.GeneratePlan(ctx, f.owner, f.space, in); err == nil {
			t.Errorf("GeneratePlan(%+v) = nil, want an error", in)
		}
	}
	if _, err := f.svc.SlotAlternatives(ctx, f.owner, f.space, "not-a-day", "dinner", nil); err == nil {
		t.Error("alternatives with a bad day = nil, want an error")
	}
	if _, err := f.svc.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", "brunch", nil); err == nil {
		t.Error("alternatives with a bad slot = nil, want an error")
	}
	// A foreign space looks unknown.
	if _, err := f.svc.GeneratePlan(ctx, f.owner, "00000000-0000-4000-8000-000000000000", food.GenerateInput{Week: f.week(), Mode: food.GenerateEmpty}); err == nil {
		t.Error("foreign space accepted, want 404")
	}
}

func TestGenerateKeepsVersions(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.baseWeek(t)
	ctx := context.Background()
	g := f.generate(t, food.GenerateAll, seed64(111))
	if len(g.Entries) == 0 {
		t.Fatal("nothing generated")
	}
	first := g.Entries[0]
	// A single-slot write with a stale version still conflicts after generate.
	stale := first.Version + 100
	_, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, first.Day, first.Slot, f.recipes["main-beef"], nil, &stale, false, nil)
	var conflict *food.PlanConflictError
	if !errors.As(err, &conflict) || conflict.Code != food.CodePlanChanged {
		t.Fatalf("stale write after generate = %v, want 409 plan_changed", err)
	}
	// The generation wrote final portions: the cook keeps every day it covers.
	for _, e := range g.Entries {
		if e.CookMode != "cook" || e.LeftoverOf != nil {
			continue
		}
		leftovers := 0
		for _, o := range g.Entries {
			if o.LeftoverOf != nil && *o.LeftoverOf == e.ID {
				leftovers++
			}
		}
		if e.Servings != 2*(1+leftovers) {
			t.Errorf("cook %s %s servings = %d, want %d", e.Day, e.Slot, e.Servings, 2*(1+leftovers))
		}
	}
}

func TestGenerateTiming(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.ingredient(t, "картошка", "produce", nil, "none", true)
	ctx := context.Background()
	f.exec(t, `INSERT INTO food_equipment (code, name, sort) VALUES ('stove', 'Плита', 1) ON CONFLICT (code) DO NOTHING`)
	f.exec(t, `
		INSERT INTO food_recipes (source, source_id, title, servings, dish_type, protein_kind, cuisine, labels, rating_bayes, rating_count, views, allergens, all_matched, dedupe_key)
		SELECT 'manual', 'bench-' || g, 'Блюдо ' || g, 4,
		       (ARRAY['soup','main','stew','salad'])[1 + (g % 4)],
		       (ARRAY['beef','chicken','pork','fish','legume','none'])[1 + (g % 6)],
		       'russian', '{}', 3.5 + (g % 15) * 0.1, 10, g, '{}', true, 'bench ' || g || ':x'
		FROM generate_series(1, 5000) g`)
	f.meals(t, []string{"lunch", "dinner"}, []string{"lunch", "dinner"})
	start := time.Now()
	g, err := f.svc.GeneratePlan(ctx, f.owner, f.space, food.GenerateInput{Week: f.week(), Mode: food.GenerateEmpty, Seed: seed64(7)})
	if err != nil {
		t.Fatalf("GeneratePlan: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("week planning on 5000 recipes took %v, want under 10s", elapsed)
	}
	if len(g.Entries) == 0 {
		t.Fatal("nothing generated on the seeded catalogue")
	}
}

// BenchmarkGenerateBig times one week run on a 300k catalogue (DESIGN §14:
// p95 ≤ 1 s). It needs a database and minutes of seeding, so it never runs
// in make check; run it by hand and record the number in the PR.
func BenchmarkGenerateBig(b *testing.B) {
	f := newGenFixture(b, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.ingredient(b, "картошка", "produce", nil, "none", true)
	ctx := context.Background()
	f.exec(b, `INSERT INTO food_equipment (code, name, sort) VALUES ('stove', 'Плита', 1), ('oven', 'Духовка', 2) ON CONFLICT (code) DO NOTHING`)
	f.exec(b, `
		INSERT INTO food_recipes (source, source_id, title, servings, dish_type, protein_kind, cuisine, labels, rating_bayes, rating_count, views, allergens, all_matched, dedupe_key)
		SELECT 'manual', 'big-' || g, 'Блюдо ' || g, 4,
		       (ARRAY['soup','main','stew','salad'])[1 + (g % 4)],
		       (ARRAY['beef','chicken','pork','fish','legume','none'])[1 + (g % 6)],
		       'russian', '{}', 3.5 + (g % 15) * 0.1, 10, g, '{}', true, 'big ' || g || ':x'
		FROM generate_series(1, 300000) g`)
	f.meals(b, []string{"lunch", "dinner"}, []string{"lunch", "dinner"})
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f.exec(b, `DELETE FROM food_plan_entries WHERE workspace_id = $1::uuid`, f.space)
		start := time.Now()
		if _, err := f.svc.GeneratePlan(ctx, f.owner, f.space, food.GenerateInput{Week: f.week(), Mode: food.GenerateEmpty, Seed: seed64(7)}); err != nil {
			b.Fatal(err)
		}
		b.Logf("run %d took %v", i, time.Since(start))
	}
}

// TestGenerateCleansUnscheduledPlanned is the reported bug: the weekend
// cooking was switched off, but the old planned Saturday entries stayed
// forever. Generation now deletes planned entries of unscheduled
// breakfast/lunch/dinner slots (with the planned leftovers of a deleted
// cook), while cooked entries, weekday planned entries and manual snack
// entries survive — in both modes.
func TestGenerateCleansUnscheduledPlanned(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)) // Monday
	f.baseWeek(t)
	ctx := context.Background()
	// Mon/Tue/Thu/Fri cook lunch+dinner, Wednesday dinner only (its lunch
	// is switched off), the weekend is off.
	f.mealsByDay(t, [][]string{
		{"lunch", "dinner"}, {"lunch", "dinner"}, {"dinner"}, {"lunch", "dinner"}, {"lunch", "dinner"}, {}, {},
	})
	put := func(day, slot, recipe string) food.PlanEntry {
		t.Helper()
		e, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, day, slot, f.recipes[recipe], nil, nil, false, nil)
		if err != nil {
			t.Fatalf("put %s %s: %v", day, slot, err)
		}
		return e
	}
	// Planned entries that must be cleaned: a plain Saturday breakfast and
	// a Wednesday lunch cook-ahead cook (Wednesday lunch is off now) whose
	// planned leftover sits on the scheduled Thursday lunch.
	put("2026-12-19", "breakfast", "main-pork")
	cook := put("2026-12-16", "lunch", "soup-beef")
	f.exec(t, `INSERT INTO food_plan_entries (workspace_id, day, slot, recipe_id, title_snapshot, servings, cook_mode, leftover_of, updated_by)
		VALUES ($1::uuid, '2026-12-17', 'lunch', $2::uuid, 'Борщ', 2, 'leftover', $3::uuid, $4::uuid)`,
		f.space, f.recipes["soup-beef"], cook.ID, f.owner)
	// Kept: a cooked Saturday entry, a manual snack entry and a scheduled
	// Monday planned entry.
	if _, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-19", "dinner", f.recipes["main-beef"], nil, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-19", "dinner", food.CookInput{}); err != nil {
		t.Fatalf("cook saturday: %v", err)
	}
	snack := put("2026-12-19", "snack", "main-pork")
	monday := put("2026-12-14", "dinner", "main-pork")

	assertCleaned := func(mode string) {
		t.Helper()
		if got := f.entryAt(t, "2026-12-19", "breakfast"); got != nil {
			t.Errorf("mode %s: Saturday planned breakfast survived: %+v", mode, got)
		}
		if got := f.entryAt(t, "2026-12-16", "lunch"); got != nil {
			t.Errorf("mode %s: Wednesday planned cook survived: %+v", mode, got)
		}
		if got := f.entryAt(t, "2026-12-17", "lunch"); got != nil && got.LeftoverOf != nil && *got.LeftoverOf == cook.ID {
			t.Errorf("mode %s: planned leftover of the deleted cook survived: %+v", mode, got)
		}
		if got := f.entryAt(t, "2026-12-19", "dinner"); got == nil || got.Status != food.PlanCooked {
			t.Errorf("mode %s: cooked Saturday entry = %+v, want kept cooked", mode, got)
		}
		if got := f.entryAt(t, "2026-12-19", "snack"); got == nil || got.ID != snack.ID {
			t.Errorf("mode %s: manual snack entry = %+v, want kept", mode, got)
		}
	}
	f.generate(t, food.GenerateEmpty, seed64(201))
	assertCleaned("empty")
	// The Monday dinner was scheduled and planned: mode empty keeps it.
	if got := f.entryAt(t, "2026-12-14", "dinner"); got == nil || got.ID != monday.ID {
		t.Errorf("mode empty: scheduled Monday planned entry = %+v, want kept", got)
	}
	// Re-seed an unscheduled Saturday entry: mode all cleans it too.
	put("2026-12-19", "breakfast", "main-pork")
	f.generate(t, food.GenerateAll, seed64(202))
	assertCleaned("all")
}

// TestGeneratePerDaySchedule: with only Wednesday dinner scheduled,
// generation creates exactly that slot — and the weekday/weekend time
// limits still apply by the date of the slot.
func TestGeneratePerDaySchedule(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.baseWeek(t)
	f.mealsByDay(t, [][]string{{}, {}, {"dinner"}, {}, {}, {}, {}})
	g := f.generate(t, food.GenerateEmpty, seed64(211))
	if len(g.Entries) != 1 || g.Entries[0].Day != "2026-12-16" || g.Entries[0].Slot != "dinner" {
		t.Fatalf("entries = %+v, want only Wednesday dinner", g.Entries)
	}
	plan, err := f.svc.WeekPlan(context.Background(), f.owner, f.space, f.week())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Entries) != 1 {
		t.Fatalf("plan entries = %+v, want exactly one", plan.Entries)
	}
	// A slow dish (60 min) fits the weekend limit (90) but not the weekday
	// one (45): scheduled only on Saturday it is placed, only on Monday not.
	f2 := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)) // Monday of the fixture week
	f2.ingredient(t, "говядина", "meat_fish", nil, "beef", false)
	f2.ingredient(t, "свинина", "meat_fish", nil, "pork", false)
	mins := 60
	f2.recipe(t, "slow-beef", genRecipeOpts{Title: "Жаркое долгое", Dish: "main", Protein: "pork",
		Rating: 4.5, Views: 100, Equip: []string{"stove"}, TotalMin: &mins,
		Lines: []genLine{{Ing: "свинина", Raw: "свинина 400 г"}}})
	fastMins := 10
	f2.recipe(t, "fast-beef", genRecipeOpts{Title: "Гуляш быстрый", Dish: "main", Protein: "beef",
		Rating: 4.0, Views: 90, Equip: []string{"stove"}, TotalMin: &fastMins,
		Lines: []genLine{{Ing: "говядина", Raw: "говядина 400 г"}}})
	f2.mealsByDay(t, [][]string{{"dinner"}, {}, {}, {}, {}, {"dinner"}, {}})
	g2 := f2.generate(t, food.GenerateEmpty, seed64(212))
	for _, e := range g2.Entries {
		if e.Day == "2026-12-14" && e.RecipeID != nil && *e.RecipeID == f2.recipes["slow-beef"] {
			t.Errorf("slow dish placed on the weekday over the weekday limit: %+v", e)
		}
	}
	foundSat := false
	for _, e := range g2.Entries {
		if e.RecipeID != nil && *e.RecipeID == f2.recipes["slow-beef"] && e.Day == "2026-12-19" {
			foundSat = true
		}
	}
	if !foundSat {
		t.Errorf("slow Saturday dinner not placed within the weekend limit: %+v", g2.Entries)
	}
}

// TestGenerateFiberBalance covers the per-run fiber balance: with no space
// pref the default run picks the higher-rated оладьи, balance=fiber scores
// against the 30 g/day run goal and the high-fiber porridge wins Monday.
func TestGenerateFiberBalance(t *testing.T) {
	if title := fiberMondayTitle(t, food.BalanceDefault); title != "Оладьи на молоке" {
		t.Fatalf("default run Monday breakfast = %q, want the higher-rated оладьи", title)
	}
	if title := fiberMondayTitle(t, food.BalanceFiber); title != "Каша овсяная" {
		t.Fatalf("fiber run Monday breakfast = %q, want the high-fiber porridge", title)
	}

	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	if _, err := f.svc.GeneratePlan(context.Background(), f.owner, f.space, food.GenerateInput{
		Week: f.week(), Mode: food.GenerateEmpty, Balance: "turbo",
	}); err == nil {
		t.Fatal("unknown balance accepted, want ValidationError")
	}
}

func fiberMondayTitle(t *testing.T, balance string) string {
	t.Helper()
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.ingredient(t, "овсянка", "grocery", nil, "none", false)
	f.ingredient(t, "мука", "grocery", nil, "none", false)
	ten := 10
	f.recipe(t, "porridge", genRecipeOpts{Title: "Каша овсяная", Dish: "porridge", Protein: "none", Rating: 4.0, Views: 100, TotalMin: &ten, Fiber: floatp(30), Equip: []string{"stove"},
		Lines: []genLine{{Ing: "овсянка", Raw: "овсянка 80 г"}}, Key: "каша овсяная:f1"})
	f.recipe(t, "oladya", genRecipeOpts{Title: "Оладьи на молоке", Dish: "breakfast", Protein: "none", Rating: 5.0, Views: 90, TotalMin: &ten, Fiber: floatp(0.5), Equip: []string{"stove"},
		Lines: []genLine{{Ing: "мука", Raw: "мука 200 г"}}, Key: "оладьи на молоке:f2"})
	f.meals(t, []string{"breakfast"}, []string{"breakfast"})
	if _, err := f.svc.GeneratePlan(context.Background(), f.owner, f.space, food.GenerateInput{
		Week: f.week(), Mode: food.GenerateEmpty, Seed: seed64(7), Balance: balance,
	}); err != nil {
		t.Fatalf("GeneratePlan(balance=%q): %v", balance, err)
	}
	entry := f.entryAt(t, "2026-12-14", "breakfast")
	if entry == nil {
		t.Fatalf("balance=%q: no Monday breakfast entry", balance)
	}
	return entry.Title
}

// TestGenerateProteinLightBalance covers the protein and light presets:
// the default run picks the higher-rated оладьи, balance=protein picks the
// high-protein porridge and balance=light picks the low-kcal porridge.
func TestGenerateProteinLightBalance(t *testing.T) {
	cases := []struct {
		balance     string
		targetTitle string
		targetProt  float64
		targetKcal  float64
		plainProt   float64
		plainKcal   float64
		wantDefault string
		wantPreset  string
	}{
		{food.BalanceProtein, "Каша с орехами", 40, 500, 2, 500, "Оладьи на молоке", "Каша с орехами"},
		{food.BalanceLight, "Овсянка на воде", 10, 300, 10, 800, "Оладьи на молоке", "Овсянка на воде"},
	}
	for _, tc := range cases {
		if title := presetMondayTitle(t, food.BalanceDefault, tc.targetTitle, tc.targetProt, tc.targetKcal, tc.plainProt, tc.plainKcal); title != tc.wantDefault {
			t.Fatalf("balance=%q default Monday breakfast = %q, want the higher-rated оладьи", tc.balance, title)
		}
		if title := presetMondayTitle(t, tc.balance, tc.targetTitle, tc.targetProt, tc.targetKcal, tc.plainProt, tc.plainKcal); title != tc.wantPreset {
			t.Fatalf("balance=%q Monday breakfast = %q, want %q", tc.balance, title, tc.wantPreset)
		}
	}
}

func presetMondayTitle(t *testing.T, balance, targetTitle string, targetProt, targetKcal, plainProt, plainKcal float64) string {
	t.Helper()
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.ingredient(t, "овсянка", "grocery", nil, "none", false)
	f.ingredient(t, "мука", "grocery", nil, "none", false)
	ten := 10
	f.recipe(t, "target", genRecipeOpts{Title: targetTitle, Dish: "porridge", Protein: "none", Rating: 4.0, Views: 100, TotalMin: &ten, ProteinG: floatp(targetProt), Kcal: floatp(targetKcal), Equip: []string{"stove"},
		Lines: []genLine{{Ing: "овсянка", Raw: "овсянка 80 г"}}, Key: "цель:" + targetTitle})
	f.recipe(t, "plain", genRecipeOpts{Title: "Оладьи на молоке", Dish: "breakfast", Protein: "none", Rating: 5.0, Views: 90, TotalMin: &ten, ProteinG: floatp(plainProt), Kcal: floatp(plainKcal), Equip: []string{"stove"},
		Lines: []genLine{{Ing: "мука", Raw: "мука 200 г"}}, Key: "оладьи на молоке:preset"})
	f.meals(t, []string{"breakfast"}, []string{"breakfast"})
	if _, err := f.svc.GeneratePlan(context.Background(), f.owner, f.space, food.GenerateInput{
		Week: f.week(), Mode: food.GenerateEmpty, Seed: seed64(7), Balance: balance,
	}); err != nil {
		t.Fatalf("GeneratePlan(balance=%q): %v", balance, err)
	}
	entry := f.entryAt(t, "2026-12-14", "breakfast")
	if entry == nil {
		t.Fatalf("balance=%q: no Monday breakfast entry", balance)
	}
	return entry.Title
}

// TestBreakfastAlternativesPoolRules pins the breakfast pool through the
// service: no bake, no non-sandwich snacks, sandwiches (rubric «Бутерброды»)
// allowed, nothing over the default 20-minute breakfast limit, unknown
// time only for favourites — and raising breakfast_max_min admits the
// 25-minute porridge without admitting the rest.
func TestBreakfastAlternativesPoolRules(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.ingredient(t, "молоко", "dairy", nil, "none", false)
	ten, fifteen, twentyFive, sixty := 10, 15, 25, 60
	lines := []genLine{{Ing: "молоко", Raw: "молоко 200 мл"}}
	f.recipe(t, "baguette", genRecipeOpts{Title: "Багет французский", Dish: "bake", Protein: "none", Rating: 5.0, Views: 900, TotalMin: &ten, Equip: []string{"stove"}, Lines: lines, Key: "багет:x1"})
	f.recipe(t, "carrot", genRecipeOpts{Title: "Морковь по-корейски", Dish: "snack", Protein: "none", Rating: 4.9, Views: 800, TotalMin: &ten, Rubrics: []string{"Закуски"}, Equip: []string{"stove"}, Lines: lines, Key: "морковь корейски:x2"})
	f.recipe(t, "sandwich", genRecipeOpts{Title: "Запечённый батон с сыром", Dish: "snack", Protein: "none", Rating: 4.6, Views: 700, TotalMin: &fifteen, Rubrics: []string{"Закуски", "Бутерброды"}, Equip: []string{"stove"}, Lines: lines, Key: "батон сыр:x3"})
	f.recipe(t, "long-porridge", genRecipeOpts{Title: "Каша долгая", Dish: "porridge", Protein: "none", Rating: 4.95, Views: 850, TotalMin: &sixty, Equip: []string{"stove"}, Lines: lines, Key: "каша долгая:x4"})
	f.recipe(t, "slow-porridge", genRecipeOpts{Title: "Каша медленная", Dish: "porridge", Protein: "none", Rating: 4.4, Views: 600, TotalMin: &twentyFive, Equip: []string{"stove"}, Lines: lines, Key: "каша медленная:x5"})
	f.recipe(t, "quick-porridge", genRecipeOpts{Title: "Каша быстрая", Dish: "porridge", Protein: "none", Rating: 4.5, Views: 500, TotalMin: &fifteen, Equip: []string{"stove"}, Lines: lines, Key: "каша быстрая:x6"})
	f.recipe(t, "unknown-plain", genRecipeOpts{Title: "Омлет с сыром", Dish: "breakfast", Protein: "egg", Rating: 4.8, Views: 750, Equip: []string{"stove"}, Lines: lines, Key: "омлет сыр:x7"})
	f.recipe(t, "fav-unknown", genRecipeOpts{Title: "Омлет домашний", Dish: "breakfast", Protein: "egg", Rating: 4.7, Views: 650, Equip: []string{"stove"}, Lines: lines, Key: "омлет домашний:x8"})
	f.meals(t, []string{"breakfast"}, []string{"breakfast"})
	ctx := context.Background()
	if err := f.svc.SetFavorite(ctx, f.owner, f.space, f.recipes["fav-unknown"]); err != nil {
		t.Fatal(err)
	}
	altIDs := func() (map[string]food.PlanAlternative, map[string]bool) {
		alts, err := f.svc.SlotAlternativesWithLimit(ctx, f.owner, f.space, "2026-12-14", "breakfast", seed64(31), 10)
		if err != nil {
			t.Fatalf("SlotAlternatives: %v", err)
		}
		byRecipe, ids := map[string]food.PlanAlternative{}, map[string]bool{}
		for _, a := range alts.Items {
			byRecipe[a.RecipeID] = a
			ids[a.RecipeID] = true
		}
		return byRecipe, ids
	}
	byRecipe, ids := altIDs()
	for _, key := range []string{"sandwich", "quick-porridge", "fav-unknown"} {
		if !ids[f.recipes[key]] {
			t.Errorf("breakfast alternatives miss %s (%s): %v", key, f.recipes[key], ids)
		}
	}
	for _, key := range []string{"baguette", "carrot", "long-porridge", "slow-porridge", "unknown-plain"} {
		if ids[f.recipes[key]] {
			t.Errorf("breakfast alternatives include %s (%s)", key, f.recipes[key])
		}
	}
	// The favourite with unknown time explains itself in the reasons.
	explained := false
	for _, r := range byRecipe[f.recipes["fav-unknown"]].Reasons {
		if r == "избранное блюдо без известного времени" {
			explained = true
		}
	}
	if !explained {
		t.Errorf("favourite reasons = %v, want the unknown-time explanation", byRecipe[f.recipes["fav-unknown"]].Reasons)
	}
	// Raising the breakfast limit admits the 25-minute porridge only.
	if _, err := f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{BreakfastMaxMin: ptrInt(30)}); err != nil {
		t.Fatal(err)
	}
	_, ids = altIDs()
	if !ids[f.recipes["slow-porridge"]] {
		t.Error("25-minute porridge not admitted by breakfast_max_min=30")
	}
	for _, key := range []string{"baguette", "carrot", "long-porridge", "unknown-plain"} {
		if ids[f.recipes[key]] {
			t.Errorf("breakfast alternatives at limit 30 include %s", key)
		}
	}
}

// TestLunchDinnerAlternativesNoSalads pins the lunch/dinner pools through
// the service: no salads, soups only at lunch.
func TestLunchDinnerAlternativesNoSalads(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.ingredient(t, "говядина", "meat_fish", nil, "beef", false)
	ten := 10
	lines := []genLine{{Ing: "говядина", Raw: "говядина 300 г"}}
	f.recipe(t, "salad", genRecipeOpts{Title: "Винегрет", Dish: "salad", Protein: "none", Rating: 5.0, Views: 900, TotalMin: &ten, Equip: []string{"stove"}, Lines: lines, Key: "винегрет:x1"})
	f.recipe(t, "soup", genRecipeOpts{Title: "Борщ", Dish: "soup", Protein: "beef", Rating: 4.0, Views: 800, TotalMin: &ten, Equip: []string{"stove"}, Lines: lines, Key: "борщ:x2"})
	f.recipe(t, "main", genRecipeOpts{Title: "Жаркое", Dish: "main", Protein: "chicken", Rating: 4.1, Views: 700, TotalMin: &ten, Equip: []string{"stove"}, Lines: lines, Key: "жаркое:x3"})
	f.recipe(t, "stew", genRecipeOpts{Title: "Рагу", Dish: "stew", Protein: "pork", Rating: 4.2, Views: 600, TotalMin: &ten, Equip: []string{"stove"}, Lines: lines, Key: "рагу:x4"})
	f.meals(t, []string{"lunch", "dinner"}, []string{"lunch", "dinner"})
	ctx := context.Background()
	idsOf := func(slot string) map[string]bool {
		alts, err := f.svc.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", slot, seed64(41))
		if err != nil {
			t.Fatalf("SlotAlternatives %s: %v", slot, err)
		}
		ids := map[string]bool{}
		for _, a := range alts.Items {
			ids[a.RecipeID] = true
		}
		return ids
	}
	lunch := idsOf("lunch")
	if lunch[f.recipes["salad"]] {
		t.Error("salad offered at lunch")
	}
	for _, key := range []string{"soup", "main", "stew"} {
		if !lunch[f.recipes[key]] {
			t.Errorf("lunch alternatives miss %s", key)
		}
	}
	dinner := idsOf("dinner")
	if dinner[f.recipes["salad"]] {
		t.Error("salad offered at dinner")
	}
	if dinner[f.recipes["soup"]] {
		t.Error("soup offered at dinner")
	}
	for _, key := range []string{"main", "stew"} {
		if !dinner[f.recipes[key]] {
			t.Errorf("dinner alternatives miss %s", key)
		}
	}
}

// TestSuggestPoolQueryBreakfastFilter pins the SQL pool cut for breakfast:
// behind 2005 higher-rated non-sandwich snacks, the quick porridge, the
// rubric sandwich and the favourite with unknown time still reach the
// best-2000 pool, while the long porridge and the snacks do not.
func TestSuggestPoolQueryBreakfastFilter(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	f.ingredient(t, "молоко", "dairy", nil, "none", false)
	ten, fifteen, sixty := 10, 15, 60
	lines := []genLine{{Ing: "молоко", Raw: "молоко 200 мл"}}
	f.recipe(t, "quick-porridge", genRecipeOpts{Title: "Каша быстрая", Dish: "porridge", Protein: "none", Rating: 1.0, Views: 10, TotalMin: &fifteen, Equip: []string{"stove"}, Lines: lines, Key: "каша быстрая:pool"})
	f.recipe(t, "sandwich", genRecipeOpts{Title: "Запечённый батон с сыром", Dish: "snack", Protein: "none", Rating: 1.1, Views: 11, TotalMin: &ten, Rubrics: []string{"Закуски", "Бутерброды"}, Equip: []string{"stove"}, Lines: lines, Key: "батон сыр:pool"})
	f.recipe(t, "long-porridge", genRecipeOpts{Title: "Каша долгая", Dish: "porridge", Protein: "none", Rating: 4.9, Views: 900, TotalMin: &sixty, Equip: []string{"stove"}, Lines: lines, Key: "каша долгая:pool"})
	f.recipe(t, "fav-unknown", genRecipeOpts{Title: "Омлет домашний", Dish: "breakfast", Protein: "egg", Rating: 1.2, Views: 12, Equip: []string{"stove"}, Lines: lines, Key: "омлет домашний:pool"})
	// 2005 higher-rated non-sandwich snacks would fill a plain rating cut.
	f.exec(t, `INSERT INTO food_recipes (source, source_id, title, servings, total_min, dish_type, protein_kind, cuisine, course, labels, rating_bayes, rating_count, views, allergens, all_matched, source_rubrics)
		SELECT 'manual', 'bulkpool-' || g, 'Закуска номер ' || g, 4, 10, 'snack', 'none', 'russian', '{}', '{}', 5.0, 10, g, '{}', true, ARRAY['Закуски']
		FROM generate_series(1, 2005) AS g`)
	ctx := context.Background()
	if err := f.svc.SetFavorite(ctx, f.owner, f.space, f.recipes["fav-unknown"]); err != nil {
		t.Fatal(err)
	}
	wid, err := workspace.ParseID(f.space)
	if err != nil {
		t.Fatal(err)
	}
	maxMin := int32(20)
	rows, err := f.st.Queries().ListSuggestCandidates(ctx, db.ListSuggestCandidatesParams{
		WorkspaceID: wid, DishTypes: food.MealDishTypes[food.MealBreakfast],
		HasAllergy: false, Allergens: []string{}, NeverIds: []pgtype.UUID{},
		Equipment: []string{"stove", "oven", "blender", "mixer"},
		PoolLimit: 2000, MaxMin: &maxMin, SandwichOnly: true,
	})
	if err != nil {
		t.Fatalf("ListSuggestCandidates: %v", err)
	}
	ids := map[string]bool{}
	for _, r := range rows {
		ids[workspace.FormatID(r.ID)] = true
	}
	for _, key := range []string{"quick-porridge", "sandwich", "fav-unknown"} {
		if !ids[f.recipes[key]] {
			t.Errorf("pool misses %s behind the bulk snacks", key)
		}
	}
	if ids[f.recipes["long-porridge"]] {
		t.Error("pool includes the 60-minute porridge at a 20-minute breakfast cut")
	}
	if len(rows) >= 2000 {
		t.Errorf("pool returned %d rows, want the bulk snacks filtered out before the cut", len(rows))
	}
	for _, r := range rows {
		if r.DishType == "snack" && r.ID != mustUUID(t, f.recipes["sandwich"]) {
			t.Errorf("non-sandwich snack reached the pool: %s", r.Title)
		}
	}
}

func mustUUID(t testing.TB, s string) pgtype.UUID {
	t.Helper()
	id, err := workspace.ParseID(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func floatp(v float64) *float64 { return &v }

func dateOf(day string) (out pgtype.Date) {
	t, _ := time.Parse("2006-01-02", day)
	out.Time, out.Valid = t, true
	return out
}

// TestGenerateDinnerToLunch: with «ужин доедаем на обед» on, a generated week
// writes dinner cooks with the portions of two days and a leftover of the
// same dish in the next day's lunch; the leftover points at the dinner.
func TestGenerateDinnerToLunch(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC))
	f.baseWeek(t)
	on := true
	if _, err := f.svc.UpdatePrefs(context.Background(), f.owner, f.space, food.PrefsPatch{DinnerToLunch: &on}); err != nil {
		t.Fatal(err)
	}
	f.generate(t, food.GenerateEmpty, seed64(5))

	plan, err := f.svc.WeekPlan(context.Background(), f.owner, f.space, f.week())
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]food.PlanEntry{}
	for _, e := range plan.Entries {
		byID[e.ID] = e
	}
	carried := 0
	for _, e := range plan.Entries {
		if e.CookMode != food.CookModeLeftover || e.LeftoverOf == nil {
			continue
		}
		cook := byID[*e.LeftoverOf]
		if cook.Slot != "dinner" {
			continue // a lunch cook-ahead
		}
		carried++
		if e.Slot != "lunch" || cook.RecipeID == nil || e.RecipeID == nil || *cook.RecipeID != *e.RecipeID {
			t.Errorf("carryover %+v of %+v", e, cook)
		}
		want, _ := time.Parse("2006-01-02", cook.Day)
		if e.Day != want.AddDate(0, 0, 1).Format("2006-01-02") {
			t.Errorf("carryover day %s, cook day %s", e.Day, cook.Day)
		}
		if cook.Servings != 2*e.Servings {
			t.Errorf("cook servings %d, leftover %d", cook.Servings, e.Servings)
		}
	}
	if carried == 0 {
		t.Fatal("no dinner carryover generated")
	}

	// A new generation in mode all replaces the week without leaving
	// orphaned carryovers: every leftover still points at a cook.
	f.generate(t, food.GenerateAll, seed64(9))
	plan, err = f.svc.WeekPlan(context.Background(), f.owner, f.space, f.week())
	if err != nil {
		t.Fatal(err)
	}
	byID = map[string]food.PlanEntry{}
	for _, e := range plan.Entries {
		byID[e.ID] = e
	}
	for _, e := range plan.Entries {
		if e.CookMode == food.CookModeLeftover {
			if e.LeftoverOf == nil {
				t.Errorf("orphaned leftover %+v", e)
			} else if _, ok := byID[*e.LeftoverOf]; !ok {
				t.Errorf("leftover %+v points at a missing cook", e)
			}
		}
	}
}

// TestPlaceDinnerCarryover: a hand-placed dinner leaves a lunch leftover the
// next day with the pref on; an explicit leftover_days 0 and an occupied lunch
// suppress it, and Sunday never crosses into the next week.
func TestPlaceDinnerCarryover(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC))
	f.baseWeek(t)
	ctx := context.Background()
	on := true
	if _, err := f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{DinnerToLunch: &on}); err != nil {
		t.Fatal(err)
	}
	put := func(day, slot, recipe string, ahead *int) food.PlanEntry {
		t.Helper()
		e, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, day, slot, f.recipes[recipe], nil, nil, false, ahead)
		if err != nil {
			t.Fatalf("put %s %s: %v", day, slot, err)
		}
		return e
	}

	cook := put("2026-12-15", "dinner", "main-pork", nil)
	lunch := f.entryAt(t, "2026-12-16", "lunch")
	if lunch == nil || lunch.CookMode != food.CookModeLeftover || lunch.LeftoverOf == nil || *lunch.LeftoverOf != cook.ID {
		t.Fatalf("carryover lunch = %+v, cook = %+v", lunch, cook)
	}
	if cook.Servings != 2*lunch.Servings {
		t.Errorf("cook servings %d, leftover %d", cook.Servings, lunch.Servings)
	}

	zero := 0
	put("2026-12-17", "dinner", "main-beef", &zero)
	if e := f.entryAt(t, "2026-12-18", "lunch"); e != nil {
		t.Errorf("leftover_days 0 still carried over: %+v", e)
	}

	put("2026-12-19", "lunch", "soup-beef", nil)
	put("2026-12-18", "dinner", "main-pork", nil)
	if e := f.entryAt(t, "2026-12-19", "lunch"); e == nil || e.CookMode == food.CookModeLeftover {
		t.Errorf("an occupied lunch was overwritten: %+v", e)
	}

	put("2026-12-20", "dinner", "main-fish", nil) // Sunday: next day is next week
	next, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-21")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range next.Entries {
		if e.CookMode == food.CookModeLeftover {
			t.Errorf("leftover crossed into the next week: %+v", e)
		}
	}
}

// TestPutDinnerOnLunch: the button works without the pref, asks before it takes
// a lunch, and may cross into the next week.
func TestPutDinnerOnLunch(t *testing.T) {
	f := newGenFixture(t, time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC))
	f.baseWeek(t)
	ctx := context.Background()
	put := func(day, slot, recipe string, ahead *int) food.PlanEntry {
		t.Helper()
		e, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, day, slot, f.recipes[recipe], nil, nil, false, ahead)
		if err != nil {
			t.Fatalf("put %s %s: %v", day, slot, err)
		}
		return e
	}
	toLunch := func(day string, version, lunch *int) (food.PlanEntry, error) {
		return f.svc.PutDinnerOnLunch(ctx, f.owner, f.space, day, version, lunch)
	}

	dinner := put("2026-12-15", "dinner", "main-pork", nil)
	grown, err := toLunch("2026-12-15", &dinner.Version, nil)
	if err != nil {
		t.Fatal(err)
	}
	lunch := f.entryAt(t, "2026-12-16", "lunch")
	if lunch == nil || lunch.LeftoverOf == nil || *lunch.LeftoverOf != dinner.ID || lunch.Servings != dinner.Servings || grown.Servings != 2*dinner.Servings {
		t.Fatalf("lunch = %+v, dinner %d -> %d portions", lunch, dinner.Servings, grown.Servings)
	}
	// A second press changes nothing.
	if again, err := toLunch("2026-12-15", nil, nil); err != nil || again.Servings != grown.Servings {
		t.Fatalf("again = %+v, %v", again, err)
	}
	var conflict *food.PlanConflictError
	stale := grown.Version + 1
	if _, err := toLunch("2026-12-15", &stale, nil); !errors.As(err, &conflict) || conflict.Entry == nil || conflict.Entry.Slot != "dinner" {
		t.Fatalf("stale dinner: %v", err)
	}

	// Leftovers of the same meal keep their share: 2 days become 3.
	one := 1
	double := put("2026-12-17", "dinner", "main-beef", &one)
	taken := put("2026-12-18", "lunch", "soup-beef", nil)
	conflict = nil
	if _, err := toLunch("2026-12-17", nil, nil); !errors.As(err, &conflict) || conflict.Entry == nil || conflict.Entry.ID != taken.ID {
		t.Fatalf("an occupied lunch: %v", err)
	}
	if e := f.entryAt(t, "2026-12-18", "lunch"); e == nil || e.ID != taken.ID {
		t.Fatalf("the lunch was taken without asking: %+v", e)
	}
	tripled, err := toLunch("2026-12-17", nil, &taken.Version)
	if err != nil {
		t.Fatal(err)
	}
	if e := f.entryAt(t, "2026-12-18", "lunch"); e == nil || e.LeftoverOf == nil || *e.LeftoverOf != double.ID || 2*e.Servings != double.Servings || tripled.Servings != 3*e.Servings {
		t.Fatalf("replaced lunch = %+v, dinner %d -> %d portions", e, double.Servings, tripled.Servings)
	}

	// A leftover itself is not cooked, an empty dinner is unknown.
	var bad *food.ValidationError
	if _, err := toLunch("2026-12-18", nil, nil); !errors.As(err, &bad) {
		t.Fatalf("leftover dinner: %v", err)
	}
	if _, err := toLunch("2026-12-14", nil, nil); !errors.Is(err, food.ErrRowDeleted) {
		t.Fatalf("empty dinner: %v", err)
	}

	sunday := put("2026-12-20", "dinner", "main-fish", nil)
	if _, err := toLunch("2026-12-20", nil, nil); err != nil {
		t.Fatal(err)
	}
	next, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-21")
	if err != nil {
		t.Fatal(err)
	}
	if len(next.Entries) != 1 || next.Entries[0].LeftoverOf == nil || *next.Entries[0].LeftoverOf != sunday.ID {
		t.Fatalf("next week = %+v", next.Entries)
	}
}
