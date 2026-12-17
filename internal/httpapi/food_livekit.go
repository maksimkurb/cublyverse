package httpapi

import (
	"context"
	"errors"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// CreateFoodVoiceLiveKitSession implements POST
// /api/v1/workspaces/{id}/food/voice/livekit: a thin adapter over the food
// service that mints a short-lived LiveKit room token for the caller.
func (h *handlers) CreateFoodVoiceLiveKitSession(ctx context.Context, request gen.CreateFoodVoiceLiveKitSessionRequestObject) (gen.CreateFoodVoiceLiveKitSessionResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.CreateFoodVoiceLiveKitSession401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	var in food.LiveKitVoiceInput
	if request.Body != nil {
		if request.Body.Screen != nil {
			in.Screen = string(*request.Body.Screen)
		}
		if request.Body.Week != nil {
			in.Week = *request.Body.Week
		}
	}
	session, err := h.deps.Food.LiveKitVoiceSession(ctx, principal, request.Id, in)
	if err != nil {
		var invalid *food.ValidationError
		var voiceErr *food.VoiceError
		switch {
		case errors.As(err, &invalid):
			return gen.CreateFoodVoiceLiveKitSession400JSONResponse(errorPayload(codeBadRequest, invalid.Message)), nil
		case errors.Is(err, workspace.ErrNotFound):
			return gen.CreateFoodVoiceLiveKitSession404JSONResponse{
				NotFoundJSONResponse: notFoundFoodCode(codeNotFound, msgWorkspaceNotFound),
			}, nil
		case errors.As(err, &voiceErr) && voiceErr.Code == food.VoiceDisabled:
			return gen.CreateFoodVoiceLiveKitSession503JSONResponse(errorPayload(codeUnavailable, "Голос не настроен на сервере")), nil
		}
		return nil, err
	}
	return gen.CreateFoodVoiceLiveKitSession200JSONResponse(gen.FoodLiveKitSession{
		Url:       session.URL,
		Token:     session.Token,
		Room:      session.Room,
		Identity:  session.Identity,
		ExpiresAt: session.ExpiresAt,
	}), nil
}
