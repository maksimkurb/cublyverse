package httpapi

import (
	"net/http"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
)

func TestProposalFailure(t *testing.T) {
	conflict := &food.ConflictError{Code: food.CodePlanChanged, OpIndex: 2}
	status, code, _, opIndex := proposalFailure(conflict)
	if status != http.StatusConflict || code != food.CodePlanChanged || opIndex == nil || *opIndex != 2 {
		t.Errorf("proposalFailure(plan_changed) = %d %q %+v", status, code, opIndex)
	}
	shop := &food.ConflictError{Code: food.CodeShopChanged, OpIndex: 0}
	if status, code, _, _ := proposalFailure(shop); status != http.StatusConflict || code != food.CodeShopChanged {
		t.Errorf("shop_changed = %d %q", status, code)
	}
	unsafe := &food.UnsafeRecipeError{}
	if status, code, _, _ := proposalFailure(unsafe); status != http.StatusConflict || code != food.CodeUnsafeRecipe {
		t.Errorf("unsafe = %d %q", status, code)
	}
	if status, _, _, _ := proposalFailure(&food.ValidationError{Message: "x"}); status != http.StatusBadRequest {
		t.Errorf("invalid = %d, want 400", status)
	}
}

func TestProposalToAPIKeepsShapes(t *testing.T) {
	day := "2026-12-14"
	week := "2026-12-14"
	got := proposalToAPI(food.Proposal{
		ID: "p1", WorkspaceID: "w1", AuthorID: "u1", Source: "mcp",
		Ops:      []food.ProposalOp{{Op: food.OpPlanSet, Day: &day, Slot: strPtr("dinner"), RecipeID: strPtr("r1")}},
		Memories: []food.ProposalMemory{},
		Status:   "pending", PersonalStatus: "none",
	})
	if len(got.Ops) != 1 || got.Ops[0].Day == nil || got.Ops[0].Day.Format("2006-01-02") != day {
		t.Errorf("op day = %+v", got.Ops[0])
	}
	if got.Memories == nil || got.Ops == nil {
		t.Errorf("lists must be empty, not null")
	}
	_ = week
}

func strPtr(s string) *string { return &s }
