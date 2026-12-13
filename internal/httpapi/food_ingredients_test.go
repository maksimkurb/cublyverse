package httpapi

import (
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
)

// The settings pickers show names but write ids: both must survive the mapping.
func TestMemberPrefsToAPIKeepsIDsAndNames(t *testing.T) {
	got := memberPrefsToAPI(food.MemberPrefs{
		Allergens:          []string{"milk"},
		NeverIngredients:   []string{"beet-id"},
		DislikeIngredients: []string{"milk-id"},
		Never:              []food.IngredientRef{{ID: "beet-id", Name: "Свёкла", Aisle: "produce"}},
		Dislike:            []food.IngredientRef{{ID: "milk-id", Name: "Молоко", Aisle: "dairy"}},
	})
	if len(got.NeverIngredients) != 1 || got.NeverIngredients[0] != "beet-id" {
		t.Fatalf("never_ingredients = %v, want [beet-id]", got.NeverIngredients)
	}
	if len(got.Never) != 1 || got.Never[0].Name != "Свёкла" || got.Never[0].Aisle != "produce" {
		t.Fatalf("never = %+v, want Свёкла/produce", got.Never)
	}
	if len(got.Dislike) != 1 || got.Dislike[0].Id != "milk-id" || got.Dislike[0].Name != "Молоко" {
		t.Fatalf("dislike = %+v, want Молоко", got.Dislike)
	}
}

// The shared diets expose every member's lists by name; notes stay out.
func TestIngredientRefsToAPIMapsOrder(t *testing.T) {
	refs := []food.IngredientRef{
		{ID: "a", Name: "Свёкла", Aisle: "produce"},
		{ID: "b", Name: "Молоко", Aisle: "dairy"},
	}
	got := ingredientRefsToAPI(refs)
	if len(got) != 2 || got[0].Id != "a" || got[1].Name != "Молоко" {
		t.Fatalf("refs = %+v", got)
	}
	if got := ingredientRefsToAPI(nil); len(got) != 0 {
		t.Fatalf("nil refs = %+v, want empty", got)
	}
}
