package httpapi

import (
	"errors"
	"net/http"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

func TestMarksFailure(t *testing.T) {
	entry := food.PlanEntry{ID: "e1", Day: "2026-12-14", Slot: "dinner", Title: "Борщ", Version: 2}
	tests := []struct {
		name    string
		err     error
		status  int
		code    string
		message string
		current bool
	}{
		{"invalid", &food.ValidationError{Message: "x"}, http.StatusBadRequest, codeBadRequest, "x", false},
		{"foreign space", workspace.ErrNotFound, http.StatusNotFound, codeNotFound, "", false},
		{"deleted row", food.ErrRowDeleted, http.StatusNotFound, food.CodeRowDeleted, "", false},
		{"pantry changed", food.NewConflict(food.CodePantryChanged), http.StatusConflict, food.CodePantryChanged, msgFoodGenConflict, false},
		{"stale version", &food.PlanConflictError{Code: food.CodePlanChanged, Entry: &entry}, http.StatusConflict, food.CodePlanChanged, msgFoodPlanChanged, true},
		{"already cooked", &food.PlanConflictError{Code: food.CodePlanChanged, Entry: &entry, Message: "Блюдо уже отмечено приготовленным."}, http.StatusConflict, food.CodePlanChanged, "Блюдо уже отмечено приготовленным.", true},
		{"slot taken", &food.PlanConflictError{Code: food.CodePlanChanged, Entry: &entry, Message: "Слот занят."}, http.StatusConflict, food.CodePlanChanged, "Слот занят.", true},
		{"unsafe", &food.UnsafeRecipeError{}, http.StatusConflict, food.CodeUnsafeRecipe, "", false},
		{"unknown", errors.New("boom"), 0, "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, code, message, current := marksFailure(tc.err)
			if status != tc.status || code != tc.code {
				t.Errorf("marksFailure = %d %q, want %d %q", status, code, tc.status, tc.code)
			}
			if tc.message != "" && message != tc.message {
				t.Errorf("message = %q, want %q", message, tc.message)
			}
			if (current != nil) != tc.current {
				t.Errorf("current set = %v, want %v", current != nil, tc.current)
			}
		})
	}
}

func TestCookInputOf(t *testing.T) {
	if in := cookInputOf(nil); len(in.Lines) != 0 || in.Version != nil || in.ConfirmUnsafe || in.OpID != "" {
		t.Errorf("nil body = %+v, want empty", in)
	}
	qty := float32(700)
	version := 3
	confirm := true
	op := "op-1"
	in := cookInputOf(&gen.FoodPlanCooked{
		Version: &version, ConfirmUnsafe: &confirm, OpId: &op,
		Writeoff: &[]gen.FoodWriteoffLine{
			{PantryId: "p1", Action: gen.FoodWriteoffAction(food.WriteoffSubtract), Qty: &qty},
			{PantryId: "p2", Action: gen.FoodWriteoffAction(food.WriteoffLow)},
		},
	})
	if len(in.Lines) != 2 || in.Lines[0].Qty == nil || *in.Lines[0].Qty != 700 || in.Lines[1].Qty != nil {
		t.Errorf("lines = %+v, want subtract 700 and low", in.Lines)
	}
	if in.Version == nil || *in.Version != 3 || !in.ConfirmUnsafe || in.OpID != "op-1" {
		t.Errorf("meta = %+v, want version 3 confirmed op-1", in)
	}
	if v := slotVersionOf(nil); v != nil {
		t.Errorf("nil mark body version = %v, want nil", v)
	}
	if v := slotVersionOf(&gen.FoodSlotMark{Version: &version}); v == nil || *v != 3 {
		t.Errorf("mark body version = %v, want 3", v)
	}
}

func TestWriteoffProposalToAPI(t *testing.T) {
	qty := 1000.0
	need := 450.0
	unit := "g"
	got := writeoffProposalToAPI(food.WriteoffProposal{
		PantryID: "p1", Name: "Морковь", Qty: &qty, Unit: &unit,
		Level: "have", Location: "pantry", NeedQty: &need, NeedUnit: &unit,
		Action: food.WriteoffSubtract,
	})
	if string(got.Action) != "subtract" || got.Qty == nil || *got.Qty != 1000 {
		t.Errorf("proposal = %+v, want subtract with qty", got)
	}
	if got.NeedQty == nil || *got.NeedQty != 450 || got.NeedUnit == nil || *got.NeedUnit != "g" {
		t.Errorf("need = %v %v, want 450 g", got.NeedQty, got.NeedUnit)
	}
	if got.IngredientId != nil || got.ExpiresOn != nil {
		t.Errorf("empty optionals = %+v, want nil", got)
	}
}
