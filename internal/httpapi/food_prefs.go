package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// User-facing messages of the food settings endpoints.
const msgFoodNoteNotFound = "Заметка не найдена"

// foodFailure maps a food service error to an HTTP status and message; status
// 0 means the error is not one the caller caused.
func foodFailure(err error) (int, string) {
	var invalid *food.ValidationError
	switch {
	case errors.As(err, &invalid):
		return http.StatusBadRequest, invalid.Message
	case errors.Is(err, workspace.ErrNotFound):
		return http.StatusNotFound, msgWorkspaceNotFound
	case errors.Is(err, food.ErrNoteNotFound):
		return http.StatusNotFound, msgFoodNoteNotFound
	}
	return 0, ""
}

func unauthorizedFood() gen.UnauthorizedJSONResponse {
	return gen.UnauthorizedJSONResponse(errorPayload(codeUnauthorized, msgLoginRequired))
}

func notFoundFood(message string) gen.NotFoundJSONResponse {
	return gen.NotFoundJSONResponse(errorPayload(codeNotFound, message))
}

// GetFoodPrefs implements GET /api/v1/workspaces/{id}/food/prefs.
func (h *handlers) GetFoodPrefs(ctx context.Context, request gen.GetFoodPrefsRequestObject) (gen.GetFoodPrefsResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetFoodPrefs401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	prefs, err := h.deps.Food.Prefs(ctx, principal, request.Id)
	if err != nil {
		if status, message := foodFailure(err); status == http.StatusNotFound {
			return gen.GetFoodPrefs404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
		}
		return nil, err
	}
	diets, err := h.deps.Food.MemberDiets(ctx, principal, request.Id)
	if err != nil {
		return nil, err
	}
	return gen.GetFoodPrefs200JSONResponse(foodPrefsToAPI(prefs, diets)), nil
}

// UpdateFoodPrefs implements PATCH /api/v1/workspaces/{id}/food/prefs.
func (h *handlers) UpdateFoodPrefs(ctx context.Context, request gen.UpdateFoodPrefsRequestObject) (gen.UpdateFoodPrefsResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.UpdateFoodPrefs401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.UpdateFoodPrefs400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	prefs, err := h.deps.Food.UpdatePrefs(ctx, principal, request.Id, foodPrefsPatch(*request.Body))
	if err != nil {
		switch status, message := foodFailure(err); status {
		case http.StatusBadRequest:
			return gen.UpdateFoodPrefs400JSONResponse(errorPayload(codeBadRequest, message)), nil
		case http.StatusNotFound:
			return gen.UpdateFoodPrefs404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
		}
		return nil, err
	}
	diets, err := h.deps.Food.MemberDiets(ctx, principal, request.Id)
	if err != nil {
		return nil, err
	}
	return gen.UpdateFoodPrefs200JSONResponse(foodPrefsToAPI(prefs, diets)), nil
}

// GetMyFoodPrefs implements GET /api/v1/workspaces/{id}/food/prefs/me.
func (h *handlers) GetMyFoodPrefs(ctx context.Context, request gen.GetMyFoodPrefsRequestObject) (gen.GetMyFoodPrefsResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetMyFoodPrefs401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	prefs, err := h.deps.Food.MemberPrefs(ctx, principal, request.Id)
	if err != nil {
		if status, message := foodFailure(err); status == http.StatusNotFound {
			return gen.GetMyFoodPrefs404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
		}
		return nil, err
	}
	return gen.GetMyFoodPrefs200JSONResponse(memberPrefsToAPI(prefs)), nil
}

// UpdateMyFoodPrefs implements PATCH /api/v1/workspaces/{id}/food/prefs/me.
func (h *handlers) UpdateMyFoodPrefs(ctx context.Context, request gen.UpdateMyFoodPrefsRequestObject) (gen.UpdateMyFoodPrefsResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.UpdateMyFoodPrefs401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.UpdateMyFoodPrefs400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	prefs, err := h.deps.Food.UpdateMemberPrefs(ctx, principal, request.Id, memberPrefsPatch(*request.Body))
	if err != nil {
		switch status, message := foodFailure(err); status {
		case http.StatusBadRequest:
			return gen.UpdateMyFoodPrefs400JSONResponse(errorPayload(codeBadRequest, message)), nil
		case http.StatusNotFound:
			return gen.UpdateMyFoodPrefs404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
		}
		return nil, err
	}
	return gen.UpdateMyFoodPrefs200JSONResponse(memberPrefsToAPI(prefs)), nil
}

// DeleteMyFoodNote implements DELETE /api/v1/workspaces/{id}/food/prefs/me/notes/{nid}.
func (h *handlers) DeleteMyFoodNote(ctx context.Context, request gen.DeleteMyFoodNoteRequestObject) (gen.DeleteMyFoodNoteResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.DeleteMyFoodNote401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if err := h.deps.Food.DeleteNote(ctx, principal, request.Id, request.Nid); err != nil {
		if status, message := foodFailure(err); status == http.StatusNotFound {
			return gen.DeleteMyFoodNote404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
		}
		return nil, err
	}
	return gen.DeleteMyFoodNote204Response{}, nil
}

func foodPrefsPatch(body gen.FoodPrefsPatch) food.PrefsPatch {
	patch := food.PrefsPatch{
		Timezone:       body.Timezone,
		Equipment:      body.Equipment,
		Servings:       body.Servings,
		WeekdayMaxMin:  body.WeekdayMaxMin,
		WeekendMaxMin:  body.WeekendMaxMin,
		CuisinesPrefer: body.CuisinesPrefer,
		CuisinesAvoid:  body.CuisinesAvoid,
		AisleOrder:     body.AisleOrder,
		ServingsAuto:   body.ServingsAuto != nil && *body.ServingsAuto,
		Onboarded:      body.Onboarded != nil && *body.Onboarded,
	}
	if body.Meals != nil {
		patch.Meals = &food.MealsPatch{Weekday: mealCodes(body.Meals.Weekday), Weekend: mealCodes(body.Meals.Weekend)}
	}
	return patch
}

func mealCodes(meals *[]gen.FoodMeal) *[]string {
	if meals == nil {
		return nil
	}
	out := make([]string, 0, len(*meals))
	for _, meal := range *meals {
		out = append(out, string(meal))
	}
	return &out
}

func memberPrefsPatch(body gen.FoodMemberPrefsPatch) food.MemberPrefsPatch {
	patch := food.MemberPrefsPatch{
		Allergens:          body.Allergens,
		NeverIngredients:   body.NeverIngredients,
		DislikeIngredients: body.DislikeIngredients,
		Onboarded:          body.Onboarded != nil && *body.Onboarded,
	}
	if n := body.Notify; n != nil {
		patch.Notify = &food.NotifyPatch{Weekly: n.Weekly, WeeklyAt: n.WeeklyAt, Morning: n.Morning, MorningAt: n.MorningAt}
	}
	return patch
}

func foodPrefsToAPI(prefs food.Prefs, diets []food.MemberDiet) gen.FoodPrefs {
	out := gen.FoodPrefs{
		Timezone:       prefs.Timezone,
		Equipment:      nonNil(prefs.Equipment),
		Meals:          gen.FoodMeals{Weekday: mealsToAPI(prefs.Meals.Weekday), Weekend: mealsToAPI(prefs.Meals.Weekend)},
		Servings:       prefs.Servings,
		ServingsAuto:   prefs.ServingsAuto,
		WeekdayMaxMin:  prefs.WeekdayMaxMin,
		WeekendMaxMin:  prefs.WeekendMaxMin,
		CuisinesPrefer: nonNil(prefs.CuisinesPrefer),
		CuisinesAvoid:  nonNil(prefs.CuisinesAvoid),
		AisleOrder:     nonNil(prefs.AisleOrder),
		OnboardedAt:    prefs.OnboardedAt,
		Members:        make([]gen.FoodMemberDiet, 0, len(diets)),
	}
	for _, diet := range diets {
		out.Members = append(out.Members, gen.FoodMemberDiet{
			UserId:             diet.UserID,
			DisplayName:        diet.DisplayName,
			Allergens:          nonNil(diet.Allergens),
			NeverIngredients:   nonNil(diet.NeverIngredients),
			DislikeIngredients: nonNil(diet.DislikeIngredients),
			Never:              ingredientRefsToAPI(diet.Never),
			Dislike:            ingredientRefsToAPI(diet.Dislike),
		})
	}
	return out
}

func memberPrefsToAPI(prefs food.MemberPrefs) gen.FoodMemberPrefs {
	out := gen.FoodMemberPrefs{
		Allergens:          nonNil(prefs.Allergens),
		NeverIngredients:   nonNil(prefs.NeverIngredients),
		DislikeIngredients: nonNil(prefs.DislikeIngredients),
		Never:              ingredientRefsToAPI(prefs.Never),
		Dislike:            ingredientRefsToAPI(prefs.Dislike),
		Notes:              make([]gen.FoodNote, 0, len(prefs.Notes)),
		Notify: gen.FoodNotify{
			Weekly: prefs.Notify.Weekly, WeeklyAt: prefs.Notify.WeeklyAt,
			Morning: prefs.Notify.Morning, MorningAt: prefs.Notify.MorningAt,
		},
		OnboardedAt: prefs.OnboardedAt,
	}
	for _, note := range prefs.Notes {
		item := gen.FoodNote{Id: note.ID, Text: note.Text, Tags: nonNil(note.Tags), Source: note.Source, At: note.At}
		if note.RecipeID != "" {
			recipe := note.RecipeID
			item.RecipeId = &recipe
		}
		out.Notes = append(out.Notes, item)
	}
	return out
}

func mealsToAPI(meals []string) []gen.FoodMeal {
	out := make([]gen.FoodMeal, 0, len(meals))
	for _, meal := range meals {
		out = append(out, gen.FoodMeal(meal))
	}
	return out
}

// ingredientRefsToAPI maps dictionary entries for display; nil becomes [].
func ingredientRefsToAPI(refs []food.IngredientRef) []gen.FoodIngredientRef {
	out := make([]gen.FoodIngredientRef, 0, len(refs))
	for _, ref := range refs {
		out = append(out, gen.FoodIngredientRef{Id: ref.ID, Name: ref.Name, Aisle: ref.Aisle})
	}
	return out
}

// nonNil makes a nil list an empty one so it encodes as [] and not null.
func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
