package food

import (
	"slices"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food/suggest"
)

func TestPruneSwapIDs(t *testing.T) {
	got := pruneSwapIDs([]string{"a", "", "b", "a", "cur", "c"}, "cur")
	if !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("pruneSwapIDs = %v, want [a b]", got)
	}
	if got := pruneSwapIDs(nil, "x"); len(got) != 0 {
		t.Fatalf("pruneSwapIDs(nil) = %v, want empty", got)
	}
}

func TestWithReplacedAhead(t *testing.T) {
	// The replaced dish comes first (swap back in one tap), the previous
	// options follow, the cap is PlanSwapOptionsCount.
	got := withReplacedAhead([]string{"x", "y"}, "old", "new")
	if !slices.Equal(got, []string{"old", "x"}) {
		t.Fatalf("withReplacedAhead = %v, want [old x]", got)
	}
	// Replacing by a dish that was itself an option removes it.
	got = withReplacedAhead([]string{"new", "y"}, "old", "new")
	if !slices.Equal(got, []string{"old", "y"}) {
		t.Fatalf("withReplacedAhead = %v, want [old y]", got)
	}
	// No replaced dish (empty slot filled): options just prune.
	got = withReplacedAhead([]string{"x"}, "", "new")
	if !slices.Equal(got, []string{"x"}) {
		t.Fatalf("withReplacedAhead = %v, want [x]", got)
	}
}

func TestSwapBackfillMissing(t *testing.T) {
	id := "recipe"
	entries := []PlanEntry{
		{Day: "2026-12-14", Slot: "breakfast", RecipeID: &id, Status: PlanPlanned},                          // missing
		{Day: "2026-12-14", Slot: "lunch", RecipeID: &id, Status: PlanPlanned, altIDs: []string{"x"}},       // has options
		{Day: "2026-12-14", Slot: "dinner", Status: PlanPlanned},                                            // empty slot
		{Day: "2026-12-15", Slot: "lunch", RecipeID: &id, Status: PlanPlanned},                              // same meal, missing
		{Day: "2026-12-15", Slot: "dinner", RecipeID: &id, Status: PlanPlanned, CookMode: CookModeLeftover}, // leftover
		{Day: "2026-12-15", Slot: MealSnack, RecipeID: &id, Status: PlanPlanned},                            // snack
	}
	missing, meals := swapBackfillMissing(entries)
	if !slices.Equal(missing, []int{0, 3}) {
		t.Fatalf("missing = %v, want [0 3]", missing)
	}
	if !slices.Equal(meals, []string{"breakfast", "lunch"}) {
		t.Fatalf("meals = %v, want [breakfast lunch]", meals)
	}
}

func TestSwapOptionsFromCandidates(t *testing.T) {
	day := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	cands := []suggest.Candidate{
		{ID: "cur", Group: "g-cur", Title: "Суп куриный", DishType: "soup", Protein: "chicken", RatingBayes: 4.5},
		{ID: "fish", Group: "g-fish", Title: "Рыба", DishType: "main", Protein: "fish", RatingBayes: 4.9},
		{ID: "beef", Group: "g-beef", Title: "Говядина", DishType: "main", Protein: "beef", RatingBayes: 4.8},
		{ID: "lentil", Group: "g-leg", Title: "Чечевица", DishType: "stew", Protein: "legume", RatingBayes: 3.0},
		{ID: "standing", Group: "g-stand", Title: "Уже в неделе", DishType: "main", Protein: "pork", RatingBayes: 5.0},
	}
	prefs := Prefs{WeekdayMaxMin: 60, WeekendMaxMin: 90, BreakfastMaxMin: 20}
	targets := []swapTarget{{day: day, slot: "lunch", recipeID: "cur"}}
	taken := map[string]bool{"g-cur": true, "g-stand": true}
	// The agent proposed a dish already standing in the week and the best
	// fish: the standing one drops out, the fish stays first, and the
	// deterministic fill adds a different protein (beef over lentil by
	// rating), never the standing dish or the current one.
	agent := map[swapKey][]string{{day: "2026-12-14", slot: "lunch"}: {"standing", "fish"}}
	out := swapOptionsFromCandidates(cands, nil, taken, targets, agent, prefs, 0, "", 7)
	got := out[swapKey{day: "2026-12-14", slot: "lunch"}]
	if !slices.Equal(got, []string{"fish", "beef"}) {
		t.Fatalf("swap options = %v, want [fish beef]", got)
	}
	// Without agent options the fill alone ranks, excluding the week.
	out = swapOptionsFromCandidates(cands, nil, taken, targets, nil, prefs, 0, "", 7)
	got = out[swapKey{day: "2026-12-14", slot: "lunch"}]
	if len(got) != PlanSwapOptionsCount || slices.Contains(got, "standing") || slices.Contains(got, "cur") {
		t.Fatalf("deterministic swap options = %v, want 2 options outside the week", got)
	}
	if got[0] == got[1] {
		t.Fatalf("swap options duplicate: %v", got)
	}
	byID := map[string]suggest.Candidate{}
	for _, c := range cands {
		byID[c.ID] = c
	}
	if byID[got[0]].Protein == byID[got[1]].Protein {
		t.Fatalf("swap options must prefer different proteins: %v (%s, %s)", got, byID[got[0]].Protein, byID[got[1]].Protein)
	}
}

func TestParseAgentReplyAlternatives(t *testing.T) {
	reply, err := parseAgentReply(`{"assignments":[{"day":"2026-12-14","slot":"lunch","recipe_id":"r1","alternatives":["r2","r3"]}],"need_more":false}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.Assignments) != 1 || !slices.Equal(reply.Assignments[0].Alternatives, []string{"r2", "r3"}) {
		t.Fatalf("reply = %+v, want two alternatives", reply)
	}
}
