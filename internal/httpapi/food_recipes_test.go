package httpapi

import (
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
)

func TestRecipeListToAPIKeepsNulls(t *testing.T) {
	share := 0.5
	list := food.RecipeList{
		Items: []food.RecipeSummary{{
			ID: "id", Title: "Борщ", Servings: 4, DishType: "soup", ProteinKind: "none",
			RatingCount: 10, Views: 100, RatingBayes: 4.5, Have: 1, HaveTotal: 2, HaveShare: &share,
			SourceCode: "povarenok", SourceName: "Поварёнок", VariantsCount: 2,
		}},
		HiddenByEquipment: 3,
		NextCursor:        "cursor",
	}
	got := recipeListToAPI(list)
	if len(got.Items) != 1 || got.HiddenByEquipment != 3 {
		t.Fatalf("list = %+v", got)
	}
	it := got.Items[0]
	if it.ImageUrl != nil || it.TotalMin != nil || it.Cuisine != nil || it.RatingValue != nil ||
		it.Likes != nil || it.Kcal != nil || it.SourceUrl != nil || it.HaveShare == nil {
		t.Fatalf("nulls = %+v", it)
	}
	if got.NextCursor == nil || *got.NextCursor != "cursor" {
		t.Fatalf("cursor = %+v", got.NextCursor)
	}
	if it.Course == nil || it.Labels == nil || it.Equipment == nil || it.MissingEquipment == nil {
		t.Fatalf("lists must be empty, not null: %+v", it)
	}
}

func TestRecipeCardToAPIHaveEnum(t *testing.T) {
	warning := "Небезопасно."
	stars := 5
	reason := "жирно"
	note := "too salty"
	card := food.RecipeCard{
		ID: "id", Title: "Борщ", Servings: 6, BaseServings: 4,
		DishType: "soup", ProteinKind: "none", RatingCount: 10, Views: 1, RatingBayes: 4,
		SourceCode: "manual", SourceName: "Свои рецепты",
		Ingredients: []food.RecipeCardIngredient{
			{Pos: 0, Raw: "свекла 450 г", Display: "450 г", Have: food.HaveYes},
			{Pos: 1, Raw: "что-то", Display: "что-то", Have: food.HaveNone},
		},
		Warning: &warning,
		UnsafeFor: []food.UnsafeMember{{UserID: "u", DisplayName: "Аня"}},
		MyStars: &stars, MyNeverSuggest: true, MyReason: &reason, MyNote: &note,
		Feedback: []food.MemberFeedback{{UserID: "u2", DisplayName: "Максим", Stars: &stars}},
		Favorite: true,
	}
	got := recipeCardToAPI(card)
	if len(got.Ingredients) != 2 {
		t.Fatalf("ingredients = %+v", got.Ingredients)
	}
	if got.Ingredients[0].Have != "have" || got.Ingredients[1].Have != "none" {
		t.Fatalf("have = %v %v", got.Ingredients[0].Have, got.Ingredients[1].Have)
	}
	if got.Warning == nil || len(got.UnsafeFor) != 1 {
		t.Fatalf("warning = %+v", got)
	}
	if got.MyStars == nil || *got.MyStars != 5 || !got.MyNeverSuggest ||
		got.MyReason == nil || *got.MyReason != "жирно" || got.MyNote == nil || !got.Favorite {
		t.Fatalf("own feedback = %+v", got)
	}
	if len(got.Feedback) != 1 || got.Feedback[0].UserId != "u2" ||
		got.Feedback[0].Stars == nil || *got.Feedback[0].Stars != 5 {
		t.Fatalf("member feedback = %+v", got.Feedback)
	}
}

func TestMyFeedbackToAPIKeepsNulls(t *testing.T) {
	got := myFeedbackToAPI(food.MyFeedback{})
	if got.Stars != nil || got.Reason != nil || got.Note != nil || got.NeverSuggest {
		t.Fatalf("feedback = %+v, want empty", got)
	}
	if out := foodInputOf(&gen.FoodFeedbackPut{}); out != (food.FeedbackInput{}) {
		t.Fatalf("empty body = %+v, want cleared", out)
	}
	never := true
	if out := foodInputOf(&gen.FoodFeedbackPut{NeverSuggest: &never}); !out.NeverSuggest {
		t.Fatalf("never_suggest = %+v, want kept", out)
	}
}
