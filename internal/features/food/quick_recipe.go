package food

import (
	"context"
	"errors"
	"strings"
)

// Quick recipe: a dish the family cooks from memory. The person names the dish
// and its ingredients (by voice, in chat or through MCP), the server stores an
// ordinary space recipe with no steps and, when a day and a meal are given,
// puts it into that plan slot. The recipe can be completed later in the
// recipe editor (steps, photo, time), so there is no separate draft kind.

// QuickRecipeInput is the quick recipe request. Day and Slot are optional
// together: without them the recipe is only created.
type QuickRecipeInput struct {
	Title        string
	Ingredients  []string
	Servings     *int
	Day          string
	Slot         string
	LeftoverDays *int
}

// QuickRecipeResult reports what was created and whether it was placed.
type QuickRecipeResult struct {
	RecipeID string
	Title    string
	// Placed is true when the recipe now stands in Day/Slot. When placing
	// failed (the slot is taken, an allergen) the recipe still exists and
	// PlaceError says why in Russian, so the caller can tell the person.
	Placed     bool
	PlaceError string
}

// QuickRecipe creates the recipe and, when asked, places it into the plan.
func (s *Service) QuickRecipe(ctx context.Context, userID, workspaceID string, in QuickRecipeInput) (QuickRecipeResult, error) {
	day, slot := strings.TrimSpace(in.Day), strings.TrimSpace(in.Slot)
	if (day == "") != (slot == "") {
		return QuickRecipeResult{}, invalid("Укажите и день, и приём пищи, либо ни одного из них.")
	}
	if day != "" {
		// Validate the target before anything is written.
		if _, err := parsePlanDay(day); err != nil {
			return QuickRecipeResult{}, err
		}
		if !validSlot(slot) {
			return QuickRecipeResult{}, invalid("Неизвестный приём пищи «%s».", slot)
		}
	}
	card, err := s.CreateOwnRecipe(ctx, userID, workspaceID, OwnRecipeInput{
		Title: in.Title, Servings: in.Servings, Ingredients: in.Ingredients,
	})
	if err != nil {
		return QuickRecipeResult{}, err
	}
	out := QuickRecipeResult{RecipeID: card.ID, Title: card.Title}
	if day == "" {
		return out, nil
	}
	if _, err := s.SetPlanSlot(ctx, userID, workspaceID, day, slot, card.ID, in.Servings, nil, false, in.LeftoverDays); err != nil {
		var conflict *PlanConflictError
		var unsafe *UnsafeRecipeError
		var invalidErr *ValidationError
		switch {
		case errors.As(err, &conflict):
			out.PlaceError = "В этом слоте уже стоит другое блюдо."
		case errors.As(err, &unsafe):
			out.PlaceError = "Блюдо небезопасно для кого-то из участников."
		case errors.As(err, &invalidErr):
			out.PlaceError = invalidErr.Message
		default:
			return out, err
		}
		return out, nil
	}
	out.Placed = true
	return out, nil
}
