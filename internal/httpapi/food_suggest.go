package httpapi

import (
	"context"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
)

// Week planner (F5-2): thin adapters over the food service.

func generationToAPI(g food.Generation) gen.FoodPlanGeneration {
	week, _ := time.Parse("2006-01-02", g.Week)
	entries := make([]gen.FoodPlanEntry, 0, len(g.Entries))
	for _, e := range g.Entries {
		entries = append(entries, planEntryToAPI(e))
	}
	reasons := make([]gen.FoodPlanSlotReason, 0, len(g.Reasons))
	for _, r := range g.Reasons {
		day, _ := time.Parse("2006-01-02", r.Day)
		reasons = append(reasons, gen.FoodPlanSlotReason{
			Day: openapi_types.Date{Time: day}, Slot: gen.FoodMeal(r.Slot),
			RecipeId: r.RecipeID, Reasons: append([]string{}, r.Reasons...),
		})
	}
	return gen.FoodPlanGeneration{
		Week: openapi_types.Date{Time: week}, Seed: g.Seed,
		Entries: entries, Reasons: reasons,
	}
}

func alternativeToAPI(a food.PlanAlternative) gen.FoodPlanAlternative {
	return gen.FoodPlanAlternative{
		RecipeId: a.RecipeID, Title: a.Title, TotalMin: a.TotalMin,
		Servings: a.Servings, DishType: a.DishType, ProteinKind: a.ProteinKind,
		Cuisine: a.Cuisine, Course: append([]string{}, a.Course...),
		Labels:      append([]string{}, a.Labels...),
		RatingBayes: a.RatingBayes, Views: a.Views,
		Photo:   a.Photo,
		Reasons: append([]string{}, a.Reasons...),
	}
}

// GenerateFoodPlan implements POST /api/v1/workspaces/{id}/food/plan/generate.
func (h *handlers) GenerateFoodPlan(ctx context.Context, request gen.GenerateFoodPlanRequestObject) (gen.GenerateFoodPlanResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GenerateFoodPlan401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.GenerateFoodPlan400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	b := request.Body
	out, err := h.deps.Food.GeneratePlan(ctx, principal, request.Id, food.GenerateInput{
		Week: b.Week.Format("2006-01-02"), Mode: string(b.Mode), Seed: b.Seed,
	})
	if err != nil {
		switch status, code, message, current := planFailure(err); status {
		case 400:
			return gen.GenerateFoodPlan400JSONResponse(errorPayload(code, message)), nil
		case 404:
			return gen.GenerateFoodPlan404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		case 409:
			return gen.GenerateFoodPlan409JSONResponse{ConflictJSONResponse: planConflict(code, message, current)}, nil
		}
		return nil, err
	}
	return gen.GenerateFoodPlan200JSONResponse(generationToAPI(out)), nil
}

// SuggestFoodPlanAlternatives implements POST /api/v1/workspaces/{id}/food/plan/{day}/{slot}/alternatives.
func (h *handlers) SuggestFoodPlanAlternatives(ctx context.Context, request gen.SuggestFoodPlanAlternativesRequestObject) (gen.SuggestFoodPlanAlternativesResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.SuggestFoodPlanAlternatives401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	var seed *int64
	if request.Body != nil {
		seed = request.Body.Seed
	}
	out, err := h.deps.Food.SlotAlternatives(ctx, principal, request.Id,
		request.Day.Format("2006-01-02"), string(request.Slot), seed)
	if err != nil {
		switch status, code, message, _ := planFailure(err); status {
		case 400:
			return gen.SuggestFoodPlanAlternatives400JSONResponse(errorPayload(code, message)), nil
		case 404:
			return gen.SuggestFoodPlanAlternatives404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	items := make([]gen.FoodPlanAlternative, 0, len(out.Items))
	for _, a := range out.Items {
		items = append(items, alternativeToAPI(a))
	}
	var entry *gen.FoodPlanEntry
	if out.Entry != nil {
		e := planEntryToAPI(*out.Entry)
		entry = &e
	}
	return gen.SuggestFoodPlanAlternatives200JSONResponse(gen.FoodPlanAlternatives{Entry: entry, Items: items}), nil
}
