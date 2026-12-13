package httpapi

import (
	"context"
	"errors"
	"strings"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// SearchFoodRecipes implements GET /api/v1/workspaces/{id}/food/recipes.
func (h *handlers) SearchFoodRecipes(ctx context.Context, request gen.SearchFoodRecipesRequestObject) (gen.SearchFoodRecipesResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.SearchFoodRecipes401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	p := request.Params
	filter := food.SearchFilter{}
	if p.Q != nil {
		filter.Q = *p.Q
	}
	if p.Cuisine != nil {
		filter.Cuisine = *p.Cuisine
	}
	if p.MaxMin != nil {
		filter.MaxMin = p.MaxMin
	}
	if p.Labels != nil && *p.Labels != "" {
		for _, label := range strings.Split(*p.Labels, ",") {
			label = strings.TrimSpace(label)
			if label != "" {
				filter.Labels = append(filter.Labels, label)
			}
		}
	}
	if p.Meal != nil {
		filter.Meal = string(*p.Meal)
	}
	if p.AllEquipment != nil && !*p.AllEquipment {
		filter.ShowAllEquipment = true
	}
	if p.HaveMin != nil {
		filter.HaveMin = p.HaveMin
	}
	if p.Cursor != nil {
		filter.Cursor = *p.Cursor
	}
	if p.Limit != nil {
		filter.Limit = *p.Limit
	}
	list, err := h.deps.Food.SearchRecipes(ctx, principal, request.Id, filter)
	if err != nil {
		if status, message := foodFailure(err); status != 0 {
			return gen.SearchFoodRecipes400JSONResponse(errorPayload(codeBadRequest, message)), nil
		}
		if errors.Is(err, workspace.ErrNotFound) {
			return gen.SearchFoodRecipes404JSONResponse{NotFoundJSONResponse: notFoundFood(msgWorkspaceNotFound)}, nil
		}
		return nil, err
	}
	return gen.SearchFoodRecipes200JSONResponse(h.recipeListToAPI(list)), nil
}

// GetFoodRecipe implements GET /api/v1/workspaces/{id}/food/recipes/{rid}.
func (h *handlers) GetFoodRecipe(ctx context.Context, request gen.GetFoodRecipeRequestObject) (gen.GetFoodRecipeResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetFoodRecipe401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	card, err := h.deps.Food.RecipeCard(ctx, principal, request.Id, request.Rid, request.Params.Servings)
	if err != nil {
		if status, message := foodFailure(err); status != 0 {
			return gen.GetFoodRecipe400JSONResponse(errorPayload(codeBadRequest, message)), nil
		}
		if errors.Is(err, workspace.ErrNotFound) {
			return gen.GetFoodRecipe404JSONResponse{NotFoundJSONResponse: notFoundFood(msgWorkspaceNotFound)}, nil
		}
		return nil, err
	}
	return gen.GetFoodRecipe200JSONResponse(h.recipeCardToAPI(card)), nil
}

func (h *handlers) recipeListToAPI(list food.RecipeList) gen.FoodRecipeList {
	out := gen.FoodRecipeList{
		Items:             make([]gen.FoodRecipeSummary, 0, len(list.Items)),
		HiddenByEquipment: int(list.HiddenByEquipment),
	}
	for _, it := range list.Items {
		out.Items = append(out.Items, h.recipeSummaryToAPI(it))
	}
	if list.NextCursor != "" {
		cursor := list.NextCursor
		out.NextCursor = &cursor
	}
	return out
}

func (h *handlers) recipeSummaryToAPI(it food.RecipeSummary) gen.FoodRecipeSummary {
	return gen.FoodRecipeSummary{
		Id: it.ID, Title: it.Title, ImageUrl: it.ImageURL, ImageProxyUrl: food.DisplayPhoto(it.SourceCode, it.ImageURL, h.proxied), TotalMin: it.TotalMin,
		Servings: it.Servings, Cuisine: it.Cuisine, Course: nonNil(it.Course),
		DishType: it.DishType, ProteinKind: it.ProteinKind,
		RatingValue: it.RatingValue, RatingCount: it.RatingCount, Views: int(it.Views), Likes: it.Likes,
		RatingBayes: it.RatingBayes,
		Kcal: it.Kcal, Protein: it.Protein, Fat: it.Fat, Carbs: it.Carbs, Fiber: it.Fiber,
		FiberPartial: it.FiberPartial, Labels: nonNil(it.Labels),
		SourceCode: it.SourceCode, SourceName: it.SourceName, SourceUrl: it.SourceURL,
		Equipment: nonNil(it.Equipment), MissingEquipment: nonNil(it.MissingEquipment),
		HaveHave: it.Have, HaveTotal: it.HaveTotal, HaveShare: it.HaveShare,
		VariantsCount: int(it.VariantsCount),
	}
}

func (h *handlers) recipeCardToAPI(card food.RecipeCard) gen.FoodRecipeCard {
	ingredients := make([]gen.FoodRecipeIngredient, 0, len(card.Ingredients))
	for _, in := range card.Ingredients {
		ingredients = append(ingredients, gen.FoodRecipeIngredient{
			Pos: in.Pos, GroupName: in.GroupName,
			IngredientId: in.IngredientID, IngredientName: in.IngredientName, Raw: in.Raw,
			Qty: in.Qty, QtyMax: in.QtyMax, Unit: in.Unit, Grams: in.Grams,
			Optional: in.Optional, IsMain: in.IsMain,
			Have: gen.FoodRecipeIngredientHave(string(in.Have)), Display: in.Display,
		})
	}
	steps := make([]gen.FoodRecipeStep, 0, len(card.Steps))
	for _, st := range card.Steps {
		steps = append(steps, gen.FoodRecipeStep{Pos: st.Pos, Text: st.Text, ImageUrl: st.ImageURL, ImageProxyUrl: food.DisplayStepPhoto(st.ImageURL, h.proxied)})
	}
	variants := make([]gen.FoodRecipeVariant, 0, len(card.Variants))
	for _, v := range card.Variants {
		variants = append(variants, gen.FoodRecipeVariant{
			Id: v.ID, Title: v.Title,
			RatingBayes: v.RatingBayes, RatingCount: v.RatingCount, SourceName: v.SourceName,
		})
	}
	unsafeFor := make([]gen.FoodRecipeUnsafeMember, 0, len(card.UnsafeFor))
	for _, m := range card.UnsafeFor {
		unsafeFor = append(unsafeFor, gen.FoodRecipeUnsafeMember{UserId: m.UserID, DisplayName: m.DisplayName})
	}
	feedback := make([]gen.FoodRecipeMemberFeedback, 0, len(card.Feedback))
	for _, m := range card.Feedback {
		feedback = append(feedback, memberFeedbackToAPI(m))
	}
	return gen.FoodRecipeCard{
		Id: card.ID, Title: card.Title, Description: card.Description,
		ImageUrl: card.ImageURL, ImageProxyUrl: food.DisplayPhoto(card.SourceCode, card.ImageURL, h.proxied), TotalMin: card.TotalMin,
		Servings: card.Servings, BaseServings: card.BaseServings,
		Cuisine: card.Cuisine, Course: nonNil(card.Course),
		DishType: card.DishType, ProteinKind: card.ProteinKind,
		RatingValue: card.RatingValue, RatingCount: card.RatingCount,
		Views: int(card.Views), Likes: card.Likes, RatingBayes: card.RatingBayes,
		Kcal: card.Kcal, Protein: card.Protein, Fat: card.Fat, Carbs: card.Carbs, Fiber: card.Fiber,
		FiberPartial: card.FiberPartial, Labels: nonNil(card.Labels),
		Allergens: nonNil(card.Allergens), AllMatched: card.AllMatched,
		SourceCode: card.SourceCode, SourceName: card.SourceName, SourceUrl: card.SourceURL,
		SourceDisabled: card.SourceDisabled, SourceNote: card.SourceNote,
		Equipment: nonNil(card.Equipment), MissingEquipment: nonNil(card.MissingEquipment),
		Ingredients: ingredients, Steps: steps,
		Variants: variants, VariantsCount: card.VariantsCount,
		HaveHave: card.Have, HaveTotal: card.HaveTotal, HaveShare: card.HaveShare,
		UnsafeFor: unsafeFor, Warning: card.Warning,
		MyStars: card.MyStars, MyNeverSuggest: card.MyNeverSuggest,
		MyReason: card.MyReason, MyNote: card.MyNote,
		Feedback: feedback, Favorite: card.Favorite,
	}
}
