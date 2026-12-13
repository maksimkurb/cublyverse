package httpapi

import (
	"context"

	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
)

// SearchFoodIngredients implements GET /api/v1/workspaces/{id}/food/ingredients.
func (h *handlers) SearchFoodIngredients(ctx context.Context, request gen.SearchFoodIngredientsRequestObject) (gen.SearchFoodIngredientsResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.SearchFoodIngredients401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	query := ""
	if request.Params.Q != nil {
		query = *request.Params.Q
	}
	limit := 20
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if limit < 1 || limit > 50 {
		return gen.SearchFoodIngredients400JSONResponse(errorPayload(codeBadRequest, "Лимит — от 1 до 50.")), nil
	}
	refs, err := h.deps.Food.SearchIngredients(ctx, principal, request.Id, query, limit)
	if err != nil {
		if status, message := foodFailure(err); status != 0 {
			if status == 404 {
				return gen.SearchFoodIngredients404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
			}
			return nil, err
		}
		return nil, err
	}
	out := make(gen.SearchFoodIngredients200JSONResponse, 0, len(refs))
	for _, ref := range refs {
		item := gen.FoodIngredientRef{
			Id: ref.ID, Name: ref.Name, Aisle: ref.Aisle,
			DefaultQty: ref.DefaultQty, DefaultUnit: ref.DefaultUnit,
			Suggestions: make([]gen.FoodIngredientSuggestion, 0, len(ref.Suggestions)),
		}
		for _, chip := range ref.Suggestions {
			item.Suggestions = append(item.Suggestions, gen.FoodIngredientSuggestion{Qty: chip.Qty, Unit: chip.Unit})
		}
		out = append(out, item)
	}
	return out, nil
}
