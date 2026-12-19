package httpapi

import (
	"context"
	"errors"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// CreateAssistantVoiceLiveKitSession implements POST
// /api/v1/assistant/voice/livekit: a thin adapter that mints a LiveKit room
// of the shared assistant for any WebApp module.
func (h *handlers) CreateAssistantVoiceLiveKitSession(ctx context.Context, request gen.CreateAssistantVoiceLiveKitSessionRequestObject) (gen.CreateAssistantVoiceLiveKitSessionResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.CreateAssistantVoiceLiveKitSession401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.CreateAssistantVoiceLiveKitSession400JSONResponse(errorPayload(codeBadRequest, "Пустое тело запроса.")), nil
	}
	in := food.AssistantVoiceInput{Screen: string(request.Body.Screen)}
	if request.Body.WorkspaceId != nil {
		in.WorkspaceID = *request.Body.WorkspaceId
	}
	if request.Body.Week != nil {
		in.Week = *request.Body.Week
	}
	if request.Body.Timezone != nil {
		in.Timezone = *request.Body.Timezone
	}
	session, err := h.deps.Food.AssistantLiveKitVoiceSession(ctx, principal, in)
	if err != nil {
		var invalid *food.ValidationError
		var voiceErr *food.VoiceError
		switch {
		case errors.As(err, &invalid):
			return gen.CreateAssistantVoiceLiveKitSession400JSONResponse(errorPayload(codeBadRequest, invalid.Message)), nil
		case errors.Is(err, workspace.ErrNotFound):
			return gen.CreateAssistantVoiceLiveKitSession404JSONResponse{
				NotFoundJSONResponse: notFoundFoodCode(codeNotFound, msgWorkspaceNotFound),
			}, nil
		case errors.As(err, &voiceErr) && voiceErr.Code == food.VoiceDisabled:
			return gen.CreateAssistantVoiceLiveKitSession503JSONResponse(errorPayload(codeUnavailable, "Голос не настроен на сервере")), nil
		}
		return nil, err
	}
	return gen.CreateAssistantVoiceLiveKitSession200JSONResponse(gen.FoodLiveKitSession{
		Url:       session.URL,
		Token:     session.Token,
		Room:      session.Room,
		Identity:  session.Identity,
		ExpiresAt: session.ExpiresAt,
	}), nil
}
