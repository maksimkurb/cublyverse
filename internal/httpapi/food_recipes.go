package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// User-facing messages of the own-recipe endpoints.
const (
	msgFoodCatalogueReadOnly = "Это рецепт каталога: менять можно только свои рецепты."
	msgFoodCatalogueNoDelete = "Это рецепт каталога: удалять можно только свои рецепты."
)

// recipeFailure maps an own-recipe service error to an HTTP status, a code
// and a message; status 0 means the error is not one the caller caused.
func recipeFailure(err error) (status int, code, message string) {
	var invalid *food.ValidationError
	switch {
	case errors.As(err, &invalid):
		return http.StatusBadRequest, codeBadRequest, invalid.Message
	case errors.Is(err, food.ErrCatalogueRecipe):
		return http.StatusForbidden, codeForbidden, msgFoodCatalogueReadOnly
	case errors.Is(err, workspace.ErrNotFound):
		return http.StatusNotFound, codeNotFound, msgWorkspaceNotFound
	}
	return 0, "", ""
}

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
	if p.FavoritesOnly != nil {
		filter.FavoritesOnly = *p.FavoritesOnly
	}
	if p.RatedByMe != nil {
		filter.RatedByMe = *p.RatedByMe
	}
	if p.Mine != nil {
		filter.Mine = *p.Mine
	}
	if p.Sort != nil {
		filter.Sort = string(*p.Sort)
	}
	if p.Seed != nil {
		filter.Seed = p.Seed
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

// CreateFoodRecipe implements POST /api/v1/workspaces/{id}/food/recipes.
func (h *handlers) CreateFoodRecipe(ctx context.Context, request gen.CreateFoodRecipeRequestObject) (gen.CreateFoodRecipeResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.CreateFoodRecipe401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.CreateFoodRecipe400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	b := request.Body
	in := food.OwnRecipeInput{Title: b.Title, Ingredients: b.Ingredients}
	if b.Description != nil {
		in.Description = *b.Description
	}
	if b.Servings != nil {
		in.Servings = b.Servings
	}
	if b.TotalMin != nil {
		in.TotalMin = b.TotalMin
	}
	if b.Steps != nil {
		in.Steps = *b.Steps
	}
	if b.Equipment != nil {
		in.Equipment, in.HasEquipment = *b.Equipment, true
	}
	card, err := h.deps.Food.CreateOwnRecipe(ctx, principal, request.Id, in)
	if err != nil {
		if status, code, message := recipeFailure(err); status == http.StatusBadRequest {
			return gen.CreateFoodRecipe400JSONResponse(errorPayload(code, message)), nil
		} else if status == http.StatusNotFound {
			return gen.CreateFoodRecipe404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
		}
		return nil, err
	}
	return gen.CreateFoodRecipe201JSONResponse(h.recipeCardToAPI(card)), nil
}

// UpdateFoodRecipe implements PATCH /api/v1/workspaces/{id}/food/recipes/{rid}.
func (h *handlers) UpdateFoodRecipe(ctx context.Context, request gen.UpdateFoodRecipeRequestObject) (gen.UpdateFoodRecipeResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.UpdateFoodRecipe401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.UpdateFoodRecipe400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	b := request.Body
	in := food.OwnRecipePatch{
		Title: b.Title, Description: b.Description, Servings: b.Servings, TotalMin: b.TotalMin,
		Ingredients: b.Ingredients, Steps: b.Steps, Equipment: b.Equipment,
	}
	card, err := h.deps.Food.UpdateOwnRecipe(ctx, principal, request.Id, request.Rid, in)
	if err != nil {
		switch status, code, message := recipeFailure(err); status {
		case http.StatusBadRequest:
			return gen.UpdateFoodRecipe400JSONResponse(errorPayload(code, message)), nil
		case http.StatusForbidden:
			return gen.UpdateFoodRecipe403JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.UpdateFoodRecipe404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
		}
		return nil, err
	}
	return gen.UpdateFoodRecipe200JSONResponse(h.recipeCardToAPI(card)), nil
}

// DeleteFoodRecipe implements DELETE /api/v1/workspaces/{id}/food/recipes/{rid}.
func (h *handlers) DeleteFoodRecipe(ctx context.Context, request gen.DeleteFoodRecipeRequestObject) (gen.DeleteFoodRecipeResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.DeleteFoodRecipe401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if err := h.deps.Food.DeleteOwnRecipe(ctx, principal, request.Id, request.Rid); err != nil {
		switch status, code, message := recipeFailure(err); status {
		case http.StatusForbidden:
			if message == msgFoodCatalogueReadOnly {
				message = msgFoodCatalogueNoDelete
			}
			return gen.DeleteFoodRecipe403JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.DeleteFoodRecipe404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
		}
		return nil, err
	}
	return gen.DeleteFoodRecipe204Response{}, nil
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
		Id: it.ID, Title: it.Title, ImageUrl: it.ImageURL, ImageProxyUrl: displayRecipePhoto(it.SourceCode, it.ImageURL, h.proxied, h.signedPath), TotalMin: it.TotalMin,
		Servings: it.Servings, Cuisine: it.Cuisine, Course: nonNil(it.Course),
		DishType: it.DishType, ProteinKind: it.ProteinKind,
		RatingValue: it.RatingValue, RatingCount: it.RatingCount, Views: int(it.Views), Likes: it.Likes,
		RatingBayes: it.RatingBayes,
		Kcal:        it.Kcal, Protein: it.Protein, Fat: it.Fat, Carbs: it.Carbs, Fiber: it.Fiber,
		FiberPartial: it.FiberPartial, Labels: nonNil(it.Labels),
		SourceCode: it.SourceCode, SourceName: it.SourceName, SourceUrl: it.SourceURL,
		Equipment: nonNil(it.Equipment), MissingEquipment: nonNil(it.MissingEquipment),
		HaveHave: it.Have, HaveTotal: it.HaveTotal, HaveShare: it.HaveShare,
		VariantsCount: int(it.VariantsCount),
		ImportStatus:  importStatusPtr(it.ImportStatus), ImportStep: importStepPtr(it.ImportStep), ImportError: it.ImportError,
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
	// The recipe page shows the full-size pictures, not the stored thumbnails.
	fullSize := func(u string) string { return h.proxied(food.FullSizePhoto(u)) }
	steps := make([]gen.FoodRecipeStep, 0, len(card.Steps))
	for _, st := range card.Steps {
		refs := make([]gen.FoodRecipeStepRef, 0, len(st.Refs))
		for _, r := range st.Refs {
			refs = append(refs, gen.FoodRecipeStepRef{
				IngredientPos: r.IngredientPos, Share: r.Share, Span: []int{r.Span[0], r.Span[1]},
			})
		}
		timers := make([]gen.FoodRecipeStepTimer, 0, len(st.Timers))
		for _, t := range st.Timers {
			timers = append(timers, gen.FoodRecipeStepTimer{
				Seconds: t.Seconds, Span: []int{t.Span[0], t.Span[1]},
			})
		}
		steps = append(steps, gen.FoodRecipeStep{
			Pos: st.Pos, Text: st.Text, TextAnnotated: st.Annotated,
			Refs: refs, Timers: timers,
			ImageUrl: st.ImageURL, ImageProxyUrl: displayStepStoredPhoto(st.ImageURL, fullSize, h.signedPath),
		})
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
		ImageUrl: card.ImageURL, ImageProxyUrl: displayRecipePhoto(card.SourceCode, card.ImageURL, fullSize, h.signedPath), TotalMin: card.TotalMin,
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
		ExtraPhotos: food.DisplayExtraPhotos(card.ExtraImageURLs, fullSize),
		Variants:    variants, VariantsCount: card.VariantsCount,
		HaveHave: card.Have, HaveTotal: card.HaveTotal, HaveShare: card.HaveShare,
		UnsafeFor: unsafeFor, Warning: card.Warning,
		MyStars: card.MyStars, MyNeverSuggest: card.MyNeverSuggest,
		MyReason: card.MyReason, MyNote: card.MyNote,
		Feedback: feedback, Favorite: card.Favorite,
		ImportStatus: (*gen.FoodRecipeCardImportStatus)(importStatusPtr(card.ImportStatus)),
		ImportStep:   (*gen.FoodRecipeCardImportStep)(importStepPtr(card.ImportStep)),
		ImportError:  card.ImportError,
	}
}

// CreateFoodRecipeImport implements POST /api/v1/workspaces/{id}/food/recipe-imports.
func (h *handlers) CreateFoodRecipeImport(ctx context.Context, request gen.CreateFoodRecipeImportRequestObject) (gen.CreateFoodRecipeImportResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.CreateFoodRecipeImport401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.CreateFoodRecipeImport400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	job, err := h.deps.Food.ImportRecipeURL(ctx, principal, request.Id, request.Body.Url)
	if err != nil {
		if status, code, message := recipeFailure(err); status == http.StatusBadRequest {
			return gen.CreateFoodRecipeImport400JSONResponse(errorPayload(code, message)), nil
		} else if status == http.StatusNotFound {
			return gen.CreateFoodRecipeImport404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
		}
		return nil, err
	}
	return gen.CreateFoodRecipeImport201JSONResponse(recipeImportToAPI(job)), nil
}

// GetFoodRecipeImport implements GET /api/v1/workspaces/{id}/food/recipe-imports/{jid}.
func (h *handlers) GetFoodRecipeImport(ctx context.Context, request gen.GetFoodRecipeImportRequestObject) (gen.GetFoodRecipeImportResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetFoodRecipeImport401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	job, err := h.deps.Food.GetRecipeImport(ctx, principal, request.Id, request.Jid)
	if err != nil {
		if errors.Is(err, workspace.ErrNotFound) {
			return gen.GetFoodRecipeImport404JSONResponse{NotFoundJSONResponse: notFoundFood(msgWorkspaceNotFound)}, nil
		}
		return nil, err
	}
	return gen.GetFoodRecipeImport200JSONResponse(recipeImportToAPI(job)), nil
}

// GetFoodRecipePhoto implements GET /api/v1/workspaces/{id}/food/recipe-photos/{pid}.
func (h *handlers) GetFoodRecipePhoto(ctx context.Context, request gen.GetFoodRecipePhotoRequestObject) (gen.GetFoodRecipePhotoResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetFoodRecipePhoto401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	data, err := h.deps.Food.RecipePhoto(ctx, principal, request.Id, request.Pid)
	if err != nil {
		if errors.Is(err, workspace.ErrNotFound) {
			return gen.GetFoodRecipePhoto404JSONResponse{NotFoundJSONResponse: notFoundFood(msgWorkspaceNotFound)}, nil
		}
		return nil, err
	}
	return gen.GetFoodRecipePhoto200ImagejpegResponse{Body: strings.NewReader(string(data)), ContentLength: int64(len(data))}, nil
}

func recipeImportToAPI(job food.RecipeImport) gen.FoodRecipeImport {
	return gen.FoodRecipeImport{
		Id: job.ID, WorkspaceId: job.WorkspaceID, Url: job.URL,
		State: gen.FoodRecipeImportState(job.State), Step: gen.FoodRecipeImportStep(job.Step),
		Error: job.Error, RecipeId: job.RecipeID,
		CreatedAt: job.CreatedAt, UpdatedAt: job.UpdatedAt,
	}
}

// displayRecipePhoto maps a stored recipe photo to the address the client
// shows: the scoped stored-photo endpoint for an imported recipe, otherwise
// the imageproxy/placeholder rules of DisplayPhoto.
func displayRecipePhoto(source string, raw *string, sign, signPath func(string) string) *string {
	if raw != nil {
		if path := food.StoredPhotoURL(*raw); path != "" {
			path = signPath(path)
			return &path
		}
	}
	return food.DisplayPhoto(source, raw, sign)
}

func displayStepStoredPhoto(raw *string, sign, signPath func(string) string) *string {
	if raw != nil {
		if path := food.StoredPhotoURL(*raw); path != "" {
			path = signPath(path)
			return &path
		}
	}
	return food.DisplayStepPhoto(raw, sign)
}

func importStatusPtr(status *string) *gen.FoodRecipeSummaryImportStatus {
	if status == nil {
		return nil
	}
	v := gen.FoodRecipeSummaryImportStatus(*status)
	return &v
}

func importStepPtr(step *string) *gen.FoodRecipeSummaryImportStep {
	if step == nil {
		return nil
	}
	v := gen.FoodRecipeSummaryImportStep(*step)
	return &v
}

// signedPath signs a local API path for an <img> that cannot send the Mini
// App token; without the image proxy the bare path is kept (cookie sessions).
func (h *handlers) signedPath(path string) string {
	if h.deps.Images == nil {
		return path
	}
	return h.deps.Images.SignedPath(path)
}
