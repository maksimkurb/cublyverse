package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/a2ui"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

func errAs[T error](err error, target *T) bool { return errors.As(err, target) }

// proposalFailure classifies a proposal error: 400 (message), 404, 409 (code,
// message and op_index).
func proposalFailure(err error) (status int, code, message string, opIndex *int) {
	var invalid *food.ValidationError
	var conflict *food.ConflictError
	var unsafe *food.UnsafeRecipeError
	switch {
	case asValidation(err, &invalid):
		return http.StatusBadRequest, codeBadRequest, invalid.Message, nil
	case isWorkspaceNotFound(err):
		return http.StatusNotFound, codeNotFound, msgWorkspaceNotFound, nil
	case asConflict(err, &conflict):
		msg := msgFoodGenConflict
		switch conflict.Code {
		case food.CodePlanChanged:
			msg = msgFoodPlanChanged
		case food.CodeShopChanged:
			msg = "Список покупок изменился"
		case food.CodeUnsafeRecipe:
			unsafeMembers := ""
			if unsafe != nil {
				_ = unsafeMembers
			}
			msg = "Блюдо небезопасно для участника пространства."
		case food.CodePantryChanged:
			msg = "Строка «Дома» изменилась"
		}
		if conflict.OpIndex >= 0 {
			v := conflict.OpIndex
			opIndex = &v
		}
		return http.StatusConflict, conflict.Code, msg, opIndex
	case asUnsafe(err, &unsafe):
		return http.StatusConflict, food.CodeUnsafeRecipe, unsafeMessage(unsafe.Members), nil
	}
	return 0, "", "", nil
}

func asValidation(err error, target **food.ValidationError) bool {
	return errAs(err, target)
}

func isWorkspaceNotFound(err error) bool {
	for err != nil {
		if err == workspace.ErrNotFound {
			return true
		}
		u, ok := err.(interface{ Unwrap() []error })
		if ok {
			found := false
			for _, e := range u.Unwrap() {
				if isWorkspaceNotFound(e) {
					found = true
				}
			}
			return found
		}
		if uw, ok := err.(interface{ Unwrap() error }); ok {
			err = uw.Unwrap()
			continue
		}
		return false
	}
	return false
}

func asConflict(err error, target **food.ConflictError) bool { return errAs(err, target) }

func asUnsafe(err error, target **food.UnsafeRecipeError) bool { return errAs(err, target) }

// ListFoodProposals implements GET /api/v1/workspaces/{id}/food/proposals.
func (h *handlers) ListFoodProposals(ctx context.Context, request gen.ListFoodProposalsRequestObject) (gen.ListFoodProposalsResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ListFoodProposals401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	status := ""
	if request.Params.Status != nil {
		status = *request.Params.Status
	}
	proposals, err := h.deps.Food.ListProposals(ctx, principal, request.Id, status)
	if err != nil {
		if status, code, message, _ := proposalFailure(err); status == http.StatusBadRequest {
			return gen.ListFoodProposals400JSONResponse(errorPayload(code, message)), nil
		} else if status == http.StatusNotFound {
			return gen.ListFoodProposals404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	out := gen.FoodProposalList{Items: make([]gen.FoodProposal, 0, len(proposals))}
	for _, p := range proposals {
		out.Items = append(out.Items, proposalToAPI(p))
	}
	return gen.ListFoodProposals200JSONResponse(out), nil
}

// GetFoodProposal implements GET /api/v1/workspaces/{id}/food/proposals/{pid}.
func (h *handlers) GetFoodProposal(ctx context.Context, request gen.GetFoodProposalRequestObject) (gen.GetFoodProposalResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetFoodProposal401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	p, err := h.deps.Food.GetProposal(ctx, principal, request.Id, request.Pid)
	if err != nil {
		if status, code, message, _ := proposalFailure(err); status == http.StatusNotFound {
			return gen.GetFoodProposal404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.GetFoodProposal200JSONResponse(proposalToAPI(p)), nil
}

// GetFoodProposalA2UI implements GET /api/v1/workspaces/{id}/food/proposals/{pid}/a2ui.
// It renders one pending proposal as an A2UI v1.0 CreateSurfaceMessage with the
// Russian food catalog; accept/reject/edit actions route back to the typed API.
func (h *handlers) GetFoodProposalA2UI(ctx context.Context, request gen.GetFoodProposalA2UIRequestObject) (gen.GetFoodProposalA2UIResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetFoodProposalA2UI401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	p, err := h.deps.Food.GetProposal(ctx, principal, request.Id, request.Pid)
	if err != nil {
		if status, code, message, _ := proposalFailure(err); status == http.StatusNotFound {
			return gen.GetFoodProposalA2UI404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	raw, err := json.Marshal(a2ui.Surface(p))
	if err != nil {
		return nil, err
	}
	var out gen.FoodProposalA2UI
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return gen.GetFoodProposalA2UI200JSONResponse(out), nil
}

// ApplyFoodProposal implements POST /api/v1/workspaces/{id}/food/proposals/{pid}/apply.
func (h *handlers) ApplyFoodProposal(ctx context.Context, request gen.ApplyFoodProposalRequestObject) (gen.ApplyFoodProposalResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ApplyFoodProposal401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	var skip []int
	if request.Body != nil && request.Body.SkipMemories != nil {
		skip = *request.Body.SkipMemories
	}
	p, err := h.deps.Food.ApplyProposal(ctx, principal, request.Id, request.Pid, skip)
	if err != nil {
		switch status, code, message, opIndex := proposalFailure(err); status {
		case http.StatusBadRequest:
			return gen.ApplyFoodProposal400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.ApplyFoodProposal404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		case http.StatusConflict:
			return gen.ApplyFoodProposal409JSONResponse{ConflictJSONResponse: proposalConflict(code, message, opIndex)}, nil
		}
		return nil, err
	}
	return gen.ApplyFoodProposal200JSONResponse(proposalToAPI(p)), nil
}

// RejectFoodProposal implements POST /api/v1/workspaces/{id}/food/proposals/{pid}/reject.
func (h *handlers) RejectFoodProposal(ctx context.Context, request gen.RejectFoodProposalRequestObject) (gen.RejectFoodProposalResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.RejectFoodProposal401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	p, err := h.deps.Food.RejectProposal(ctx, principal, request.Id, request.Pid)
	if err != nil {
		if status, code, message, _ := proposalFailure(err); status == http.StatusNotFound {
			return gen.RejectFoodProposal404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.RejectFoodProposal200JSONResponse(proposalToAPI(p)), nil
}

// ApplyFoodProposalPersonal implements POST /.../apply-personal.
func (h *handlers) ApplyFoodProposalPersonal(ctx context.Context, request gen.ApplyFoodProposalPersonalRequestObject) (gen.ApplyFoodProposalPersonalResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ApplyFoodProposalPersonal401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	var skip []int
	if request.Body != nil && request.Body.SkipMemories != nil {
		skip = *request.Body.SkipMemories
	}
	p, err := h.deps.Food.ApplyPersonalProposal(ctx, principal, request.Id, request.Pid, skip)
	if err != nil {
		switch status, code, message, opIndex := proposalFailure(err); status {
		case http.StatusBadRequest:
			return gen.ApplyFoodProposalPersonal400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.ApplyFoodProposalPersonal404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		case http.StatusConflict:
			return gen.ApplyFoodProposalPersonal409JSONResponse{ConflictJSONResponse: proposalConflict(code, message, opIndex)}, nil
		}
		return nil, err
	}
	return gen.ApplyFoodProposalPersonal200JSONResponse(proposalToAPI(p)), nil
}

// DropFoodProposalPersonal implements POST /.../drop-personal.
func (h *handlers) DropFoodProposalPersonal(ctx context.Context, request gen.DropFoodProposalPersonalRequestObject) (gen.DropFoodProposalPersonalResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.DropFoodProposalPersonal401JSONResponse{UnauthorizedJSONResponse: unauthorizedFood()}, nil
	}
	p, err := h.deps.Food.DropPersonalProposal(ctx, principal, request.Id, request.Pid)
	if err != nil {
		switch status, code, message, _ := proposalFailure(err); status {
		case http.StatusBadRequest:
			return gen.DropFoodProposalPersonal400JSONResponse(errorPayload(code, message)), nil
		case http.StatusNotFound:
			return gen.DropFoodProposalPersonal404JSONResponse{NotFoundJSONResponse: notFoundFoodCode(code, message)}, nil
		}
		return nil, err
	}
	return gen.DropFoodProposalPersonal200JSONResponse(proposalToAPI(p)), nil
}

func proposalConflict(code, message string, opIndex *int) gen.ConflictJSONResponse {
	return gen.ConflictJSONResponse(gen.ConflictError{Code: code, Message: message, OpIndex: opIndex})
}

func proposalToAPI(p food.Proposal) gen.FoodProposal { return food.ProposalToAPI(p) }

func proposalOpToAPI(op food.ProposalOp) gen.FoodProposalOp { return food.ProposalOpToAPI(op) }
