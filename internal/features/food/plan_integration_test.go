package food_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// recNotifier records the kinds the service reports.
type recNotifier struct {
	mu    sync.Mutex
	kinds []string
}

func (n *recNotifier) Notify(_ context.Context, _, kind string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.kinds = append(n.kinds, kind)
	return nil
}

func (n *recNotifier) count(kind string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := 0
	for _, k := range n.kinds {
		if k == kind {
			out++
		}
	}
	return out
}

// upcomingPlanDates returns next week's Monday and Friday in the default
// food time zone so day-scoped proposals never depend on today's date.
func upcomingPlanDates() (monday, friday string) {
	loc, err := time.LoadLocation(food.DefaultTimezone)
	if err != nil {
		loc = time.UTC
	}
	now := time.Now().In(loc)
	delta := (int(time.Monday) - int(now.Weekday()) + 7) % 7
	if delta == 0 {
		delta = 7
	}
	m := now.AddDate(0, 0, delta)
	return m.Format("2006-01-02"), m.AddDate(0, 0, 4).Format("2006-01-02")
}

// planFixture is a space with two members and six recipes. Allergies are set
// per test, so the fixture leaves every diet empty.
type planFixture struct {
	*env
	svc     *food.Service
	notify  *recNotifier
	recipes map[string]string
	ings    map[string]string
	owner   string
	anna    string
	space   string
}

func newPlanFixture(t *testing.T) *planFixture {
	t.Helper()
	e := newEnv(t)
	e.seedReference(t)
	e.exec(t, `INSERT INTO food_aisles (code, name, sort) VALUES ('meat_fish', 'Мясо', 3), ('grocery', 'Бакалея', 4)`)
	e.exec(t, `INSERT INTO food_equipment (code, name, sort) VALUES
		('stove', 'Плита', 1), ('oven', 'Духовка', 2), ('blender', 'Блендер', 3),
		('mixer', 'Миксер', 4), ('multicooker', 'Мультиварка', 5)`)
	f := &planFixture{env: e, recipes: map[string]string{}, ings: map[string]string{}, notify: &recNotifier{}}
	f.svc = food.New(e.st, e.workspaces, food.WithNotifier(f.notify))
	f.ingredient(t, "курица", "meat_fish", nil, "chicken", false)
	f.ingredient(t, "молоко", "dairy", []string{"milk"}, "dairy", false)
	f.ingredient(t, "треска", "meat_fish", []string{"fish"}, "fish", false)
	f.ingredient(t, "чечевица", "grocery", nil, "legume", false)
	f.ingredient(t, "мука", "grocery", nil, "none", false)
	f.ingredient(t, "соль", "grocery", nil, "none", true)
	f.recipe(t, "borsch", planRecipeOpts{
		Title: "Борщ", Labels: []string{"fiber_high"}, Protein: "beef", Equipment: []string{"stove"},
		Lines: []planRecipeLine{{Ing: "курица", Raw: "курица 300 г"}},
	})
	f.recipe(t, "fish", planRecipeOpts{
		Title: "Треска запечённая", Labels: []string{"low_fat"}, Protein: "fish",
		Allergens: []string{"fish"}, Equipment: []string{"oven"},
		Lines: []planRecipeLine{{Ing: "треска", Raw: "треска 300 г"}},
	})
	f.recipe(t, "fish-chicken", planRecipeOpts{
		Title: "Треска с курицей", Protein: "fish", Allergens: []string{"fish"},
		Equipment: []string{"oven"},
		Lines:     []planRecipeLine{{Ing: "треска", Raw: "треска и курица 300 г"}},
	})
	f.recipe(t, "lentil", planRecipeOpts{
		Title: "Суп чечевичный", Protein: "legume", Equipment: []string{"stove"},
		Lines: []planRecipeLine{{Ing: "чечевица", Raw: "чечевица 200 г"}},
	})
	f.recipe(t, "porridge", planRecipeOpts{
		Title: "Молочная каша", Labels: []string{"low_fat"}, Allergens: []string{"milk"},
		Equipment: []string{"stove"},
		Lines:     []planRecipeLine{{Ing: "молоко", Raw: "молоко 500 мл"}},
	})
	f.recipe(t, "mystery", planRecipeOpts{
		Title: "Загадочный суп", AllMatched: pbool(false), Equipment: []string{"stove"},
		Lines: []planRecipeLine{{Raw: "что-то загадочное 100 г"}},
	})
	f.recipe(t, "plov", planRecipeOpts{
		Title: "Плов", Protein: "chicken", Equipment: []string{"multicooker"},
		Lines: []planRecipeLine{{Ing: "курица", Raw: "курица 500 г"}},
	})
	ctx := context.Background()
	f.owner = f.user(t, "owner-"+uniq(t))
	space, err := f.workspaces.Create(ctx, f.owner, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	f.space = space.ID
	f.anna = f.user(t, "anna-"+uniq(t))
	if err := f.workspaces.AddMember(ctx, f.owner, f.space, f.anna); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *planFixture) ingredient(t *testing.T, name, aisle string, allergens []string, protein string, staple bool) {
	t.Helper()
	var id string
	if allergens == nil {
		allergens = []string{}
	}
	err := f.st.Pool().QueryRow(context.Background(),
		`INSERT INTO food_ingredients (name, synonyms, aisle, allergens, protein_kind, staple) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id::text`,
		name, []string{name}, aisle, allergens, protein, staple).Scan(&id)
	if err != nil {
		t.Fatalf("insert ingredient %s: %v", name, err)
	}
	f.ings[name] = id
}

type planRecipeLine struct {
	Ing string
	Raw string
}

type planRecipeOpts struct {
	Title     string
	Labels    []string
	Protein   string
	Allergens []string
	Equipment []string
	Lines     []planRecipeLine
	// AllMatched defaults to true; set false for the mystery soup.
	AllMatched *bool
}

func (f *planFixture) recipe(t *testing.T, key string, o planRecipeOpts) {
	t.Helper()
	matched := true
	if o.AllMatched != nil {
		matched = *o.AllMatched
	}
	labels := o.Labels
	if labels == nil {
		labels = []string{}
	}
	allergens := o.Allergens
	if allergens == nil {
		allergens = []string{}
	}
	protein := o.Protein
	if protein == "" {
		protein = "none"
	}
	var id string
	err := f.st.Pool().QueryRow(context.Background(),
		`INSERT INTO food_recipes (source, source_id, title, servings, dish_type, protein_kind, labels, rating_bayes, rating_count, views, allergens, all_matched)
		 VALUES ('manual', $1, $2, 4, 'main', $3, $4, 4.0, 10, 100, $5, $6) RETURNING id::text`,
		key, o.Title, protein, labels, allergens, matched).Scan(&id)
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
	for _, code := range o.Equipment {
		f.exec(t, `INSERT INTO food_recipe_equipment (recipe_id, equipment_code) VALUES ($1::uuid, $2)`, id, code)
	}
}

func (f *planFixture) allergy(t *testing.T, user string, allergens ...string) {
	t.Helper()
	if _, err := f.svc.UpdateMemberPrefs(context.Background(), user, f.space,
		food.MemberPrefsPatch{Allergens: &allergens}); err != nil {
		t.Fatalf("set allergy: %v", err)
	}
}

func (f *planFixture) never(t *testing.T, user, ing string) {
	t.Helper()
	ids := []string{f.ings[ing]}
	if _, err := f.svc.UpdateMemberPrefs(context.Background(), user, f.space,
		food.MemberPrefsPatch{NeverIngredients: &ids}); err != nil {
		t.Fatalf("set never eat: %v", err)
	}
}

func (f *planFixture) put(t *testing.T, day, slot, recipe string) food.PlanEntry {
	t.Helper()
	e, err := f.svc.SetPlanSlot(context.Background(), f.owner, f.space, day, slot, f.recipes[recipe], nil, nil, false, nil)
	if err != nil {
		t.Fatalf("put %s %s %s: %v", day, slot, recipe, err)
	}
	return e
}

func planConflict(t *testing.T, err error) *food.PlanConflictError {
	t.Helper()
	var conflict *food.PlanConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %v, want a plan conflict", err)
	}
	if conflict.Code != food.CodePlanChanged {
		t.Fatalf("conflict code = %q, want %q", conflict.Code, food.CodePlanChanged)
	}
	return conflict
}

func TestPlanPutAndRead(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()

	got := f.put(t, "2026-12-14", "dinner", "borsch")
	if got.Title != "Борщ" || got.Day != "2026-12-14" || got.Slot != "dinner" {
		t.Errorf("entry = %+v, want Борщ on 2026-12-14 dinner", got)
	}
	if got.Servings != 2 {
		t.Errorf("servings = %d, want the member count 2", got.Servings)
	}
	if got.Version != 1 || got.Status != food.PlanPlanned {
		t.Errorf("entry = %+v, want version 1 planned", got)
	}
	if got.RecipeID == nil || *got.RecipeID != f.recipes["borsch"] {
		t.Errorf("recipe = %v, want %s", got.RecipeID, f.recipes["borsch"])
	}
	if len(got.UnsafeFor) != 0 || len(got.MissingEquipment) != 0 || got.Warning != nil || got.OffSchedule {
		t.Errorf("entry = %+v, want no flags on a safe equipped dish", got)
	}

	plan, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("WeekPlan: %v", err)
	}
	if plan.Week != "2026-12-14" || len(plan.Entries) != 1 {
		t.Fatalf("plan = %+v, want one entry in week 2026-12-14", plan)
	}
	if plan.Summary.Total != 1 || plan.Summary.FiberHigh != 1 || plan.Summary.LowFat != 0 || plan.Summary.Fish != 0 || plan.Summary.Legume != 0 {
		t.Errorf("summary = %+v, want total 1 with fibre", plan.Summary)
	}
	if f.notify.count(food.NotifyPlan) != 1 {
		t.Errorf("notifier got %d plan events, want 1", f.notify.count(food.NotifyPlan))
	}
}

func TestPlanOccupiedSlotNeedsVersion(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	f.put(t, "2026-12-14", "dinner", "borsch")

	_, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["fish"], nil, nil, false, nil)
	conflict := planConflict(t, err)
	if conflict.Entry == nil || conflict.Entry.Title != "Борщ" || conflict.Entry.Version != 1 {
		t.Fatalf("fresh entry = %+v, want the standing Борщ v1", conflict.Entry)
	}

	v := 1
	e, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["fish"], nil, &v, false, nil)
	if err != nil {
		t.Fatalf("replace with version: %v", err)
	}
	if e.Title != "Треска запечённая" || e.Version != 2 {
		t.Errorf("entry = %+v, want Треска v2", e)
	}

	stale := 1
	_, err = f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["lentil"], nil, &stale, false, nil)
	conflict = planConflict(t, err)
	if conflict.Entry == nil || conflict.Entry.Title != "Треска запечённая" || conflict.Entry.Version != 2 {
		t.Fatalf("fresh entry = %+v, want Треска v2", conflict.Entry)
	}
}

func TestPlanConcurrentEditConflicts(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	f.put(t, "2026-12-14", "dinner", "borsch")

	const workers = 2
	recipes := []string{"fish", "lentil"}
	type result struct {
		entry food.PlanEntry
		err   error
	}
	results := make([]result, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			v := 1
			e, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes[recipes[i]], nil, &v, false, nil)
			results[i] = result{entry: e, err: err}
		}(i)
	}
	close(start)
	wg.Wait()

	var won, lost int
	var winner string
	for _, r := range results {
		if r.err == nil {
			won++
			winner = r.entry.Title
			if r.entry.Version != 2 {
				t.Errorf("winner version = %d, want 2", r.entry.Version)
			}
		} else {
			lost++
			conflict := planConflict(t, r.err)
			if conflict.Entry == nil || conflict.Entry.Version != 2 {
				t.Errorf("loser fresh entry = %+v, want v2 of the winner", conflict.Entry)
			}
		}
	}
	if won != 1 || lost != 1 {
		t.Fatalf("won=%d lost=%d, want exactly one winner", won, lost)
	}
	for _, r := range results {
		if r.err != nil {
			var conflict *food.PlanConflictError
			errors.As(r.err, &conflict)
			if conflict.Entry.Title != winner {
				t.Errorf("loser sees %q, winner put %q", conflict.Entry.Title, winner)
			}
		}
	}
}

func TestPlanWeekMustBeMonday(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()

	if _, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-15"); err == nil {
		t.Error("a Tuesday week was accepted")
	} else {
		var invalid *food.ValidationError
		if !errors.As(err, &invalid) {
			t.Errorf("err = %v, want a ValidationError", err)
		}
	}
	if _, err := f.svc.PlanComments(ctx, f.owner, f.space, "2026-12-15"); err == nil {
		t.Error("a Tuesday comment week was accepted")
	}
}

func TestPlanUnsafeRequiresAllow(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	f.allergy(t, f.anna, "milk")

	_, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["porridge"], nil, nil, false, nil)
	var unsafe *food.UnsafeRecipeError
	if !errors.As(err, &unsafe) {
		t.Fatalf("err = %v, want an unsafe refusal", err)
	}
	if len(unsafe.Members) != 1 || unsafe.Members[0].UserID != f.anna {
		t.Fatalf("unsafe members = %+v, want anna", unsafe.Members)
	}

	// The slot is still empty after the refusal.
	plan, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil || len(plan.Entries) != 0 {
		t.Fatalf("plan = %+v (%v), want no entries after a refused put", plan, err)
	}

	e, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["porridge"], nil, nil, true, nil)
	if err != nil {
		t.Fatalf("put with allow_allergen: %v", err)
	}
	if len(e.UnsafeFor) != 1 || e.UnsafeFor[0].UserID != f.anna {
		t.Errorf("unsafe_for = %+v, want anna", e.UnsafeFor)
	}
	if e.Warning == nil || !strings.Contains(*e.Warning, "Небезопасно") {
		t.Errorf("warning = %v, want an unsafe note", e.Warning)
	}

	// An unrecognised ingredient is unsafe while somebody has an allergy.
	_, err = f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-15", "dinner", f.recipes["mystery"], nil, nil, false, nil)
	if !errors.As(err, &unsafe) {
		t.Errorf("mystery err = %v, want an unsafe refusal", err)
	}
}

func TestPlanNewAllergyMarksStandingDish(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	f.put(t, "2026-12-14", "dinner", "porridge")

	plan, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil || len(plan.Entries) != 1 || len(plan.Entries[0].UnsafeFor) != 0 {
		t.Fatalf("plan = %+v (%v), want the safe porridge", plan, err)
	}

	f.allergy(t, f.anna, "milk")

	plan, err = f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("WeekPlan: %v", err)
	}
	if len(plan.Entries) != 1 {
		t.Fatalf("plan = %+v, want the standing entry kept", plan)
	}
	got := plan.Entries[0]
	if got.Title != "Молочная каша" || got.RecipeID == nil {
		t.Errorf("entry = %+v, want the standing dish kept", got)
	}
	if len(got.UnsafeFor) != 1 || got.UnsafeFor[0].UserID != f.anna {
		t.Errorf("unsafe_for = %+v, want anna", got.UnsafeFor)
	}
}

func TestPlanNeverEatMarksUnsafe(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	f.never(t, f.anna, "треска")

	// By id: треска is the matched ingredient.
	_, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["fish"], nil, nil, false, nil)
	var unsafe *food.UnsafeRecipeError
	if !errors.As(err, &unsafe) {
		t.Fatalf("fish err = %v, want an unsafe refusal", err)
	}

	// By raw text: the line is matched to треска but names курица.
	f.never(t, f.anna, "курица")
	_, err = f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["fish-chicken"], nil, nil, false, nil)
	if !errors.As(err, &unsafe) {
		t.Fatalf("fish-chicken err = %v, want an unsafe refusal by text", err)
	}

	// A dish without the product stays safe.
	f.never(t, f.anna, "мука")
	if _, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["lentil"], nil, nil, false, nil); err != nil {
		t.Fatalf("lentil without the product: %v", err)
	}
}

func TestPlanEntryNutritionPerPortion(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	owner, space := f.owner, f.space
	rid := f.recipes["borsch"]
	f.exec(t, `UPDATE food_recipes SET kcal = 210, protein = 12.5, fat = 8, carbs = 24 WHERE id = $1::uuid`, rid)
	if _, err := f.svc.SetPlanSlot(ctx, owner, space, "2026-12-14", "dinner", rid, nil, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	plan, err := f.svc.WeekPlan(ctx, owner, space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Entries) != 1 {
		t.Fatalf("entries = %+v, want one", plan.Entries)
	}
	e := plan.Entries[0]
	if e.Kcal == nil || *e.Kcal != 210 || e.Protein == nil || *e.Protein != 12.5 || e.Fat == nil || *e.Fat != 8 || e.Carbs == nil || *e.Carbs != 24 {
		t.Fatalf("nutrition = %v/%v/%v/%v, want 210/12.5/8/24", e.Kcal, e.Protein, e.Fat, e.Carbs)
	}
}

func TestPlanSummaryCounts(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	f.put(t, "2026-12-14", "dinner", "borsch")  // fibre
	f.put(t, "2026-12-15", "lunch", "fish")     // low fat + fish, then cooked
	f.put(t, "2026-12-16", "dinner", "lentil")  // legume
	f.put(t, "2026-12-17", "lunch", "porridge") // low fat, then skipped
	f.put(t, "2026-12-18", "dinner", "mystery") // no categories

	f.exec(t, `UPDATE food_plan_entries SET status = 'cooked' WHERE workspace_id = $1 AND day = '2026-12-15'`, f.space)
	f.exec(t, `UPDATE food_plan_entries SET status = 'skipped' WHERE workspace_id = $1 AND day = '2026-12-17'`, f.space)
	// Deleting the recipe keeps the entry with its title and no categories.
	f.exec(t, `DELETE FROM food_recipes WHERE id = $1::uuid`, f.recipes["borsch"])

	plan, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("WeekPlan: %v", err)
	}
	var kept *food.PlanEntry
	for i := range plan.Entries {
		if plan.Entries[i].Day == "2026-12-14" {
			kept = &plan.Entries[i]
		}
	}
	if kept == nil || kept.RecipeID != nil || kept.Title != "Борщ" {
		t.Fatalf("entries = %+v, want Борщ kept without a recipe", plan.Entries)
	}
	// Planned: Борщ (deleted recipe), lentil, mystery. Cooked and skipped
	// do not count.
	want := food.PlanSummary{Total: 3, FiberHigh: 0, LowFat: 0, Fish: 0, Legume: 1}
	if plan.Summary != want {
		t.Errorf("summary = %+v, want %+v", plan.Summary, want)
	}
}

func TestPlanOffSchedule(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	full := []string{"breakfast", "lunch", "dinner"}
	days := [][]string{{"breakfast"}, full, full, full, full, full, full}
	if _, err := f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{Meals: &food.MealsPatch{Days: &days}}); err != nil {
		t.Fatalf("narrow meals: %v", err)
	}

	lunch := f.put(t, "2026-12-14", "lunch", "lentil") // Monday, no longer scheduled
	if !lunch.OffSchedule {
		t.Errorf("lunch entry = %+v, want off_schedule", lunch)
	}
	breakfast := f.put(t, "2026-12-14", "breakfast", "borsch")
	if breakfast.OffSchedule {
		t.Errorf("breakfast entry = %+v, want scheduled", breakfast)
	}
	weekend := f.put(t, "2026-12-19", "dinner", "fish") // Saturday keeps dinners
	if weekend.OffSchedule {
		t.Errorf("weekend entry = %+v, want scheduled", weekend)
	}

	plan, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil || len(plan.Entries) != 3 {
		t.Fatalf("plan = %+v (%v), want every entry listed", plan, err)
	}
}

func TestPlanDefaultWeekInSpaceTimezone(t *testing.T) {
	f := newPlanFixture(t)
	f.exec(t, `INSERT INTO food_prefs (workspace_id, timezone) VALUES ($1, 'Pacific/Auckland')`, f.space)
	// Monday 2026-12-14 01:00 in Auckland, still Sunday in Moscow and UTC.
	pinned := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	auckland := food.New(f.st, f.workspaces, food.WithNotifier(f.notify),
		food.WithClock(func() time.Time { return pinned }))
	plan, err := auckland.WeekPlan(context.Background(), f.owner, f.space, "")
	if err != nil {
		t.Fatalf("WeekPlan: %v", err)
	}
	if plan.Week != "2026-12-14" {
		t.Errorf("week = %s, want the Auckland Monday 2026-12-14", plan.Week)
	}

	f.exec(t, `UPDATE food_prefs SET timezone = 'Europe/Moscow' WHERE workspace_id = $1`, f.space)
	moscow := food.New(f.st, f.workspaces, food.WithNotifier(f.notify),
		food.WithClock(func() time.Time { return pinned }))
	plan, err = moscow.WeekPlan(context.Background(), f.owner, f.space, "")
	if err != nil {
		t.Fatalf("WeekPlan: %v", err)
	}
	if plan.Week != "2026-12-07" {
		t.Errorf("week = %s, want the Moscow Monday 2026-12-07", plan.Week)
	}
}

func TestPlanEquipmentWarning(t *testing.T) {
	f := newPlanFixture(t)

	got := f.put(t, "2026-12-14", "dinner", "plov")
	if len(got.MissingEquipment) != 1 || got.MissingEquipment[0] != "multicooker" {
		t.Fatalf("missing = %v, want [multicooker]", got.MissingEquipment)
	}
	if got.Warning == nil || !strings.Contains(*got.Warning, "Нет посуды") {
		t.Fatalf("warning = %v, want a no-equipment note", got.Warning)
	}

	equip := []string{"stove", "oven", "blender", "mixer", "multicooker"}
	if _, err := f.svc.UpdatePrefs(context.Background(), f.owner, f.space,
		food.PrefsPatch{Equipment: &equip}); err != nil {
		t.Fatalf("add equipment: %v", err)
	}
	plan, err := f.svc.WeekPlan(context.Background(), f.owner, f.space, "2026-12-14")
	if err != nil || len(plan.Entries) != 1 {
		t.Fatalf("plan = %+v (%v)", plan, err)
	}
	if len(plan.Entries[0].MissingEquipment) != 0 || plan.Entries[0].Warning != nil {
		t.Errorf("entry = %+v, want no warning once equipped", plan.Entries[0])
	}
}

func TestPlanValidation(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	bad := func(err error) *food.ValidationError {
		t.Helper()
		var invalid *food.ValidationError
		if !errors.As(err, &invalid) {
			t.Fatalf("err = %v, want a ValidationError", err)
		}
		return invalid
	}

	servings := 0
	_, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["borsch"], &servings, nil, false, nil)
	bad(err)
	many := 25
	_, err = f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["borsch"], &many, nil, false, nil)
	bad(err)
	_, err = f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-13-40", "dinner", f.recipes["borsch"], nil, nil, false, nil)
	bad(err)
	_, err = f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "brunch", f.recipes["borsch"], nil, nil, false, nil)
	bad(err)
	if err := f.svc.ClearPlanSlot(ctx, f.owner, f.space, "2026-12-14", "brunch", nil); err == nil {
		t.Error("an unknown slot was accepted")
	} else {
		bad(err)
	}

	unknown := "00000000-0000-4000-8000-000000000000"
	_, err = f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", unknown, nil, nil, false, nil)
	if !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("unknown recipe err = %v, want ErrNotFound", err)
	}
	_, err = f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", "not-a-uuid", nil, nil, false, nil)
	if !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("malformed recipe err = %v, want ErrNotFound", err)
	}

	stock, err := f.workspaces.Create(ctx, f.owner, workspace.AppWarehouse, "Склад")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.WeekPlan(ctx, f.owner, stock.ID, "2026-12-14"); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("warehouse err = %v, want ErrNotFound", err)
	}
	stranger := f.user(t, "stranger-"+uniq(t))
	if _, err := f.svc.WeekPlan(ctx, stranger, f.space, "2026-12-14"); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("stranger err = %v, want ErrNotFound", err)
	}
}

func TestPlanClear(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	f.put(t, "2026-12-14", "dinner", "borsch")

	// Clearing an empty slot changes nothing.
	if err := f.svc.ClearPlanSlot(ctx, f.owner, f.space, "2026-12-15", "dinner", nil); err != nil {
		t.Fatalf("clear empty: %v", err)
	}

	stale := 999
	err := f.svc.ClearPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", &stale)
	conflict := planConflict(t, err)
	if conflict.Entry == nil || conflict.Entry.Title != "Борщ" {
		t.Fatalf("fresh entry = %+v, want the standing Борщ", conflict.Entry)
	}

	v := 1
	if err := f.svc.ClearPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", &v); err != nil {
		t.Fatalf("clear with version: %v", err)
	}
	plan, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil || len(plan.Entries) != 0 {
		t.Fatalf("plan = %+v (%v), want the slot empty", plan, err)
	}
	if n := f.notify.count(food.NotifyPlan); n != 2 {
		t.Errorf("notifier got %d plan events, want put + clear", n)
	}
}

func TestPlanComments(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()

	slot := "dinner"
	day, err := f.svc.AddPlanComment(ctx, f.owner, f.space, "2026-12-14", nil, "в пятницу что-нибудь побыстрее")
	if err != nil {
		t.Fatalf("add day comment: %v", err)
	}
	if day.Slot != nil || day.Author.UserID != f.owner || day.Author.DisplayName == "" {
		t.Errorf("comment = %+v, want a day comment by the owner", day)
	}
	pinned, err := f.svc.AddPlanComment(ctx, f.anna, f.space, "2026-12-14", &slot, "плов?")
	if err != nil {
		t.Fatalf("add slot comment: %v", err)
	}
	if pinned.Slot == nil || *pinned.Slot != "dinner" || pinned.Author.UserID != f.anna {
		t.Errorf("comment = %+v, want anna's dinner comment", pinned)
	}

	list, err := f.svc.PlanComments(ctx, f.owner, f.space, "2026-12-14")
	if err != nil || len(list) != 2 {
		t.Fatalf("comments = %+v (%v), want two", list, err)
	}
	if list[0].Text != "в пятницу что-нибудь побыстрее" || list[1].Text != "плов?" {
		t.Errorf("comments = %+v, want oldest first", list)
	}
	other, err := f.svc.AddPlanComment(ctx, f.owner, f.space, "2026-12-21", nil, "next week")
	if err != nil {
		t.Fatalf("add next week comment: %v", err)
	}
	_ = other
	list, err = f.svc.PlanComments(ctx, f.owner, f.space, "2026-12-14")
	if err != nil || len(list) != 2 {
		t.Fatalf("comments = %+v (%v), want the week to filter", list, err)
	}

	if err := f.svc.DeletePlanComment(ctx, f.owner, f.space, pinned.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := f.svc.DeletePlanComment(ctx, f.owner, f.space, pinned.ID); !errors.Is(err, food.ErrRowDeleted) {
		t.Errorf("second delete err = %v, want ErrRowDeleted", err)
	}
	if err := f.svc.DeletePlanComment(ctx, f.owner, f.space, "not-a-uuid"); err == nil {
		t.Error("a malformed id was accepted")
	}
	list, err = f.svc.PlanComments(ctx, f.owner, f.space, "2026-12-14")
	if err != nil || len(list) != 1 || list[0].ID != day.ID {
		t.Fatalf("comments = %+v (%v), want only the day comment left", list, err)
	}
	if n := f.notify.count(food.NotifyPlanComment); n != 4 {
		t.Errorf("notifier got %d comment events, want 3 adds + 1 delete", n)
	}
}

func TestPlanCommentValidation(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()

	if _, err := f.svc.AddPlanComment(ctx, f.owner, f.space, "2026-12-14", nil, "   "); err == nil {
		t.Error("an empty comment was accepted")
	}
	bad := "brunch"
	if _, err := f.svc.AddPlanComment(ctx, f.owner, f.space, "2026-12-14", &bad, "x"); err == nil {
		t.Error("an unknown slot was accepted")
	}
	if _, err := f.svc.AddPlanComment(ctx, f.owner, f.space, "2026-13-01", nil, "x"); err == nil {
		t.Error("a bad day was accepted")
	}
	long := strings.Repeat("я", food.MaxCommentRunes+1)
	if _, err := f.svc.AddPlanComment(ctx, f.owner, f.space, "2026-12-14", nil, long); err == nil {
		t.Error("a long comment was accepted")
	} else {
		var invalid *food.ValidationError
		if !errors.As(err, &invalid) {
			t.Errorf("err = %v, want a ValidationError", err)
		}
	}
	stranger := f.user(t, "stranger-"+uniq(t))
	if _, err := f.svc.PlanComments(ctx, stranger, f.space, "2026-12-14"); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("stranger err = %v, want ErrNotFound", err)
	}
}

// TestPlanReplaceResetsStatus pins the F5-1 side of the F6-4 contract: a
// replaced dish is planned again, and its version grows.
func TestPlanReplaceResetsStatus(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	f.put(t, "2026-12-14", "dinner", "borsch")
	f.exec(t, `UPDATE food_plan_entries SET status = 'cooked' WHERE workspace_id = $1`, f.space)

	v := 1
	got, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["fish"], nil, &v, false, nil)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if got.Status != food.PlanPlanned || got.Version != 2 {
		t.Errorf("entry = %+v, want planned v2", got)
	}
	var status string
	if err := f.st.Pool().QueryRow(ctx, `SELECT status FROM food_plan_entries WHERE workspace_id = $1`, f.space).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != food.PlanPlanned {
		t.Errorf("stored status = %s, want planned", status)
	}
}
