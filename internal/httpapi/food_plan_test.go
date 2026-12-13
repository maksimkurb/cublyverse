package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

func TestPlanFailure(t *testing.T) {
	anna := food.UnsafeMember{UserID: "u1", DisplayName: "Аня"}
	entry := food.PlanEntry{ID: "e1", Day: "2026-12-14", Slot: "dinner", Title: "Борщ", Version: 2}
	tests := []struct {
		err     error
		status  int
		code    string
		current bool
	}{
		{&food.ValidationError{Message: "x"}, http.StatusBadRequest, codeBadRequest, false},
		{workspace.ErrNotFound, http.StatusNotFound, codeNotFound, false},
		{fmt.Errorf("wrapped: %w", food.ErrRowDeleted), http.StatusNotFound, "row_deleted", false},
		{food.NewConflict(food.CodePantryChanged), http.StatusConflict, food.CodePantryChanged, false},
		{&food.PlanConflictError{Code: food.CodePlanChanged}, http.StatusConflict, food.CodePlanChanged, false},
		{&food.PlanConflictError{Code: food.CodePlanChanged, Entry: &entry}, http.StatusConflict, food.CodePlanChanged, true},
		{&food.UnsafeRecipeError{Members: []food.UnsafeMember{anna}}, http.StatusConflict, food.CodeUnsafeRecipe, false},
		{errors.New("boom"), 0, "", false},
	}
	for _, tc := range tests {
		status, code, _, current := planFailure(tc.err)
		if status != tc.status || code != tc.code {
			t.Errorf("planFailure(%v) = %d %q, want %d %q", tc.err, status, code, tc.status, tc.code)
		}
		if (current != nil) != tc.current {
			t.Errorf("planFailure(%v) current set = %v, want %v", tc.err, current != nil, tc.current)
		}
	}
}

func TestUnsafeMessage(t *testing.T) {
	if got := unsafeMessage(nil); got != "Блюдо небезопасно для участника пространства." {
		t.Errorf("empty = %q", got)
	}
	members := []food.UnsafeMember{{UserID: "u1", DisplayName: "Аня"}, {UserID: "u2"}}
	if got := unsafeMessage(members); got != "Небезопасно для Аня." {
		t.Errorf("named = %q", got)
	}
}

func TestPlanEntryToAPIKeepsNulls(t *testing.T) {
	got := planEntryToAPI(food.PlanEntry{
		ID: "e1", Day: "2026-12-14", Slot: "dinner", Title: "Борщ",
		Servings: 2, Status: food.PlanPlanned, Version: 1,
		UnsafeFor: []food.UnsafeMember{}, MissingEquipment: []string{},
	})
	if string(got.Slot) != "dinner" || string(got.Status) != "planned" {
		t.Errorf("slot/status = %s/%s", got.Slot, got.Status)
	}
	if got.RecipeId != nil || got.Warning != nil {
		t.Errorf("deleted recipe entry has ids: %+v", got)
	}
	if got.Day.Format("2006-01-02") != "2026-12-14" {
		t.Errorf("day = %v", got.Day)
	}
	if got.UnsafeFor == nil || got.MissingEquipment == nil {
		t.Errorf("lists must be empty, not null: %+v", got)
	}
}

func TestPlanEntryToAPICookAhead(t *testing.T) {
	link := "cook-id"
	got := planEntryToAPI(food.PlanEntry{
		ID: "e1", Day: "2026-12-15", Slot: "dinner", Title: "Борщ",
		Servings: 2, Status: food.PlanPlanned, Version: 1,
		CookMode: food.CookModeLeftover, LeftoverOf: &link,
		UnsafeFor: []food.UnsafeMember{}, MissingEquipment: []string{},
	})
	if string(got.CookMode) != "leftover" {
		t.Errorf("cook_mode = %s, want leftover", got.CookMode)
	}
	if got.LeftoverOf == nil || *got.LeftoverOf != "cook-id" {
		t.Errorf("leftover_of = %v, want the cook id", got.LeftoverOf)
	}

	plain := planEntryToAPI(food.PlanEntry{
		ID: "e2", Day: "2026-12-14", Slot: "dinner", Title: "Борщ",
		Servings: 6, Status: food.PlanPlanned, Version: 1,
		CookMode:  food.CookModeCook,
		UnsafeFor: []food.UnsafeMember{}, MissingEquipment: []string{},
	})
	if string(plain.CookMode) != "cook" || plain.LeftoverOf != nil {
		t.Errorf("cook = %+v, want cook mode without a link", plain)
	}
}

func TestPlanCommentToAPISlot(t *testing.T) {
	slot := "dinner"
	withSlot := planCommentToAPI(food.PlanComment{
		ID: "c1", Day: "2026-12-14", Slot: &slot, Text: "плов?",
		Author: food.CommentAuthor{UserID: "u1", DisplayName: "Аня"},
	})
	if withSlot.Slot == nil || string(*withSlot.Slot) != "dinner" {
		t.Errorf("slot = %+v, want dinner", withSlot.Slot)
	}
	dayLevel := planCommentToAPI(food.PlanComment{
		ID: "c2", Day: "2026-12-14", Text: "в пятницу побыстрее",
		Author: food.CommentAuthor{UserID: "u1"},
	})
	if dayLevel.Slot != nil {
		t.Errorf("day comment slot = %+v, want absent", dayLevel.Slot)
	}
}
