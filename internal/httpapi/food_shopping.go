package httpapi

import (
	"context"
	"net/http"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
)

func shoppingLineToAPI(l food.ShoppingLine) gen.FoodShoppingLine {
	sources := make([]gen.FoodShoppingSource, 0, len(l.Sources))
	for _, s := range l.Sources {
		sources = append(sources, gen.FoodShoppingSource{RecipeId: s.RecipeID, Title: s.Title})
	}
	parts := make([]gen.FoodShoppingManualPart, 0, len(l.Manual))
	for _, m := range l.Manual {
		p := gen.FoodShoppingManualPart{
			Id: m.ID, Name: m.Name, Qty: m.Qty, AddedBy: m.AddedBy,
			AddedByName: m.AddedByName, Origin: m.Origin,
		}
		if m.Unit != "" {
			p.Unit = &m.Unit
		}
		parts = append(parts, p)
	}
	out := gen.FoodShoppingLine{
		ProductKey: l.ProductKey, Name: l.Name, Aisle: l.Aisle, AisleName: l.AisleName,
		Qty: l.Qty, NoQty: l.NoQty, Sources: sources, Manual: parts,
		Bought: l.Bought, BoughtQty: l.BoughtQty, Hidden: l.Hidden, Edited: l.Edited,
	}
	if l.Unit != "" {
		out.Unit = &l.Unit
	}
	if l.BoughtUnit != "" {
		out.BoughtUnit = &l.BoughtUnit
	}
	return out
}

func shoppingManualToAPI(m food.ShoppingManualLine) gen.FoodShoppingManual {
	out := gen.FoodShoppingManual{
		Id: m.ID, Name: m.Name, Qty: m.Qty,
		AddedBy: m.AddedBy, AddedByName: m.AddedByName, Origin: m.Origin,
	}
	day, _ := time.Parse("2006-01-02", m.Week)
	out.Week = openapi_types.Date{Time: day}
	if m.Ingredient != nil {
		out.IngredientId = m.Ingredient
	}
	if m.Unit != "" {
		out.Unit = &m.Unit
	}
	return out
}

// GetFoodShopping implements GET /api/v1/workspaces/{id}/food/shopping.
func (h *handlers) GetFoodShopping(ctx context.Context, request gen.GetFoodShoppingRequestObject) (gen.GetFoodShoppingResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetFoodShopping401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	list, err := h.deps.Food.ShoppingList(ctx, principal, request.Id, planWeekParam(request.Params.Week))
	if err != nil {
		switch status, code, message := pantryFailure(err); status {
		case http.StatusBadRequest:
			return gen.GetFoodShopping400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.GetFoodShopping404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	day, _ := time.Parse("2006-01-02", list.Week)
	out := gen.FoodShoppingList{Week: openapi_types.Date{Time: day}, Lines: make([]gen.FoodShoppingLine, 0, len(list.Lines))}
	for _, l := range list.Lines {
		out.Lines = append(out.Lines, shoppingLineToAPI(l))
	}
	return gen.GetFoodShopping200JSONResponse(out), nil
}

// CreateFoodShoppingManual implements POST /api/v1/workspaces/{id}/food/shopping/manual.
func (h *handlers) CreateFoodShoppingManual(ctx context.Context, request gen.CreateFoodShoppingManualRequestObject) (gen.CreateFoodShoppingManualResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.CreateFoodShoppingManual401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil || len(request.Body.Items) == 0 {
		return gen.CreateFoodShoppingManual400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	items := make([]food.ShoppingManualInput, 0, len(request.Body.Items))
	for _, b := range request.Body.Items {
		in := food.ShoppingManualInput{Week: b.Week.Format("2006-01-02"), Name: b.Name, Qty: b.Qty}
		if b.Id != nil {
			in.ID = *b.Id
		}
		if b.IngredientId != nil {
			in.IngredientID = *b.IngredientId
		}
		if b.Unit != nil {
			in.Unit = *b.Unit
		}
		if b.Origin != nil {
			in.Origin = *b.Origin
		}
		items = append(items, in)
	}
	created, err := h.deps.Food.CreateShoppingManualLines(ctx, principal, request.Id, items)
	if err != nil {
		switch status, code, message := pantryFailure(err); status {
		case http.StatusBadRequest:
			return gen.CreateFoodShoppingManual400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.CreateFoodShoppingManual404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		case http.StatusConflict:
			return gen.CreateFoodShoppingManual409JSONResponse{ConflictJSONResponse: conflictFood(code, message)}, nil
		}
		return nil, err
	}
	out := gen.FoodShoppingManualList{Items: make([]gen.FoodShoppingManual, 0, len(created))}
	for _, m := range created {
		out.Items = append(out.Items, shoppingManualToAPI(m))
	}
	return gen.CreateFoodShoppingManual201JSONResponse(out), nil
}

// DeleteFoodShoppingManual implements DELETE /api/v1/workspaces/{id}/food/shopping/manual/{mid}.
func (h *handlers) DeleteFoodShoppingManual(ctx context.Context, request gen.DeleteFoodShoppingManualRequestObject) (gen.DeleteFoodShoppingManualResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.DeleteFoodShoppingManual401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if err := h.deps.Food.DeleteShoppingManualLine(ctx, principal, request.Id, request.Mid); err != nil {
		if status, code, message := pantryFailure(err); status == http.StatusNotFound {
			return gen.DeleteFoodShoppingManual404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.DeleteFoodShoppingManual204Response{}, nil
}

// AdjustFoodShoppingManual implements POST /api/v1/workspaces/{id}/food/shopping/manual/{mid}/adjust.
func (h *handlers) AdjustFoodShoppingManual(ctx context.Context, request gen.AdjustFoodShoppingManualRequestObject) (gen.AdjustFoodShoppingManualResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.AdjustFoodShoppingManual401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.AdjustFoodShoppingManual400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	if request.Body.OpId == "" {
		return gen.AdjustFoodShoppingManual400JSONResponse(errorPayload(codeBadRequest, msgFoodOpRequired)), nil
	}
	line, err := h.deps.Food.AdjustShoppingManualLine(ctx, principal, request.Id, request.Mid, request.Body.OpId, request.Body.Delta)
	if err != nil {
		switch status, code, message := pantryFailure(err); status {
		case http.StatusBadRequest:
			return gen.AdjustFoodShoppingManual400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.AdjustFoodShoppingManual404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		case http.StatusConflict:
			return gen.AdjustFoodShoppingManual409JSONResponse{ConflictJSONResponse: conflictFood(code, message)}, nil
		}
		return nil, err
	}
	return gen.AdjustFoodShoppingManual200JSONResponse(shoppingManualToAPI(line)), nil
}

// SetFoodShoppingOverride implements PUT /api/v1/workspaces/{id}/food/shopping/{key}/override.
func (h *handlers) SetFoodShoppingOverride(ctx context.Context, request gen.SetFoodShoppingOverrideRequestObject) (gen.SetFoodShoppingOverrideResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.SetFoodShoppingOverride401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.SetFoodShoppingOverride400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	b := request.Body
	ov, err := h.deps.Food.SetShoppingOverride(ctx, principal, request.Id, request.Key,
		b.Week.Format("2006-01-02"), b.Qty, b.Unit, b.Hidden != nil && *b.Hidden)
	if err != nil {
		switch status, code, message := pantryFailure(err); status {
		case http.StatusBadRequest:
			return gen.SetFoodShoppingOverride400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.SetFoodShoppingOverride404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	day, _ := time.Parse("2006-01-02", ov.Week)
	out := gen.FoodShoppingOverride{ProductKey: ov.ProductKey, Week: openapi_types.Date{Time: day}, Qty: ov.Qty, Hidden: ov.Hidden}
	if ov.Unit != "" {
		out.Unit = &ov.Unit
	}
	return gen.SetFoodShoppingOverride200JSONResponse(out), nil
}

// SetFoodShoppingBought implements PUT /api/v1/workspaces/{id}/food/shopping/{key}/bought.
func (h *handlers) SetFoodShoppingBought(ctx context.Context, request gen.SetFoodShoppingBoughtRequestObject) (gen.SetFoodShoppingBoughtResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.SetFoodShoppingBought401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	if request.Body == nil {
		return gen.SetFoodShoppingBought400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	if request.Body.OpId == "" {
		return gen.SetFoodShoppingBought400JSONResponse(errorPayload(codeBadRequest, msgFoodOpRequired)), nil
	}
	b := request.Body
	p, err := h.deps.Food.SetShoppingBought(ctx, principal, request.Id, request.Key,
		b.Week.Format("2006-01-02"), b.Bought, b.OpId)
	if err != nil {
		switch status, code, message := pantryFailure(err); status {
		case http.StatusBadRequest:
			return gen.SetFoodShoppingBought400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.SetFoodShoppingBought404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		case http.StatusConflict:
			return gen.SetFoodShoppingBought409JSONResponse{ConflictJSONResponse: conflictFood(code, message)}, nil
		}
		return nil, err
	}
	day, _ := time.Parse("2006-01-02", p.Week)
	out := gen.FoodShoppingBought{ProductKey: p.ProductKey, Week: openapi_types.Date{Time: day}, Bought: p.Bought, Qty: p.Qty}
	if p.Unit != "" {
		out.Unit = &p.Unit
	}
	return gen.SetFoodShoppingBought200JSONResponse(out), nil
}

// GetFoodShoppingExport implements GET /api/v1/workspaces/{id}/food/shopping/export.
func (h *handlers) GetFoodShoppingExport(ctx context.Context, request gen.GetFoodShoppingExportRequestObject) (gen.GetFoodShoppingExportResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetFoodShoppingExport401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	text, err := h.deps.Food.ExportShoppingList(ctx, principal, request.Id, planWeekParam(request.Params.Week))
	if err != nil {
		switch status, code, message := pantryFailure(err); status {
		case http.StatusBadRequest:
			return gen.GetFoodShoppingExport400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.GetFoodShoppingExport404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.GetFoodShoppingExport200TextResponse(text), nil
}
