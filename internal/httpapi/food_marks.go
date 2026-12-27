package httpapi

import (
	"context"
	"errors"
	"net/http"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
)

// marksFailure classifies a slot-mark error the same way as planFailure: 400
// (message), 404 (code and message), 409 (code, message and the fresh entry
// for plan_changed); status 0 means not ours.
func marksFailure(err error) (status int, code, message string, current *gen.FoodPlanEntry) {
	var slotConflict *food.PlanConflictError
	if errors.As(err, &slotConflict) {
		if slotConflict.Entry != nil {
			entry := planEntryToAPI(*slotConflict.Entry)
			current = &entry
		}
		msg := msgFoodPlanChanged
		if slotConflict.Message != "" {
			msg = slotConflict.Message
		}
		return http.StatusConflict, slotConflict.Code, msg, current
	}
	return planFailure(err)
}

// writeoffProposalToAPI renders one matched pantry row for the screen.
func writeoffProposalToAPI(p food.WriteoffProposal) gen.FoodWriteoffProposal {
	out := gen.FoodWriteoffProposal{
		PantryId: p.PantryID, Name: p.Name, IngredientId: p.IngredientID,
		Level: p.Level, Location: p.Location,
		Action: gen.FoodWriteoffAction(p.Action),
	}
	if p.Qty != nil {
		qty := float32(*p.Qty)
		out.Qty = &qty
	}
	if p.Unit != nil {
		out.Unit = p.Unit
	}
	if p.ExpiresOn.Valid {
		out.ExpiresOn = &openapi_types.Date{Time: p.ExpiresOn.Time}
	}
	if p.NeedQty != nil {
		qty := float32(*p.NeedQty)
		out.NeedQty = &qty
	}
	if p.NeedUnit != nil {
		out.NeedUnit = p.NeedUnit
	}
	return out
}

// GetFoodWriteoffPreview implements GET /api/v1/workspaces/{id}/food/plan/{day}/{slot}/writeoff.
func (h *handlers) GetFoodWriteoffPreview(ctx context.Context, request gen.GetFoodWriteoffPreviewRequestObject) (gen.GetFoodWriteoffPreviewResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetFoodWriteoffPreview401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	entry, items, err := h.deps.Food.WriteoffPreview(ctx, principal, request.Id,
		request.Day.Format("2006-01-02"), string(request.Slot))
	if err != nil {
		switch status, code, message, _ := marksFailure(err); status {
		case http.StatusBadRequest:
			return gen.GetFoodWriteoffPreview400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.GetFoodWriteoffPreview404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	out := gen.FoodWriteoffPreview{
		Entry: planEntryToAPI(entry),
		Items: make([]gen.FoodWriteoffProposal, 0, len(items)),
	}
	for _, p := range items {
		out.Items = append(out.Items, writeoffProposalToAPI(p))
	}
	return gen.GetFoodWriteoffPreview200JSONResponse(out), nil
}

// cookInputOf converts the request body to the service input. A missing body
// marks without a write-off and without a version guard.
func cookInputOf(b *gen.FoodPlanCooked) food.CookInput {
	var in food.CookInput
	if b == nil {
		return in
	}
	if b.Writeoff != nil {
		for _, l := range *b.Writeoff {
			line := food.WriteoffLine{PantryID: l.PantryId, Action: string(l.Action)}
			if l.Qty != nil {
				qty := float64(*l.Qty)
				line.Qty = &qty
			}
			in.Lines = append(in.Lines, line)
		}
	}
	in.Version = b.Version
	if b.ConfirmUnsafe != nil {
		in.ConfirmUnsafe = *b.ConfirmUnsafe
	}
	if b.OpId != nil {
		in.OpID = *b.OpId
	}
	return in
}

// CookFoodPlanSlot implements POST /api/v1/workspaces/{id}/food/plan/{day}/{slot}/cooked.
func (h *handlers) CookFoodPlanSlot(ctx context.Context, request gen.CookFoodPlanSlotRequestObject) (gen.CookFoodPlanSlotResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.CookFoodPlanSlot401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	entry, err := h.deps.Food.CookPlanSlot(ctx, principal, request.Id,
		request.Day.Format("2006-01-02"), string(request.Slot), cookInputOf(request.Body))
	if err != nil {
		switch status, code, message, current := marksFailure(err); status {
		case http.StatusBadRequest:
			return gen.CookFoodPlanSlot400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.CookFoodPlanSlot404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		case http.StatusConflict:
			return gen.CookFoodPlanSlot409JSONResponse{ConflictJSONResponse: planConflict(code, message, current)}, nil
		}
		return nil, err
	}
	return gen.CookFoodPlanSlot200JSONResponse(planEntryToAPI(entry)), nil
}

// slotVersionOf reads the version guard of a skip or reopen body; a missing
// body skips the check.
func slotVersionOf(b *gen.FoodSlotMark) *int {
	if b == nil {
		return nil
	}
	return b.Version
}

// SkipFoodPlanSlot implements POST /api/v1/workspaces/{id}/food/plan/{day}/{slot}/skip.
func (h *handlers) SkipFoodPlanSlot(ctx context.Context, request gen.SkipFoodPlanSlotRequestObject) (gen.SkipFoodPlanSlotResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.SkipFoodPlanSlot401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	entry, err := h.deps.Food.SkipPlanSlot(ctx, principal, request.Id,
		request.Day.Format("2006-01-02"), string(request.Slot), slotVersionOf(request.Body))
	if err != nil {
		switch status, code, message, current := marksFailure(err); status {
		case http.StatusBadRequest:
			return gen.SkipFoodPlanSlot400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.SkipFoodPlanSlot404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		case http.StatusConflict:
			return gen.SkipFoodPlanSlot409JSONResponse{ConflictJSONResponse: planConflict(code, message, current)}, nil
		}
		return nil, err
	}
	return gen.SkipFoodPlanSlot200JSONResponse(planEntryToAPI(entry)), nil
}

// ReopenFoodPlanSlot implements POST /api/v1/workspaces/{id}/food/plan/{day}/{slot}/reopen.
func (h *handlers) ReopenFoodPlanSlot(ctx context.Context, request gen.ReopenFoodPlanSlotRequestObject) (gen.ReopenFoodPlanSlotResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ReopenFoodPlanSlot401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	entry, err := h.deps.Food.ReopenPlanSlot(ctx, principal, request.Id,
		request.Day.Format("2006-01-02"), string(request.Slot), slotVersionOf(request.Body))
	if err != nil {
		switch status, code, message, current := marksFailure(err); status {
		case http.StatusBadRequest:
			return gen.ReopenFoodPlanSlot400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.ReopenFoodPlanSlot404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		case http.StatusConflict:
			return gen.ReopenFoodPlanSlot409JSONResponse{ConflictJSONResponse: planConflict(code, message, current)}, nil
		}
		return nil, err
	}
	return gen.ReopenFoodPlanSlot200JSONResponse(planEntryToAPI(entry)), nil
}

// PutFoodDinnerOnLunch implements POST /api/v1/workspaces/{id}/food/plan/{day}/dinner/next-lunch.
func (h *handlers) PutFoodDinnerOnLunch(ctx context.Context, request gen.PutFoodDinnerOnLunchRequestObject) (gen.PutFoodDinnerOnLunchResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.PutFoodDinnerOnLunch401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	var version, lunchVersion *int
	if request.Body != nil {
		version, lunchVersion = request.Body.Version, request.Body.LunchVersion
	}
	entry, err := h.deps.Food.PutDinnerOnLunch(ctx, principal, request.Id, request.Day.Format("2006-01-02"), version, lunchVersion)
	if err != nil {
		switch status, code, message, current := marksFailure(err); status {
		case http.StatusBadRequest:
			return gen.PutFoodDinnerOnLunch400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.PutFoodDinnerOnLunch404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		case http.StatusConflict:
			return gen.PutFoodDinnerOnLunch409JSONResponse{ConflictJSONResponse: planConflict(code, message, current)}, nil
		}
		return nil, err
	}
	return gen.PutFoodDinnerOnLunch200JSONResponse(planEntryToAPI(entry)), nil
}

// MoveFoodPlanSlot implements POST /api/v1/workspaces/{id}/food/plan/{day}/{slot}/move.
func (h *handlers) MoveFoodPlanSlot(ctx context.Context, request gen.MoveFoodPlanSlotRequestObject) (gen.MoveFoodPlanSlotResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.MoveFoodPlanSlot401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.MoveFoodPlanSlot400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	b := request.Body
	confirm := b.ConfirmUnsafe != nil && *b.ConfirmUnsafe
	entry, err := h.deps.Food.MovePlanSlot(ctx, principal, request.Id,
		request.Day.Format("2006-01-02"), string(request.Slot),
		b.ToDay.Format("2006-01-02"), string(b.ToSlot), b.Version, confirm)
	if err != nil {
		switch status, code, message, current := marksFailure(err); status {
		case http.StatusBadRequest:
			return gen.MoveFoodPlanSlot400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.MoveFoodPlanSlot404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		case http.StatusConflict:
			return gen.MoveFoodPlanSlot409JSONResponse{ConflictJSONResponse: planConflict(code, message, current)}, nil
		}
		return nil, err
	}
	return gen.MoveFoodPlanSlot200JSONResponse(planEntryToAPI(entry)), nil
}
