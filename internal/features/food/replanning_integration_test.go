package food_test

import (
	"context"
	"errors"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
)

func f64p(v float64) *float64 { return &v }

func searchTitles(t *testing.T, f *planFixture, filter food.SearchFilter) []string {
	t.Helper()
	list, err := f.svc.SearchRecipes(context.Background(), f.owner, f.space, filter)
	if err != nil {
		t.Fatal(err)
	}
	titles := make([]string, 0, len(list.Items))
	for _, it := range list.Items {
		titles = append(titles, it.Title)
	}
	return titles
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Criteria search for the agent: dish type, include/exclude products and
// per-portion nutrition bounds all filter the catalogue.
func TestSearchRecipesCriteria(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	// Give the borsch known fiber for the bounds checks.
	f.exec(t, `UPDATE food_recipes SET fiber = 8 WHERE id = $1::uuid`, f.recipes["borsch"])

	// Include a product: only the borsch carries matched chicken lines and
	// stove equipment.
	got := searchTitles(t, f, food.SearchFilter{IncludeIngredients: []string{"курица"}})
	if !containsStr(got, "Борщ") {
		t.Fatalf("include курица = %v, want Борщ among them", got)
	}
	for _, title := range []string{"Треска запечённая", "Треска с курицей"} {
		if containsStr(got, title) {
			t.Fatalf("include курица = %v, must not contain %q", got, title)
		}
	}

	// Exclude a product.
	got = searchTitles(t, f, food.SearchFilter{ExcludeIngredients: []string{"треска"}})
	for _, title := range []string{"Треска запечённая", "Треска с курицей"} {
		if containsStr(got, title) {
			t.Fatalf("exclude треска = %v, must not contain %q", got, title)
		}
	}
	if !containsStr(got, "Борщ") {
		t.Fatalf("exclude треска = %v, want Борщ kept", got)
	}

	// Dish type alone and combined with a meal (mismatch is an error).
	got = searchTitles(t, f, food.SearchFilter{DishType: "main"})
	if len(got) == 0 {
		t.Fatal("dish_type=main returned nothing")
	}
	if _, err := f.svc.SearchRecipes(ctx, f.owner, f.space, food.SearchFilter{Meal: "lunch", DishType: "porridge"}); err == nil {
		t.Fatal("meal=lunch with dish_type=porridge succeeded, want error")
	}

	// Nutrition bounds: unknown fiber never passes a bound.
	got = searchTitles(t, f, food.SearchFilter{FiberMin: f64p(5)})
	if !containsStr(got, "Борщ") {
		t.Fatalf("fiber_min=5 = %v, want Борщ", got)
	}
	got = searchTitles(t, f, food.SearchFilter{FiberMax: f64p(5)})
	if containsStr(got, "Борщ") {
		t.Fatalf("fiber_max=5 = %v, must not contain Борщ (fiber 8)", got)
	}
	if _, err := f.svc.SearchRecipes(ctx, f.owner, f.space, food.SearchFilter{FiberMin: f64p(9), FiberMax: f64p(1)}); err == nil {
		t.Fatal("inverted fiber bounds succeeded, want error")
	}
}

// The regenerate-day handle builds a pending proposal of plan.set ops for
// the day (nothing written before apply), the apply writes them, and a
// slot changed in between fails with plan_changed.
func TestProposeRegenerateDay(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	monday, friday := upcomingPlanDates()
	f.put(t, friday, "lunch", "borsch")

	proposal, err := f.svc.ProposeRegenerateDay(ctx, f.owner, f.space, friday, "voice", nil)
	if err != nil {
		t.Fatal(err)
	}
	if proposal.Status != "pending" || len(proposal.Ops) == 0 {
		t.Fatalf("proposal = %+v, want pending with ops", proposal)
	}
	for _, op := range proposal.Ops {
		if op.Op != food.OpPlanSet || op.Day == nil || *op.Day != friday || op.RecipeID == nil {
			t.Fatalf("regen op = %+v, want plan.set for %s", op, friday)
		}
	}
	// Nothing is written before the person accepts.
	plan, err := f.svc.WeekPlan(ctx, f.owner, f.space, monday)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range plan.Entries {
		if e.Day == friday && e.Slot == "dinner" {
			t.Fatalf("dinner was written before apply: %+v", e)
		}
	}

	applied, err := f.svc.ApplyProposal(ctx, f.owner, f.space, proposal.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if applied.Status != "applied" {
		t.Fatalf("applied = %+v, want applied", applied)
	}
	plan, err = f.svc.WeekPlan(ctx, f.owner, f.space, monday)
	if err != nil {
		t.Fatal(err)
	}
	bySlot := map[string]food.PlanEntry{}
	for _, e := range plan.Entries {
		bySlot[e.Slot] = e
	}
	for _, op := range proposal.Ops {
		e, ok := bySlot[*op.Slot]
		if !ok || e.RecipeID == nil || *e.RecipeID != *op.RecipeID {
			t.Fatalf("after apply slot %s = %+v, want recipe %s", *op.Slot, e, *op.RecipeID)
		}
	}
}

func TestProposeRegenerateDayStale(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	monday, friday := upcomingPlanDates()
	f.put(t, friday, "dinner", "plov")

	proposal, err := f.svc.ProposeRegenerateDay(ctx, f.owner, f.space, friday, "voice", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Change a slot the proposal sets after the proposal was built.
	changed := false
	for _, op := range proposal.Ops {
		if op.Slot != nil && *op.Slot == "dinner" {
			entry := weekEntry(t, f, monday, friday, "dinner")
			if _, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, friday, "dinner", f.recipes["borsch"], nil, &entry.Version, false, nil); err != nil {
				t.Fatal(err)
			}
			changed = true
		}
	}
	if !changed {
		t.Skip("dry run did not propose a dinner change in this fixture")
	}
	_, err = f.svc.ApplyProposal(ctx, f.owner, f.space, proposal.ID, nil)
	var cerr *food.ConflictError
	if !errors.As(err, &cerr) || cerr.Code != food.CodePlanChanged {
		t.Fatalf("stale regen apply err = %v, want plan_changed", err)
	}
}
