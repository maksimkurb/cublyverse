package food_test

import (
	"context"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
)

func TestQuickRecipeCreatesAndPlaces(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()
	svc := food.New(f.st, f.workspaces)

	// Monday of next week, so the slot is surely empty and valid.
	day := time.Now().AddDate(0, 0, 7)
	for day.Weekday() != time.Monday {
		day = day.AddDate(0, 0, 1)
	}
	d := day.Format("2006-01-02")

	// Recipe only, no slot.
	res, err := svc.QuickRecipe(ctx, f.owner, f.space, food.QuickRecipeInput{
		Title: "Макароны по-флотски", Ingredients: []string{"фарш 400 г", "макароны 300 г"},
	})
	if err != nil || res.RecipeID == "" || res.Placed {
		t.Fatalf("recipe only: %+v err=%v", res, err)
	}
	card, err := svc.RecipeCard(ctx, f.owner, f.space, res.RecipeID, nil)
	if err != nil || len(card.Ingredients) != 2 || len(card.Steps) != 0 {
		t.Fatalf("card: %+v err=%v", card, err)
	}

	// With a slot: placed.
	res, err = svc.QuickRecipe(ctx, f.owner, f.space, food.QuickRecipeInput{
		Title: "Борщ дедушкин", Ingredients: []string{"свекла 2 шт", "соль"}, Day: d, Slot: "lunch",
	})
	if err != nil || !res.Placed || res.PlaceError != "" {
		t.Fatalf("placed: %+v err=%v", res, err)
	}

	// Same slot again: the recipe is created, the slot is not overwritten.
	res, err = svc.QuickRecipe(ctx, f.owner, f.space, food.QuickRecipeInput{
		Title: "Другой борщ", Ingredients: []string{"свекла"}, Day: d, Slot: "lunch",
	})
	if err != nil || res.RecipeID == "" || res.Placed || res.PlaceError == "" {
		t.Fatalf("occupied: %+v err=%v", res, err)
	}

	// Day without slot and a bad slot fail before anything is created.
	if _, err := svc.QuickRecipe(ctx, f.owner, f.space, food.QuickRecipeInput{Title: "X", Ingredients: []string{"соль"}, Day: d}); err == nil {
		t.Error("day without slot accepted")
	}
	if _, err := svc.QuickRecipe(ctx, f.owner, f.space, food.QuickRecipeInput{Title: "X", Ingredients: []string{"соль"}, Day: d, Slot: "brunch"}); err == nil {
		t.Error("bad slot accepted")
	}
	// No ingredients: refused.
	if _, err := svc.QuickRecipe(ctx, f.owner, f.space, food.QuickRecipeInput{Title: "Пусто"}); err == nil {
		t.Error("no ingredients accepted")
	}
}
