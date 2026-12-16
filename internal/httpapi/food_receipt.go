package httpapi

import (
	"context"
	"net/http"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
)

// ParseFoodReceipt implements POST /api/v1/workspaces/{id}/food/pantry/receipt/parse.
func (h *handlers) ParseFoodReceipt(ctx context.Context, request gen.ParseFoodReceiptRequestObject) (gen.ParseFoodReceiptResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ParseFoodReceipt401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.ParseFoodReceipt400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	res, err := h.deps.Food.ParseReceipt(ctx, principal, request.Id, request.Body.Qr)
	if err != nil {
		switch status, code, message := pantryFailure(err); status {
		case http.StatusBadRequest:
			return gen.ParseFoodReceipt400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.ParseFoodReceipt404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	out := gen.FoodReceiptParse{
		Merchant: res.Merchant, Date: res.Date, Total: res.Total, Skipped: res.Skipped,
		Items: make([]gen.FoodReceiptItem, 0, len(res.Items)),
	}
	for _, it := range res.Items {
		out.Items = append(out.Items, gen.FoodReceiptItem{
			IngredientId: it.IngredientID, Name: it.Name, RawName: it.RawName,
			Qty: it.Qty, Unit: it.Unit,
		})
	}
	return gen.ParseFoodReceipt200JSONResponse(out), nil
}

// ApplyFoodReceipt implements POST /api/v1/workspaces/{id}/food/pantry/receipt/apply.
func (h *handlers) ApplyFoodReceipt(ctx context.Context, request gen.ApplyFoodReceiptRequestObject) (gen.ApplyFoodReceiptResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ApplyFoodReceipt401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.ApplyFoodReceipt400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	items := make([]food.ReceiptApplyItem, 0, len(request.Body.Items))
	for _, b := range request.Body.Items {
		it := food.ReceiptApplyItem{IngredientID: b.IngredientId, Qty: b.Qty}
		if b.Unit != nil {
			it.Unit = *b.Unit
		}
		items = append(items, it)
	}
	res, err := h.deps.Food.ApplyReceiptItems(ctx, principal, request.Id, items)
	if err != nil {
		switch status, code, message := pantryFailure(err); status {
		case http.StatusBadRequest:
			return gen.ApplyFoodReceipt400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.ApplyFoodReceipt404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.ApplyFoodReceipt200JSONResponse(gen.FoodReceiptApplyResult{Saved: res.Saved}), nil
}
