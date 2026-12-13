package httpapi

import (
	"context"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
)

// SetFoodRecipeFeedback implements PUT /api/v1/workspaces/{id}/food/recipes/{rid}/feedback.
func (h *handlers) SetFoodRecipeFeedback(ctx context.Context, request gen.SetFoodRecipeFeedbackRequestObject) (gen.SetFoodRecipeFeedbackResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.SetFoodRecipeFeedback401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.SetFoodRecipeFeedback400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	in := request.Body
	feedback, err := h.deps.Food.SetFeedback(ctx, principal, request.Id, request.Rid, foodInputOf(in))
	if err != nil {
		switch status, code, message := pantryFailure(err); status {
		case 400:
			return gen.SetFoodRecipeFeedback400JSONResponse(errorPayload(code, message)), nil
		case 404:
			return gen.SetFoodRecipeFeedback404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.SetFoodRecipeFeedback200JSONResponse(myFeedbackToAPI(feedback)), nil
}

// AddFoodFavorite implements PUT /api/v1/workspaces/{id}/food/favorites/{rid}.
func (h *handlers) AddFoodFavorite(ctx context.Context, request gen.AddFoodFavoriteRequestObject) (gen.AddFoodFavoriteResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.AddFoodFavorite401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if err := h.deps.Food.SetFavorite(ctx, principal, request.Id, request.Rid); err != nil {
		if status, code, message := pantryFailure(err); status == 404 {
			return gen.AddFoodFavorite404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.AddFoodFavorite204Response{}, nil
}

// RemoveFoodFavorite implements DELETE /api/v1/workspaces/{id}/food/favorites/{rid}.
func (h *handlers) RemoveFoodFavorite(ctx context.Context, request gen.RemoveFoodFavoriteRequestObject) (gen.RemoveFoodFavoriteResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.RemoveFoodFavorite401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if err := h.deps.Food.RemoveFavorite(ctx, principal, request.Id, request.Rid); err != nil {
		if status, code, message := pantryFailure(err); status == 404 {
			return gen.RemoveFoodFavorite404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.RemoveFoodFavorite204Response{}, nil
}

// foodInputOf converts the request body to the service input. Every field is
// optional: an absent or null value clears its column.
func foodInputOf(in *gen.FoodFeedbackPut) food.FeedbackInput {
	out := food.FeedbackInput{Stars: in.Stars, Reason: in.Reason, Note: in.Note}
	if in.NeverSuggest != nil {
		out.NeverSuggest = *in.NeverSuggest
	}
	return out
}

// myFeedbackToAPI converts the caller's own feedback, keeping the private
// reason and note.
func myFeedbackToAPI(feedback food.MyFeedback) gen.FoodMyFeedback {
	return gen.FoodMyFeedback{
		Stars:        feedback.Stars,
		NeverSuggest: feedback.NeverSuggest,
		Reason:       feedback.Reason,
		Note:         feedback.Note,
	}
}

// memberFeedbackToAPI converts one visible feedback row: stars and the mark
// with the author, never the reason or the note.
func memberFeedbackToAPI(feedback food.MemberFeedback) gen.FoodRecipeMemberFeedback {
	return gen.FoodRecipeMemberFeedback{
		UserId:       feedback.UserID,
		DisplayName:  feedback.DisplayName,
		Stars:        feedback.Stars,
		NeverSuggest: feedback.NeverSuggest,
	}
}
