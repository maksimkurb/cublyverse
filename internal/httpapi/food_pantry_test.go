package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

func TestPantryFailure(t *testing.T) {
	tests := []struct {
		err    error
		status int
		code   string
	}{
		{&food.ValidationError{Message: "x"}, http.StatusBadRequest, codeBadRequest},
		{workspace.ErrNotFound, http.StatusNotFound, codeNotFound},
		{fmt.Errorf("wrapped: %w", food.ErrRowDeleted), http.StatusNotFound, "row_deleted"},
		{food.NewConflict(food.CodeOpConflict), http.StatusConflict, food.CodeOpConflict},
		{food.NewConflict(food.CodeIDTaken), http.StatusConflict, food.CodeIDTaken},
		{errors.New("boom"), 0, ""},
	}
	for _, tc := range tests {
		status, code, _ := pantryFailure(tc.err)
		if status != tc.status || code != tc.code {
			t.Errorf("pantryFailure(%v) = %d %q, want %d %q", tc.err, status, code, tc.status, tc.code)
		}
	}
}

func TestPantryItemToAPIKeepsUnrecognisedNull(t *testing.T) {
	qty := 2.0
	it := food.PantryItem{FoodPantryItem: db.FoodPantryItem{
		Name: "что-то", Qty: &qty, Level: "have", Location: "pantry", UpdatedAt: time.Now(),
		ExpiresOn: pgtype.Date{Time: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC), Valid: true},
	}, Expired: true}
	got := pantryItemToAPI(it)
	if got.IngredientId != nil || got.IngredientName != nil || got.PurchaseId != nil {
		t.Errorf("unrecognised row has ids: %+v", got)
	}
	if got.ExpiresOn == nil || got.ExpiresOn.Format("2006-01-02") != "2026-12-20" || !got.Expired {
		t.Errorf("expiry = %v expired=%v", got.ExpiresOn, got.Expired)
	}
}
