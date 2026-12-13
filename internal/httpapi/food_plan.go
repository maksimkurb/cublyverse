package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

const msgFoodPlanChanged = "План изменился"

// planFailure classifies a plan error: 400 (message), 404 (code and message),
// 409 (code, message and the fresh entry for plan_changed); status 0 means
// not ours.
func planFailure(err error) (status int, code, message string, current *gen.FoodPlanEntry) {
	var invalid *food.ValidationError
	var conflict *food.ConflictError
	var slotConflict *food.PlanConflictError
	var unsafe *food.UnsafeRecipeError
	switch {
	case errors.As(err, &invalid):
		return http.StatusBadRequest, codeBadRequest, invalid.Message, nil
	case errors.Is(err, workspace.ErrNotFound):
		return http.StatusNotFound, codeNotFound, msgWorkspaceNotFound, nil
	case errors.Is(err, food.ErrRowDeleted):
		return http.StatusNotFound, food.CodeRowDeleted, msgFoodRowDeleted, nil
	case errors.As(err, &unsafe):
		return http.StatusConflict, food.CodeUnsafeRecipe, unsafeMessage(unsafe.Members), nil
	case errors.As(err, &slotConflict):
		if slotConflict.Entry != nil {
			entry := planEntryToAPI(*slotConflict.Entry)
			current = &entry
		}
		return http.StatusConflict, slotConflict.Code, msgFoodPlanChanged, current
	case errors.As(err, &conflict):
		return http.StatusConflict, conflict.Code, msgFoodGenConflict, nil
	}
	return 0, "", "", nil
}

// unsafeMessage explains whose diets the dish violates, in Russian.
func unsafeMessage(members []food.UnsafeMember) string {
	var names []string
	for _, m := range members {
		if m.DisplayName != "" {
			names = append(names, m.DisplayName)
		}
	}
	if len(names) == 0 {
		return "Блюдо небезопасно для участника пространства."
	}
	return "Небезопасно для " + strings.Join(names, ", ") + "."
}

func planEntryToAPI(e food.PlanEntry) gen.FoodPlanEntry {
	day, _ := time.Parse("2006-01-02", e.Day)
	unsafeFor := make([]gen.FoodRecipeUnsafeMember, 0, len(e.UnsafeFor))
	for _, m := range e.UnsafeFor {
		unsafeFor = append(unsafeFor, gen.FoodRecipeUnsafeMember{UserId: m.UserID, DisplayName: m.DisplayName})
	}
	return gen.FoodPlanEntry{
		Id: e.ID, Day: openapi_types.Date{Time: day}, Slot: gen.FoodMeal(e.Slot),
		RecipeId: e.RecipeID, Title: e.Title, Servings: e.Servings,
		CookMode: gen.FoodCookMode(e.CookMode), LeftoverOf: e.LeftoverOf,
		Status: gen.FoodPlanEntryStatus(e.Status), Version: e.Version,
		OffSchedule: e.OffSchedule, UnsafeFor: unsafeFor,
		MissingEquipment: append([]string{}, e.MissingEquipment...), Warning: e.Warning,
	}
}

func weekPlanToAPI(w food.WeekPlan) gen.FoodPlan {
	monday, _ := time.Parse("2006-01-02", w.Week)
	out := gen.FoodPlan{
		Week:    openapi_types.Date{Time: monday},
		Entries: make([]gen.FoodPlanEntry, 0, len(w.Entries)),
		Summary: gen.FoodPlanSummary{
			Total: w.Summary.Total, FiberHigh: w.Summary.FiberHigh, LowFat: w.Summary.LowFat,
			Fish: w.Summary.Fish, Legume: w.Summary.Legume,
		},
	}
	for _, e := range w.Entries {
		out.Entries = append(out.Entries, planEntryToAPI(e))
	}
	return out
}

func planCommentToAPI(c food.PlanComment) gen.FoodPlanComment {
	day, _ := time.Parse("2006-01-02", c.Day)
	var slot *gen.FoodMeal
	if c.Slot != nil {
		v := gen.FoodMeal(*c.Slot)
		slot = &v
	}
	return gen.FoodPlanComment{
		Id: c.ID, Day: openapi_types.Date{Time: day}, Slot: slot, Text: c.Text,
		Author:    gen.FoodPlanCommentAuthor{UserId: c.Author.UserID, DisplayName: c.Author.DisplayName},
		CreatedAt: c.CreatedAt,
	}
}

func planWeekParam(week *openapi_types.Date) string {
	if week == nil {
		return ""
	}
	return week.Format("2006-01-02")
}

// GetFoodPlan implements GET /api/v1/workspaces/{id}/food/plan.
func (h *handlers) GetFoodPlan(ctx context.Context, request gen.GetFoodPlanRequestObject) (gen.GetFoodPlanResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetFoodPlan401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	plan, err := h.deps.Food.WeekPlan(ctx, principal, request.Id, planWeekParam(request.Params.Week))
	if err != nil {
		switch status, code, message, _ := planFailure(err); status {
		case http.StatusBadRequest:
			return gen.GetFoodPlan400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.GetFoodPlan404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.GetFoodPlan200JSONResponse(weekPlanToAPI(plan)), nil
}

// SetFoodPlanSlot implements PUT /api/v1/workspaces/{id}/food/plan/{day}/{slot}.
func (h *handlers) SetFoodPlanSlot(ctx context.Context, request gen.SetFoodPlanSlotRequestObject) (gen.SetFoodPlanSlotResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.SetFoodPlanSlot401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.SetFoodPlanSlot400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	b := request.Body
	allow := b.AllowAllergen != nil && *b.AllowAllergen
	entry, err := h.deps.Food.SetPlanSlot(ctx, principal, request.Id,
		request.Day.Format("2006-01-02"), string(request.Slot),
		b.RecipeId, b.Servings, b.Version, allow, b.LeftoverDays)
	if err != nil {
		switch status, code, message, current := planFailure(err); status {
		case http.StatusBadRequest:
			return gen.SetFoodPlanSlot400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.SetFoodPlanSlot404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		case http.StatusConflict:
			return gen.SetFoodPlanSlot409JSONResponse{ConflictJSONResponse: planConflict(code, message, current)}, nil
		}
		return nil, err
	}
	return gen.SetFoodPlanSlot200JSONResponse(planEntryToAPI(entry)), nil
}

// ClearFoodPlanSlot implements DELETE /api/v1/workspaces/{id}/food/plan/{day}/{slot}.
func (h *handlers) ClearFoodPlanSlot(ctx context.Context, request gen.ClearFoodPlanSlotRequestObject) (gen.ClearFoodPlanSlotResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ClearFoodPlanSlot401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	err := h.deps.Food.ClearPlanSlot(ctx, principal, request.Id,
		request.Day.Format("2006-01-02"), string(request.Slot), request.Params.Version)
	if err != nil {
		switch status, code, message, current := planFailure(err); status {
		case http.StatusBadRequest:
			return gen.ClearFoodPlanSlot400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.ClearFoodPlanSlot404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		case http.StatusConflict:
			return gen.ClearFoodPlanSlot409JSONResponse{ConflictJSONResponse: planConflict(code, message, current)}, nil
		}
		return nil, err
	}
	return gen.ClearFoodPlanSlot204Response{}, nil
}

// ListFoodPlanComments implements GET /api/v1/workspaces/{id}/food/plan/comments.
func (h *handlers) ListFoodPlanComments(ctx context.Context, request gen.ListFoodPlanCommentsRequestObject) (gen.ListFoodPlanCommentsResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ListFoodPlanComments401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	comments, err := h.deps.Food.PlanComments(ctx, principal, request.Id, planWeekParam(request.Params.Week))
	if err != nil {
		switch status, code, message, _ := planFailure(err); status {
		case http.StatusBadRequest:
			return gen.ListFoodPlanComments400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.ListFoodPlanComments404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	out := gen.FoodPlanCommentList{Items: make([]gen.FoodPlanComment, 0, len(comments))}
	for _, c := range comments {
		out.Items = append(out.Items, planCommentToAPI(c))
	}
	return gen.ListFoodPlanComments200JSONResponse(out), nil
}

// CreateFoodPlanComment implements POST /api/v1/workspaces/{id}/food/plan/comments.
func (h *handlers) CreateFoodPlanComment(ctx context.Context, request gen.CreateFoodPlanCommentRequestObject) (gen.CreateFoodPlanCommentResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.CreateFoodPlanComment401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.CreateFoodPlanComment400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	b := request.Body
	var slot *string
	if b.Slot != nil {
		v := string(*b.Slot)
		slot = &v
	}
	comment, err := h.deps.Food.AddPlanComment(ctx, principal, request.Id, b.Day.Format("2006-01-02"), slot, b.Text)
	if err != nil {
		switch status, code, message, _ := planFailure(err); status {
		case http.StatusBadRequest:
			return gen.CreateFoodPlanComment400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.CreateFoodPlanComment404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.CreateFoodPlanComment201JSONResponse(planCommentToAPI(comment)), nil
}

// DeleteFoodPlanComment implements DELETE /api/v1/workspaces/{id}/food/plan/comments/{cid}.
func (h *handlers) DeleteFoodPlanComment(ctx context.Context, request gen.DeleteFoodPlanCommentRequestObject) (gen.DeleteFoodPlanCommentResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.DeleteFoodPlanComment401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if err := h.deps.Food.DeletePlanComment(ctx, principal, request.Id, request.Cid); err != nil {
		if status, code, message, _ := planFailure(err); status == http.StatusNotFound {
			return gen.DeleteFoodPlanComment404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.DeleteFoodPlanComment204Response{}, nil
}

// planConflict renders a 409 with the fresh entry when there is one.
func planConflict(code, message string, current *gen.FoodPlanEntry) gen.ConflictJSONResponse {
	return gen.ConflictJSONResponse(gen.ConflictError{Code: code, Message: message, Current: current})
}
