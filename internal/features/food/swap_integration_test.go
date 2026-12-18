package food_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
)

func weekEntry(t *testing.T, f *planFixture, week, day, slot string) food.PlanEntry {
	t.Helper()
	plan, err := f.svc.WeekPlan(context.Background(), f.owner, f.space, week)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range plan.Entries {
		if e.Day == day && e.Slot == slot {
			return e
		}
	}
	t.Fatalf("no entry %s %s in week %s: %+v", day, slot, week, plan.Entries)
	return food.PlanEntry{}
}

// A hand-placed dish gets its ready-made options backfilled on read; the
// one-tap swap preserves portions and cook-ahead, puts the replaced dish
// first (swap back), and a stale version is plan_changed.
func TestSwapPlanSlotBackfillAndSwapBack(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	week := "2026-12-14"
	monday, tuesday := "2026-12-14", "2026-12-15"
	two := 2
	placed, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, monday, "lunch", f.recipes["borsch"], &two, nil, false, intp(1))
	if err != nil {
		t.Fatal(err)
	}
	if placed.CookMode != "cook" || placed.Servings != 4 {
		t.Fatalf("placed = %+v, want cook with 4 portions (2 days)", placed)
	}
	// Stored options are empty until the read backfills them. The backfill
	// runs in the background (a GET must stay fast), so the first read
	// returns at once without options and later ones carry them.
	first := weekEntry(t, f, week, monday, "lunch")
	if len(first.Alternatives) != 0 {
		t.Fatalf("first read blocked on the backfill, got options: %+v", first.Alternatives)
	}
	var entry food.PlanEntry
	for deadline := time.Now().Add(15 * time.Second); ; {
		entry = weekEntry(t, f, week, monday, "lunch")
		if len(entry.Alternatives) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("week read did not backfill swap options in the background")
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, a := range entry.Alternatives {
		if a.RecipeID == f.recipes["borsch"] {
			t.Fatalf("options contain the standing dish: %+v", entry.Alternatives)
		}
		if a.Title == "" {
			t.Fatalf("option without title: %+v", a)
		}
	}
	alt := entry.Alternatives[0]

	// Stale version: plan_changed with the fresh entry.
	_, err = f.svc.SwapPlanSlot(ctx, f.owner, f.space, monday, "lunch", alt.RecipeID, intp(entry.Version+9), false)
	var conflict *food.PlanConflictError
	if !errors.As(err, &conflict) || conflict.Code != food.CodePlanChanged {
		t.Fatalf("stale swap err = %v, want plan_changed", err)
	}

	swapped, err := f.svc.SwapPlanSlot(ctx, f.owner, f.space, monday, "lunch", alt.RecipeID, &entry.Version, false)
	if err != nil {
		t.Fatal(err)
	}
	if swapped.RecipeID == nil || *swapped.RecipeID != alt.RecipeID {
		t.Fatalf("swapped recipe = %v, want the alternative", swapped.RecipeID)
	}
	if swapped.Servings != 4 {
		t.Fatalf("swapped servings = %d, want cook-ahead preserved (4)", swapped.Servings)
	}
	if len(swapped.Alternatives) == 0 || swapped.Alternatives[0].RecipeID != f.recipes["borsch"] {
		t.Fatalf("replaced dish must be the first option: %+v", swapped.Alternatives)
	}
	// The leftover day follows the new dish.
	leftover := weekEntry(t, f, week, tuesday, "lunch")
	if leftover.RecipeID == nil || *leftover.RecipeID != alt.RecipeID || leftover.CookMode != "leftover" {
		t.Fatalf("leftover after swap = %+v, want the new dish as leftover", leftover)
	}
	if leftover.LeftoverOf == nil || *leftover.LeftoverOf != swapped.ID {
		t.Fatalf("leftover_of = %v, want the swapped entry %s", leftover.LeftoverOf, swapped.ID)
	}

	// Swap back in one tap.
	back, err := f.svc.SwapPlanSlot(ctx, f.owner, f.space, monday, "lunch", f.recipes["borsch"], &swapped.Version, false)
	if err != nil {
		t.Fatal(err)
	}
	if back.RecipeID == nil || *back.RecipeID != f.recipes["borsch"] {
		t.Fatalf("swap back recipe = %v, want borsch", back.RecipeID)
	}
	leftover = weekEntry(t, f, week, tuesday, "lunch")
	if leftover.RecipeID == nil || *leftover.RecipeID != f.recipes["borsch"] {
		t.Fatalf("leftover after swap back = %+v, want borsch", leftover)
	}
}

// A recipe outside the stored options is refused; an alternative that
// became unsafe is refused without allow_allergen and accepted with it.
func TestSwapPlanSlotRefusals(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	week := "2026-12-14"
	day := "2026-12-14"
	two := 2
	if _, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, day, "dinner", f.recipes["plov"], &two, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	entry := weekEntry(t, f, week, day, "dinner")
	// Not among the stored options (the standing dish itself).
	if _, err := f.svc.SwapPlanSlot(ctx, f.owner, f.space, day, "dinner", f.recipes["plov"], &entry.Version, false); err == nil {
		t.Fatal("swap to a non-option succeeded")
	}
	// Force the fish dish in as the only option, then make the space
	// allergic to fish.
	f.exec(t, `UPDATE food_plan_entries SET alternatives = jsonb_build_array($1::text) WHERE id = $2::uuid`,
		f.recipes["fish"], entry.ID)
	f.allergy(t, f.anna, "fish")
	_, err := f.svc.SwapPlanSlot(ctx, f.owner, f.space, day, "dinner", f.recipes["fish"], &entry.Version, false)
	var unsafe *food.UnsafeRecipeError
	if !errors.As(err, &unsafe) {
		t.Fatalf("unsafe swap err = %v, want UnsafeRecipeError", err)
	}
	swapped, err := f.svc.SwapPlanSlot(ctx, f.owner, f.space, day, "dinner", f.recipes["fish"], &entry.Version, true)
	if err != nil {
		t.Fatal(err)
	}
	if swapped.RecipeID == nil || *swapped.RecipeID != f.recipes["fish"] {
		t.Fatalf("allowed unsafe swap = %+v, want the fish dish", swapped)
	}
}

// Generation stores ready-made options for the filled slots: neither the
// standing dish nor another dish of the same week.
func TestGenerationStoresSwapOptions(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	week, friday := upcomingPlanDates()
	seed := int64(11)
	// One day scope: the tiny fixture pool is exhausted by a whole week, so
	// options only exist when other candidates remain outside the day.
	gen, err := f.svc.GeneratePlan(ctx, f.owner, f.space, food.GenerateInput{Week: week, Day: friday, Mode: food.GenerateEmpty, Seed: &seed})
	if err != nil {
		t.Fatal(err)
	}
	if len(gen.Entries) == 0 {
		t.Fatal("generation wrote no entries")
	}
	plan, err := f.svc.WeekPlan(ctx, f.owner, f.space, week)
	if err != nil {
		t.Fatal(err)
	}
	standing := map[string]bool{}
	for _, e := range plan.Entries {
		if e.RecipeID != nil {
			standing[*e.RecipeID] = true
		}
	}
	withOpts := 0
	for _, e := range plan.Entries {
		if e.CookMode == "leftover" || e.Status != "planned" || e.RecipeID == nil {
			continue
		}
		if len(e.Alternatives) > 0 {
			withOpts++
		}
		for _, a := range e.Alternatives {
			if a.RecipeID == *e.RecipeID {
				t.Fatalf("%s options contain the standing dish", e.Day)
			}
			if standing[a.RecipeID] {
				t.Fatalf("%s option %q already stands in the week", e.Day, a.Title)
			}
		}
	}
	if withOpts == 0 {
		t.Fatal("no generated entry carries swap options")
	}
}
