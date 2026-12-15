package httpapi

import (
	"context"
	"time"

	"github.com/google/uuid"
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
	out := gen.FoodPlanGeneration{
		Week: openapi_types.Date{Time: week}, Seed: g.Seed,
		Entries: entries, Reasons: reasons,
		AgentUsed: &g.AgentUsed, AgentRounds: &g.AgentRounds,
	}
	return out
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

// generationJobToAPI renders one async generation job.
func generationJobToAPI(j food.GenerationJob) gen.FoodGenerationJob {
	week, _ := time.Parse("2006-01-02", j.Week)
	id, _ := uuid.Parse(j.ID)
	return gen.FoodGenerationJob{
		JobId: id, Status: gen.FoodGenerationJobStatus(j.Status),
		Week: openapi_types.Date{Time: week}, Mode: gen.FoodGenerationJobMode(j.Mode),
		Stage: j.Stage, Progress: float32(j.Progress), Error: j.Error,
		AgentUsed: j.AgentUsed, AgentRounds: j.AgentRounds,
		CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt,
	}
}

// GenerateFoodPlan implements POST /api/v1/workspaces/{id}/food/plan/generate:
// starts the async job (or returns the running one) and answers 202.
func (h *handlers) GenerateFoodPlan(ctx context.Context, request gen.GenerateFoodPlanRequestObject) (gen.GenerateFoodPlanResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GenerateFoodPlan401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.GenerateFoodPlan400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	b := request.Body
	balance := ""
	if b.Balance != nil {
		balance = string(*b.Balance)
	}
	day := ""
	if b.Day != nil {
		day = b.Day.Format("2006-01-02")
	}
	job, _, err := h.deps.Food.StartGenerationJob(ctx, principal, request.Id, food.GenerateInput{
		Week: b.Week.Format("2006-01-02"), Mode: string(b.Mode), Seed: b.Seed, Balance: balance, Day: day,
	})
	if err != nil {
		switch status, code, message, _ := planFailure(err); status {
		case 400:
			return gen.GenerateFoodPlan400JSONResponse(errorPayload(code, message)), nil
		case 404:
			return gen.GenerateFoodPlan404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.GenerateFoodPlan202JSONResponse(generationJobToAPI(job)), nil
}

// GetFoodPlanGenerationJob implements GET /api/v1/workspaces/{id}/food/plan/generate/{job_id}.
func (h *handlers) GetFoodPlanGenerationJob(ctx context.Context, request gen.GetFoodPlanGenerationJobRequestObject) (gen.GetFoodPlanGenerationJobResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetFoodPlanGenerationJob401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	job, err := h.deps.Food.GenerationJobByID(ctx, principal, request.Id, request.JobId.String())
	if err != nil {
		if status, code, message, _ := planFailure(err); status == 404 {
			return gen.GetFoodPlanGenerationJob404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.GetFoodPlanGenerationJob200JSONResponse(generationJobToAPI(job)), nil
}

// GetCurrentFoodPlanGenerationJob implements GET /api/v1/workspaces/{id}/food/plan/generate/current.
func (h *handlers) GetCurrentFoodPlanGenerationJob(ctx context.Context, request gen.GetCurrentFoodPlanGenerationJobRequestObject) (gen.GetCurrentFoodPlanGenerationJobResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetCurrentFoodPlanGenerationJob401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	week := ""
	if request.Params.Week != nil {
		week = request.Params.Week.Format("2006-01-02")
	}
	job, err := h.deps.Food.CurrentGenerationJob(ctx, principal, request.Id, week)
	if err != nil {
		switch status, code, message, _ := planFailure(err); status {
		case 400:
			return gen.GetCurrentFoodPlanGenerationJob400JSONResponse(errorPayload(code, message)), nil
		case 404:
			return gen.GetCurrentFoodPlanGenerationJob404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.GetCurrentFoodPlanGenerationJob200JSONResponse(generationJobToAPI(job)), nil
}

// SuggestFoodPlanAlternatives implements POST /api/v1/workspaces/{id}/food/plan/{day}/{slot}/alternatives.
func (h *handlers) SuggestFoodPlanAlternatives(ctx context.Context, request gen.SuggestFoodPlanAlternativesRequestObject) (gen.SuggestFoodPlanAlternativesResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.SuggestFoodPlanAlternatives401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	var seed *int64
	limit := 0
	if request.Body != nil {
		seed = request.Body.Seed
		if request.Body.Limit != nil {
			limit = *request.Body.Limit
		}
	}
	out, err := h.deps.Food.SlotAlternativesWithLimit(ctx, principal, request.Id,
		request.Day.Format("2006-01-02"), string(request.Slot), seed, limit)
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
