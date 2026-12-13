package food_test

import (
	"context"
	"errors"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
)

// TestNeverEatInflectionsAgree checks that the planner, the search filter,
// the plan PUT unsafe check and the card flag agree on inflected never-eat
// forms (DESIGN §4): a dish unsafe by text in one path is unsafe in all of
// them, and the «лук»/«лукум» neutralizer stays safe in all of them.
func TestNeverEatInflectionsAgree(t *testing.T) {
	f := newPlanFixture(t)
	ctx := context.Background()

	f.ingredient(t, "перец", "grocery", nil, "none", false)
	f.ingredient(t, "лук", "produce", nil, "none", false)
	f.recipe(t, "chicken-inflected", planRecipeOpts{
		Title: "Треска с курицей", Protein: "fish", Equipment: []string{"oven"},
		Lines: []planRecipeLine{{Ing: "треска", Raw: "треска и курицей 300 г"}},
	})
	f.recipe(t, "pepper-title", planRecipeOpts{
		Title: "Курица с перцем", Protein: "chicken", Equipment: []string{"oven"},
		Lines: []planRecipeLine{{Ing: "курица", Raw: "курица 500 г"}},
	})
	f.recipe(t, "onion-inflected", planRecipeOpts{
		Title: "Суп с луком", Protein: "none", Equipment: []string{"stove"},
		Lines: []planRecipeLine{{Ing: "треска", Raw: "треска и луком 100 г"}},
	})
	f.recipe(t, "lukoum", planRecipeOpts{
		Title: "Лукум", Protein: "none", Equipment: []string{"stove"},
		Lines: []planRecipeLine{{Ing: "треска", Raw: "лукум 100 г"}},
	})

	putDay := map[string]string{
		"chicken-inflected": "2026-12-14",
		"pepper-title":      "2026-12-15",
		"onion-inflected":   "2026-12-16",
		"lukoum":            "2026-12-17",
	}
	checkUnsafe := func(recipe string) {
		t.Helper()
		id := f.recipes[recipe]
		// Plan PUT refuses with 409 unsafe_recipe.
		_, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, putDay[recipe], "dinner", id, nil, nil, false, nil)
		var unsafe *food.UnsafeRecipeError
		if !errors.As(err, &unsafe) {
			t.Errorf("%s: SetPlanSlot err = %v, want unsafe_recipe", recipe, err)
		}
		// Card flags «небезопасно для X».
		card, err := f.svc.RecipeCard(ctx, f.owner, f.space, id, nil)
		if err != nil {
			t.Fatalf("%s: RecipeCard: %v", recipe, err)
		}
		if len(card.UnsafeFor) == 0 || card.Warning == nil {
			t.Errorf("%s: card unsafe_for = %+v warning %v, want a flag", recipe, card.UnsafeFor, card.Warning)
		}
		// Search hides it.
		list, err := f.svc.SearchRecipes(ctx, f.owner, f.space, food.SearchFilter{Limit: 50})
		if err != nil {
			t.Fatalf("%s: SearchRecipes: %v", recipe, err)
		}
		for _, it := range list.Items {
			if it.ID == id {
				t.Errorf("%s: search shows an unsafe recipe", recipe)
			}
		}
		// Planner alternatives exclude it.
		alts, err := f.svc.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", "dinner", nil)
		if err != nil {
			t.Fatalf("%s: SlotAlternatives: %v", recipe, err)
		}
		for _, a := range alts.Items {
			if a.RecipeID == id {
				t.Errorf("%s: planner alternatives include an unsafe recipe", recipe)
			}
		}
	}

	checkSafe := func(recipe string) {
		t.Helper()
		id := f.recipes[recipe]
		if _, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, putDay[recipe], "dinner", id, nil, nil, false, nil); err != nil {
			t.Errorf("%s: SetPlanSlot err = %v, want nil (safe)", recipe, err)
		}
		card, err := f.svc.RecipeCard(ctx, f.owner, f.space, id, nil)
		if err != nil {
			t.Fatalf("%s: RecipeCard: %v", recipe, err)
		}
		if len(card.UnsafeFor) != 0 {
			t.Errorf("%s: card unsafe_for = %+v, want none", recipe, card.UnsafeFor)
		}
	}

	// Never-eat chicken: the inflected raw line, title and id all flag.
	f.never(t, f.anna, "курица")
	checkUnsafe("chicken-inflected") // «курицей» by text (id is треска) + title
	checkUnsafe("pepper-title")      // by id (курица) + title «перцем» later

	// Never-eat pepper: the title-only «перцем» flags, the chicken dish stays safe.
	f.never(t, f.anna, "перец")
	checkUnsafe("pepper-title") // title «Курица с перцем»
	// chicken-inflected has no pepper in title or lines.
	checkSafe("chicken-inflected")

	// Never-eat onion: «луком» flags by text, «лукум» stays safe everywhere.
	f.never(t, f.anna, "лук")
	checkUnsafe("onion-inflected")
	checkSafe("lukoum")
}
