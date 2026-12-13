package httpapi

import (
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
)

func TestGenerationToAPIKeepsNulls(t *testing.T) {
	got := generationToAPI(food.Generation{
		Week: "2026-12-14", Seed: 7,
		Entries: []food.PlanEntry{{
			ID: "e1", Day: "2026-12-14", Slot: "lunch", Title: "Борщ",
			Servings: 6, Status: food.PlanPlanned, Version: 1,
			CookMode: "cook", UnsafeFor: []food.UnsafeMember{}, MissingEquipment: []string{},
		}},
		Reasons: []food.SlotReason{
			{Day: "2026-12-14", Slot: "lunch", RecipeID: strp("r1"), Reasons: []string{"рейтинг ★4,5"}},
			{Day: "2026-12-15", Slot: "lunch", Reasons: []string{"нет подходящего блюда"}},
		},
	})
	if got.Week.Format("2006-01-02") != "2026-12-14" || got.Seed != 7 {
		t.Errorf("week/seed = %v/%d", got.Week, got.Seed)
	}
	if len(got.Entries) != 1 || len(got.Reasons) != 2 {
		t.Fatalf("entries/reasons = %d/%d, want 1/2", len(got.Entries), len(got.Reasons))
	}
	if got.Reasons[0].RecipeId == nil || *got.Reasons[0].RecipeId != "r1" {
		t.Errorf("first reason recipe = %v, want r1", got.Reasons[0].RecipeId)
	}
	if got.Reasons[1].RecipeId != nil {
		t.Errorf("empty slot reason recipe = %v, want null", got.Reasons[1].RecipeId)
	}
}

func strp(s string) *string { return &s }

func TestAlternativeToAPI(t *testing.T) {
	min := 45
	cuisine := "russian"
	got := alternativeToAPI(food.PlanAlternative{
		RecipeID: "r1", Title: "Борщ", TotalMin: &min, Servings: 2,
		DishType: "soup", ProteinKind: "beef", Cuisine: &cuisine,
		Course: []string{}, Labels: []string{"fiber_high"},
		RatingBayes: 4.5, Views: 100, Reasons: []string{"рейтинг ★4,5"},
	})
	if got.RecipeId != "r1" || got.Title != "Борщ" || got.TotalMin == nil || *got.TotalMin != 45 {
		t.Errorf("alternative = %+v", got)
	}
	if got.Cuisine == nil || *got.Cuisine != "russian" {
		t.Errorf("cuisine = %v", got.Cuisine)
	}
}
