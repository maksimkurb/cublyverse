package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

const (
	msgFoodRowDeleted       = "Строка удалена"
	msgFoodOpRequired       = "Не передан op_id"
	msgFoodIDTaken          = "Этот id уже занят"
	msgFoodOpConflict       = "Этот op_id уже использован для другой операции"
	msgFoodGenConflict      = "Данные изменились, обновите страницу"
	msgFoodShareRateLimited = "Список уже отправляли меньше минуты назад, подождите"
	msgFoodBatchNotFound    = "Это изменение уже нельзя отменить"
)

// pantryFailure classifies an error of the pantry operations: 400 (message),
// 404 (code and message), 409 (conflict payload); status 0 means not ours.
func pantryFailure(err error) (status int, code, message string) {
	var invalid *food.ValidationError
	var conflict *food.ConflictError
	switch {
	case errors.As(err, &invalid):
		return http.StatusBadRequest, codeBadRequest, invalid.Message
	case errors.Is(err, workspace.ErrNotFound):
		return http.StatusNotFound, codeNotFound, msgWorkspaceNotFound
	case errors.Is(err, food.ErrRowDeleted):
		return http.StatusNotFound, food.CodeRowDeleted, msgFoodRowDeleted
	case errors.As(err, &conflict):
		msg := msgFoodGenConflict
		switch conflict.Code {
		case food.CodeIDTaken:
			msg = msgFoodIDTaken
		case food.CodeOpConflict:
			msg = msgFoodOpConflict
		}
		return http.StatusConflict, conflict.Code, msg
	}
	return 0, "", ""
}

func conflictFood(code, message string) gen.ConflictJSONResponse {
	return gen.ConflictJSONResponse(gen.ConflictError{Code: code, Message: message})
}

func notFoundFoodCode(code, message string) gen.NotFoundJSONResponse {
	return gen.NotFoundJSONResponse(errorPayload(code, message))
}

func pantryItemToAPI(it food.PantryItem) gen.FoodPantryItem { return food.PantryItemToAPI(it) }

// ListFoodPantry implements GET /api/v1/workspaces/{id}/food/pantry.
func (h *handlers) ListFoodPantry(ctx context.Context, request gen.ListFoodPantryRequestObject) (gen.ListFoodPantryResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ListFoodPantry401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	items, err := h.deps.Food.ListPantry(ctx, principal, request.Id)
	if err != nil {
		if status, code, message := pantryFailure(err); status == http.StatusNotFound {
			return gen.ListFoodPantry404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	out := gen.FoodPantryList{Items: make([]gen.FoodPantryItem, len(items))}
	for i, it := range items {
		out.Items[i] = pantryItemToAPI(it)
	}
	return gen.ListFoodPantry200JSONResponse(out), nil
}

// CreateFoodPantryItem implements POST /api/v1/workspaces/{id}/food/pantry.
func (h *handlers) CreateFoodPantryItem(ctx context.Context, request gen.CreateFoodPantryItemRequestObject) (gen.CreateFoodPantryItemResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.CreateFoodPantryItem401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.CreateFoodPantryItem400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	b := request.Body
	in := food.PantryInput{Name: b.Name, Qty: b.Qty}
	if b.Id != nil {
		in.ID = *b.Id
	}
	if b.IngredientId != nil {
		in.IngredientID = *b.IngredientId
	}
	if b.Unit != nil {
		in.Unit = *b.Unit
	}
	if b.Level != nil {
		in.Level = string(*b.Level)
	}
	if b.Location != nil {
		in.Location = string(*b.Location)
	}
	if b.ExpiresOn != nil {
		in.ExpiresOn.Time, in.ExpiresOn.Valid = b.ExpiresOn.Time, true
	}
	item, err := h.deps.Food.AddPantryItem(ctx, principal, request.Id, in)
	if err != nil {
		switch status, code, message := pantryFailure(err); status {
		case http.StatusBadRequest:
			return gen.CreateFoodPantryItem400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.CreateFoodPantryItem404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		case http.StatusConflict:
			return gen.CreateFoodPantryItem409JSONResponse{ConflictJSONResponse: conflictFood(code, message)}, nil
		}
		return nil, err
	}
	return gen.CreateFoodPantryItem201JSONResponse(pantryItemToAPI(item)), nil
}

// UpdateFoodPantryItem implements PATCH /api/v1/workspaces/{id}/food/pantry/{pid}.
func (h *handlers) UpdateFoodPantryItem(ctx context.Context, request gen.UpdateFoodPantryItemRequestObject) (gen.UpdateFoodPantryItemResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.UpdateFoodPantryItem401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.UpdateFoodPantryItem400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	b := request.Body
	up := food.PantryUpdate{Name: b.Name, Qty: b.Qty, Unit: b.Unit}
	if b.OpId != nil {
		up.OpID = *b.OpId
	}
	if b.IngredientId != nil {
		up.IngredientID = *b.IngredientId
	}
	if b.Level != nil {
		v := string(*b.Level)
		up.Level = &v
	}
	if b.Location != nil {
		v := string(*b.Location)
		up.Location = &v
	}
	if b.ExpiresOn != nil {
		up.ExpiresOn.Time, up.ExpiresOn.Valid = b.ExpiresOn.Time, true
	}
	if b.Clear != nil {
		for _, c := range *b.Clear {
			switch c {
			case "qty":
				up.ClearQty = true
			case "unit":
				up.ClearUnit = true
			case "expires_on":
				up.ClearExpires = true
			}
		}
	}
	item, err := h.deps.Food.UpdatePantryItem(ctx, principal, request.Id, request.Pid, up)
	if err != nil {
		switch status, code, message := pantryFailure(err); status {
		case http.StatusBadRequest:
			return gen.UpdateFoodPantryItem400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.UpdateFoodPantryItem404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		case http.StatusConflict:
			return gen.UpdateFoodPantryItem409JSONResponse{ConflictJSONResponse: conflictFood(code, message)}, nil
		}
		return nil, err
	}
	return gen.UpdateFoodPantryItem200JSONResponse(pantryItemToAPI(item)), nil
}

// AdjustFoodPantryItem implements POST /api/v1/workspaces/{id}/food/pantry/{pid}/adjust.
func (h *handlers) AdjustFoodPantryItem(ctx context.Context, request gen.AdjustFoodPantryItemRequestObject) (gen.AdjustFoodPantryItemResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.AdjustFoodPantryItem401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.AdjustFoodPantryItem400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	if request.Body.OpId == "" {
		return gen.AdjustFoodPantryItem400JSONResponse(errorPayload(codeBadRequest, msgFoodOpRequired)), nil
	}
	item, err := h.deps.Food.AdjustPantry(ctx, principal, request.Id, request.Pid, request.Body.OpId, request.Body.Delta)
	if err != nil {
		switch status, code, message := pantryFailure(err); status {
		case http.StatusBadRequest:
			return gen.AdjustFoodPantryItem400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.AdjustFoodPantryItem404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		case http.StatusConflict:
			return gen.AdjustFoodPantryItem409JSONResponse{ConflictJSONResponse: conflictFood(code, message)}, nil
		}
		return nil, err
	}
	return gen.AdjustFoodPantryItem200JSONResponse(pantryItemToAPI(item)), nil
}

// DeleteFoodPantryItem implements DELETE /api/v1/workspaces/{id}/food/pantry/{pid}.
func (h *handlers) DeleteFoodPantryItem(ctx context.Context, request gen.DeleteFoodPantryItemRequestObject) (gen.DeleteFoodPantryItemResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.DeleteFoodPantryItem401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if err := h.deps.Food.DeletePantryItem(ctx, principal, request.Id, request.Pid); err != nil {
		if status, code, message := pantryFailure(err); status == http.StatusNotFound {
			return gen.DeleteFoodPantryItem404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.DeleteFoodPantryItem204Response{}, nil
}

// UndoFoodPantryBatch implements
// POST /api/v1/workspaces/{id}/food/pantry/batches/{bid}/undo.
func (h *handlers) UndoFoodPantryBatch(ctx context.Context, request gen.UndoFoodPantryBatchRequestObject) (gen.UndoFoodPantryBatchResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.UndoFoodPantryBatch401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	res, err := h.deps.Food.UndoPantryBatch(ctx, principal, request.Id, request.Bid)
	if err != nil {
		if errors.Is(err, food.ErrPantryBatchNotFound) {
			return gen.UndoFoodPantryBatch404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(codeNotFound, msgFoodBatchNotFound)}, nil
		}
		if status, code, message := pantryFailure(err); status == http.StatusNotFound {
			return gen.UndoFoodPantryBatch404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.UndoFoodPantryBatch200JSONResponse{
		AlreadyUndone: res.AlreadyUndone, Undone: res.Undone, Skipped: res.Skipped,
	}, nil
}
