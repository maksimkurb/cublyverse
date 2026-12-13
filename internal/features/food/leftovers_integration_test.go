package food_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
)

func (f *planFixture) putAhead(t *testing.T, day, slot, recipe string, servings, days *int) food.PlanEntry {
	t.Helper()
	e, err := f.svc.SetPlanSlot(context.Background(), f.owner, f.space, day, slot, f.recipes[recipe], servings, nil, false, days)
	if err != nil {
		t.Fatalf("put %s %s %s ahead: %v", day, slot, recipe, err)
	}
	return e
}

func intp(n int) *int { return &n }

// leftoverIDs lists the leftover days of a cooked entry in the week plan.
func (f *planFixture) leftoverIDs(t *testing.T, cook food.PlanEntry) []food.PlanEntry {
	t.Helper()
	plan, err := f.svc.WeekPlan(context.Background(), f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("WeekPlan: %v", err)
	}
	var out []food.PlanEntry
	for _, e := range plan.Entries {
		if e.LeftoverOf != nil && *e.LeftoverOf == cook.ID {
			out = append(out, e)
		}
	}
	return out
}

func TestLeftoversPlacement(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()

	cook := f.putAhead(t, "2026-12-14", "dinner", "borsch", nil, intp(2))
	if cook.CookMode != food.CookModeCook || cook.LeftoverOf != nil {
		t.Fatalf("cook = %+v, want a cooked dish without a link", cook)
	}
	// Default servings are the two members; the cooked dish keeps every day.
	if cook.Servings != 2*(1+2) {
		t.Errorf("cook servings = %d, want 6 for two members over three days", cook.Servings)
	}

	left := f.leftoverIDs(t, cook)
	if len(left) != 2 || left[0].Day != "2026-12-15" || left[1].Day != "2026-12-16" {
		t.Fatalf("leftovers = %+v, want Tue and Wed dinners", left)
	}
	for _, e := range left {
		if e.CookMode != food.CookModeLeftover || e.Slot != "dinner" || e.Title != "Борщ" {
			t.Errorf("leftover = %+v, want a Tue/Wed Борщ leftover", e)
		}
		if e.Servings != 2 {
			t.Errorf("leftover servings = %d, want one day of 2", e.Servings)
		}
		if e.RecipeID == nil || *e.RecipeID != f.recipes["borsch"] {
			t.Errorf("leftover recipe = %v, want the borscht", e.RecipeID)
		}
		if e.Status != food.PlanPlanned || e.Version != 1 {
			t.Errorf("leftover = %+v, want planned v1", e)
		}
	}
	if n := f.notify.count(food.NotifyPlan); n != 1 {
		t.Errorf("notifier got %d plan events, want one for the whole cook-ahead", n)
	}

	// The week lists the cooked dish and both leftovers.
	plan, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil || len(plan.Entries) != 3 {
		t.Fatalf("plan = %+v (%v), want three entries", plan, err)
	}
}

func TestLeftoversRejectTooMany(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()

	for _, n := range []int{4, 99, -1} {
		_, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["borsch"], nil, nil, false, intp(n))
		var invalid *food.ValidationError
		if !errors.As(err, &invalid) {
			t.Errorf("n=%d err = %v, want a ValidationError", n, err)
		}
	}
	plan, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil || len(plan.Entries) != 0 {
		t.Fatalf("plan = %+v (%v), want nothing placed after a refused put", plan, err)
	}
}

func TestLeftoversSkipOccupied(t *testing.T) {
	f := newPlanFixture(t)

	f.put(t, "2026-12-15", "dinner", "fish")
	cook := f.putAhead(t, "2026-12-14", "dinner", "borsch", nil, intp(2))

	left := f.leftoverIDs(t, cook)
	if len(left) != 2 || left[0].Day != "2026-12-16" || left[1].Day != "2026-12-17" {
		t.Fatalf("leftovers = %+v, want Wed and Thu (Tue is taken)", left)
	}
	if cook.Servings != 2*(1+2) {
		t.Errorf("cook servings = %d, want 6 for the two placed days", cook.Servings)
	}

	plan, err := f.svc.WeekPlan(context.Background(), f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("WeekPlan: %v", err)
	}
	for _, e := range plan.Entries {
		if e.Day == "2026-12-15" && (e.Title != "Треска запечённая" || e.CookMode != food.CookModeCook) {
			t.Errorf("entry = %+v, want the standing fish kept as a cooked dish", e)
		}
	}
}

func TestLeftoversWeekBoundary(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()
	// The week boundary is the week of the space: prove it under a
	// non-default time zone.
	f.exec(t, `INSERT INTO food_prefs (workspace_id, timezone) VALUES ($1, 'Pacific/Auckland')`, f.space)

	cook := f.putAhead(t, "2026-12-18", "dinner", "borsch", nil, intp(3))
	left := f.leftoverIDs(t, cook)
	if len(left) != 2 || left[0].Day != "2026-12-19" || left[1].Day != "2026-12-20" {
		t.Fatalf("leftovers = %+v, want Sat and Sun, never the next week", left)
	}
	if cook.Servings != 2*(1+2) {
		t.Errorf("cook servings = %d, want 6 for the two days that fit", cook.Servings)
	}

	sunday := f.putAhead(t, "2026-12-20", "lunch", "lentil", nil, intp(2))
	if len(f.leftoverIDs(t, sunday)) != 0 {
		t.Fatalf("leftovers of a Sunday dish = %+v, want none", f.leftoverIDs(t, sunday))
	}
	if sunday.Servings != 2 || sunday.CookMode != food.CookModeCook {
		t.Errorf("sunday = %+v, want a plain cooked dish for one day", sunday)
	}

	plan, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("WeekPlan: %v", err)
	}
	for _, e := range plan.Entries {
		if e.Day > "2026-12-20" {
			t.Errorf("entry = %+v, the cook-ahead spilled into next week", e)
		}
	}
}

func TestLeftoversServingsRescale(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()

	cook := f.putAhead(t, "2026-12-14", "dinner", "borsch", nil, intp(2))
	before := f.leftoverIDs(t, cook)
	if len(before) != 2 {
		t.Fatalf("leftovers = %+v, want two", before)
	}

	// Only the portions change: the leftovers stay linked and rescale in the
	// same transaction.
	v := cook.Version
	three := 3
	got, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["borsch"], &three, &v, false, nil)
	if err != nil {
		t.Fatalf("rescale: %v", err)
	}
	if got.Servings != 3*(1+2) || got.Version != 2 {
		t.Errorf("cook = %+v, want 9 portions v2", got)
	}
	after := f.leftoverIDs(t, got)
	if len(after) != 2 {
		t.Fatalf("leftovers = %+v, want the same two days", after)
	}
	for i, e := range after {
		if e.ID != before[i].ID || e.Servings != 3 || e.Version != 2 {
			t.Errorf("leftover = %+v, want the same row rescaled to 3 v2", e)
		}
		if e.LeftoverOf == nil || *e.LeftoverOf != got.ID {
			t.Errorf("leftover = %+v, want it still linked to the cook", e)
		}
	}
}

func TestLeftoversRebuildOnExplicitDays(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()

	cook := f.putAhead(t, "2026-12-14", "dinner", "borsch", nil, intp(2))
	v := cook.Version
	three := 3
	got, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["borsch"], &three, &v, false, intp(1))
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if got.Servings != 3*(1+1) {
		t.Errorf("cook servings = %d, want 6 for two days", got.Servings)
	}
	left := f.leftoverIDs(t, got)
	if len(left) != 1 || left[0].Day != "2026-12-15" || left[0].Servings != 3 {
		t.Fatalf("leftovers = %+v, want only Tue rescaled to 3", left)
	}

	// The dropped leftover is an ordinary dish now, with its old portions.
	plan, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("WeekPlan: %v", err)
	}
	var wed *food.PlanEntry
	for i := range plan.Entries {
		if plan.Entries[i].Day == "2026-12-16" {
			wed = &plan.Entries[i]
		}
	}
	if wed == nil || wed.CookMode != food.CookModeCook || wed.LeftoverOf != nil {
		t.Fatalf("wed = %+v, want an ordinary cooked dish", wed)
	}
	if wed.Servings != 2 || wed.Title != "Борщ" {
		t.Errorf("wed = %+v, want the old portions kept", wed)
	}
}

func TestLeftoversDeleteCookPromotes(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()

	cook := f.putAhead(t, "2026-12-14", "dinner", "borsch", nil, intp(2))
	v := cook.Version
	if err := f.svc.ClearPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", &v); err != nil {
		t.Fatalf("clear cook: %v", err)
	}

	plan, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil || len(plan.Entries) != 2 {
		t.Fatalf("plan = %+v (%v), want the two leftovers kept", plan, err)
	}
	for _, e := range plan.Entries {
		if e.CookMode != food.CookModeCook || e.LeftoverOf != nil {
			t.Errorf("entry = %+v, want an ordinary cooked dish", e)
		}
		if e.Servings != 2 || e.Title != "Борщ" || e.Status != food.PlanPlanned {
			t.Errorf("entry = %+v, want the portions, title and status kept", e)
		}
		if e.Version != 2 {
			t.Errorf("entry = %+v, want v2 after the promotion", e)
		}
	}
	if n := f.notify.count(food.NotifyPlan); n != 2 {
		t.Errorf("notifier got %d plan events, want put + clear", n)
	}
}

func TestLeftoversReplaceCookPromotes(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()

	cook := f.putAhead(t, "2026-12-14", "dinner", "borsch", nil, intp(1))
	v := cook.Version
	got, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["fish"], nil, &v, false, nil)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if got.Title != "Треска запечённая" || got.Servings != 2 || got.CookMode != food.CookModeCook {
		t.Errorf("entry = %+v, want a fresh cooked fish for one day", got)
	}
	if len(f.leftoverIDs(t, got)) != 0 {
		t.Fatalf("the new dish must not inherit the old leftovers")
	}

	plan, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("WeekPlan: %v", err)
	}
	var tue *food.PlanEntry
	for i := range plan.Entries {
		if plan.Entries[i].Day == "2026-12-15" {
			tue = &plan.Entries[i]
		}
	}
	if tue == nil || tue.CookMode != food.CookModeCook || tue.LeftoverOf != nil || tue.Title != "Борщ" {
		t.Fatalf("tue = %+v, want the leftover promoted to an ordinary Борщ", tue)
	}
}

func TestLeftoversDeleteSingleKeepsCook(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()

	cook := f.putAhead(t, "2026-12-14", "dinner", "borsch", nil, intp(2))
	left := f.leftoverIDs(t, cook)
	if len(left) != 2 {
		t.Fatalf("leftovers = %+v, want two", left)
	}
	lv := left[0].Version
	if err := f.svc.ClearPlanSlot(ctx, f.owner, f.space, left[0].Day, "dinner", &lv); err != nil {
		t.Fatalf("clear leftover: %v", err)
	}

	plan, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("WeekPlan: %v", err)
	}
	if len(plan.Entries) != 2 {
		t.Fatalf("plan = %+v, want the cook and the remaining leftover", plan)
	}
	for _, e := range plan.Entries {
		switch e.Day {
		case "2026-12-14":
			if e.Servings != 6 {
				t.Errorf("cook = %+v, want the cooked portions kept", e)
			}
		case "2026-12-16":
			if e.CookMode != food.CookModeLeftover || e.LeftoverOf == nil || *e.LeftoverOf != cook.ID {
				t.Errorf("entry = %+v, want Wed still linked to the cook", e)
			}
		default:
			t.Errorf("entry = %+v, unexpected day", e)
		}
	}
}

func TestLeftoversReplaceLeftoverDetaches(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()

	cook := f.putAhead(t, "2026-12-14", "dinner", "borsch", nil, intp(2))
	left := f.leftoverIDs(t, cook)
	lv := left[0].Version
	got, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, left[0].Day, "dinner", f.recipes["fish"], nil, &lv, false, nil)
	if err != nil {
		t.Fatalf("replace leftover: %v", err)
	}
	if got.CookMode != food.CookModeCook || got.LeftoverOf != nil || got.Title != "Треска запечённая" {
		t.Errorf("entry = %+v, want an ordinary fish dish", got)
	}

	plan, err := f.svc.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("WeekPlan: %v", err)
	}
	for _, e := range plan.Entries {
		if e.Day == "2026-12-14" && e.Servings != 6 {
			t.Errorf("cook = %+v, want the cooked portions kept", e)
		}
		if e.Day == "2026-12-16" && (e.CookMode != food.CookModeLeftover || e.LeftoverOf == nil || *e.LeftoverOf != cook.ID) {
			t.Errorf("entry = %+v, want Wed still linked to the cook", e)
		}
	}
}

func TestLeftoversConcurrentPut(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()

	const workers = 2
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
			e, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["borsch"], nil, nil, false, intp(1))
			results[i] = result{entry: e, err: err}
		}(i)
	}
	close(start)
	wg.Wait()

	var won, lost int
	for _, r := range results {
		if r.err == nil {
			won++
			if r.entry.Servings != 4 {
				t.Errorf("winner servings = %d, want 4 with one leftover", r.entry.Servings)
			}
		} else {
			lost++
			var conflict *food.PlanConflictError
			if !errors.As(r.err, &conflict) || conflict.Code != food.CodePlanChanged {
				t.Errorf("loser err = %v, want plan_changed", r.err)
			}
			if conflict.Entry == nil || conflict.Entry.Title != "Борщ" {
				t.Errorf("loser fresh entry = %+v, want the standing Борщ", conflict.Entry)
			}
		}
	}
	if won != 1 || lost != 1 {
		t.Fatalf("won=%d lost=%d, want exactly one winner", won, lost)
	}
	var winner food.PlanEntry
	for _, r := range results {
		if r.err == nil {
			winner = r.entry
		}
	}
	if len(f.leftoverIDs(t, winner)) != 1 {
		t.Errorf("winner %+v has no leftover, want one", winner)
	}
}
