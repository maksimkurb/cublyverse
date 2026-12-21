package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
)

func foodTimerToAPI(t food.Timer) (gen.FoodTimer, error) {
	id, err := uuid.Parse(t.ID)
	if err != nil {
		return gen.FoodTimer{}, err
	}
	return gen.FoodTimer{Id: id, Label: t.Label, Seconds: t.Seconds, EndsAt: t.EndsAt.UTC(), Rung: t.Rung}, nil
}

// ListFoodTimers implements GET /api/v1/workspaces/{id}/food/timers.
func (h *handlers) ListFoodTimers(ctx context.Context, request gen.ListFoodTimersRequestObject) (gen.ListFoodTimersResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ListFoodTimers401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	timers, err := h.deps.Food.Timers(ctx, principal, request.Id)
	if err != nil {
		switch status, message := foodFailure(err); status {
		case http.StatusBadRequest:
			return gen.ListFoodTimers400JSONResponse(errorPayload(codeBadRequest, message)), nil
		case http.StatusNotFound:
			return gen.ListFoodTimers404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
		}
		return nil, err
	}
	out := gen.FoodTimerList{Timers: make([]gen.FoodTimer, 0, len(timers)), ServerTime: time.Now().UTC()}
	for _, t := range timers {
		item, err := foodTimerToAPI(t)
		if err != nil {
			return nil, err
		}
		out.Timers = append(out.Timers, item)
	}
	return gen.ListFoodTimers200JSONResponse(out), nil
}

// StartFoodTimer implements POST /api/v1/workspaces/{id}/food/timers.
func (h *handlers) StartFoodTimer(ctx context.Context, request gen.StartFoodTimerRequestObject) (gen.StartFoodTimerResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.StartFoodTimer401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.StartFoodTimer400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	timer, err := h.deps.Food.StartTimer(ctx, principal, request.Id, request.Body.Label, request.Body.Seconds)
	if err != nil {
		switch status, message := foodFailure(err); status {
		case http.StatusBadRequest:
			return gen.StartFoodTimer400JSONResponse(errorPayload(codeBadRequest, message)), nil
		case http.StatusNotFound:
			return gen.StartFoodTimer404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
		}
		return nil, err
	}
	item, err := foodTimerToAPI(timer)
	if err != nil {
		return nil, err
	}
	return gen.StartFoodTimer201JSONResponse(item), nil
}

// CancelFoodTimer implements DELETE /api/v1/workspaces/{id}/food/timers/{timer_id}.
func (h *handlers) CancelFoodTimer(ctx context.Context, request gen.CancelFoodTimerRequestObject) (gen.CancelFoodTimerResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.CancelFoodTimer401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if err := h.deps.Food.CancelTimer(ctx, principal, request.Id, request.TimerId.String()); err != nil {
		switch status, message := foodFailure(err); status {
		case http.StatusBadRequest:
			return gen.CancelFoodTimer400JSONResponse(errorPayload(codeBadRequest, message)), nil
		case http.StatusNotFound:
			return gen.CancelFoodTimer404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
		}
		return nil, err
	}
	return gen.CancelFoodTimer204Response{}, nil
}

// GetFoodTimerPhone implements GET /api/v1/workspaces/{id}/food/timer-phone.
func (h *handlers) GetFoodTimerPhone(ctx context.Context, request gen.GetFoodTimerPhoneRequestObject) (gen.GetFoodTimerPhoneResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetFoodTimerPhone401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	settings, err := h.deps.Food.TimerPhoneSettings(ctx, principal, request.Id)
	if err != nil {
		switch status, message := foodFailure(err); status {
		case http.StatusBadRequest:
			return gen.GetFoodTimerPhone400JSONResponse(errorPayload(codeBadRequest, message)), nil
		case http.StatusNotFound:
			return gen.GetFoodTimerPhone404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
		}
		return nil, err
	}
	out := gen.FoodTimerPhoneSettings{Available: settings.Available, Phones: make([]gen.FoodTimerPhoneOption, 0, len(settings.Phones))}
	for _, p := range settings.Phones {
		out.Phones = append(out.Phones, gen.FoodTimerPhoneOption{Service: p.Service, Name: p.Name})
	}
	if settings.Selected != nil {
		out.Selected = &gen.FoodTimerPhone{Service: settings.Selected.Service, Platform: settings.Selected.Platform}
	}
	out.Speakers = make([]gen.FoodTimerSpeaker, 0, len(settings.Speakers))
	for _, sp := range settings.Speakers {
		out.Speakers = append(out.Speakers, gen.FoodTimerSpeaker{EntityId: sp.EntityID, Name: sp.Name})
	}
	out.SelectedSpeakers = append([]string{}, settings.SelectedSpeakers...)
	return gen.GetFoodTimerPhone200JSONResponse(out), nil
}

// SetFoodTimerPhone implements PUT /api/v1/workspaces/{id}/food/timer-phone.
func (h *handlers) SetFoodTimerPhone(ctx context.Context, request gen.SetFoodTimerPhoneRequestObject) (gen.SetFoodTimerPhoneResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.SetFoodTimerPhone401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.SetFoodTimerPhone400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	if err := h.deps.Food.SetTimerPhone(ctx, principal, request.Id, request.Body.Service, request.Body.Platform); err != nil {
		switch status, message := foodFailure(err); status {
		case http.StatusBadRequest:
			return gen.SetFoodTimerPhone400JSONResponse(errorPayload(codeBadRequest, message)), nil
		case http.StatusNotFound:
			return gen.SetFoodTimerPhone404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
		}
		return nil, err
	}
	return gen.SetFoodTimerPhone204Response{}, nil
}

// TestFoodTimerPhone implements POST /api/v1/workspaces/{id}/food/timer-phone/test.
func (h *handlers) TestFoodTimerPhone(ctx context.Context, request gen.TestFoodTimerPhoneRequestObject) (gen.TestFoodTimerPhoneResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.TestFoodTimerPhone401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if err := h.deps.Food.TestTimerPhone(ctx, principal, request.Id); err != nil {
		switch status, message := foodFailure(err); status {
		case http.StatusBadRequest:
			return gen.TestFoodTimerPhone400JSONResponse(errorPayload(codeBadRequest, message)), nil
		case http.StatusNotFound:
			return gen.TestFoodTimerPhone404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
		}
		return nil, err
	}
	return gen.TestFoodTimerPhone204Response{}, nil
}

// SetFoodTimerSpeakers implements PUT /api/v1/workspaces/{id}/food/timer-speakers.
func (h *handlers) SetFoodTimerSpeakers(ctx context.Context, request gen.SetFoodTimerSpeakersRequestObject) (gen.SetFoodTimerSpeakersResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.SetFoodTimerSpeakers401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.SetFoodTimerSpeakers400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	if err := h.deps.Food.SetTimerSpeakers(ctx, principal, request.Id, request.Body.EntityIds); err != nil {
		switch status, message := foodFailure(err); status {
		case http.StatusBadRequest:
			return gen.SetFoodTimerSpeakers400JSONResponse(errorPayload(codeBadRequest, message)), nil
		case http.StatusNotFound:
			return gen.SetFoodTimerSpeakers404JSONResponse{NotFoundJSONResponse: notFoundFood(message)}, nil
		}
		return nil, err
	}
	return gen.SetFoodTimerSpeakers204Response{}, nil
}
