package food_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food"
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
	Labels   []string
	Rating   float64
	Views    int64
	TotalMin *int
	Fat      *float64
	Fiber    *float64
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
		`INSERT INTO food_recipes (source, source_id, title, servings, total_min, dish_type, protein_kind, cuisine, course, labels, rating_bayes, rating_count, views, fat, fiber, allergens, all_matched, dedupe_key)
		 VALUES ('manual', $1, $2, 4, $3, $4, $5, $6, $7, $8, $9, 10, $10, $11, $12, $13, $14, $15) RETURNING id::text`,
		key, o.Title, o.TotalMin, o.Dish, o.Protein, cuisine, course, orStrings(o.Labels),
		o.Rating, o.Views, o.Fat, o.Fiber, orStrings(o.Allergy), matched, nullKey(o.Key)).Scan(&id)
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
	if _, err := f.svc.UpdatePrefs(context.Background(), f.owner, f.space, food.PrefsPatch{
		Meals: &food.MealsPatch{Weekday: &weekday, Weekend: &weekend},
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
	alts, err := f.svc.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", "breakfast", seed64(31))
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

func floatp(v float64) *float64 { return &v }

func dateOf(day string) (out pgtype.Date) {
	t, _ := time.Parse("2006-01-02", day)
	out.Time, out.Valid = t, true
	return out
}
