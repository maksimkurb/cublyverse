package food

import (
	"testing"

	"github.com/maksimkurb/cublyverse/internal/store/db"
)

func TestQtylessDisplay(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		optional bool
		want     string
	}{
		{"bare name, not optional", "Мука пшеничная", false, "—"},
		{"bare name, optional", "Соль", true, "по вкусу"},
		{"amount tail", "Мука пшеничная — примерно 2 стакана", false, "примерно 2 стакана"},
		{"amount tail wins over optional", "Соль — щепотка", true, "щепотка"},
		{"to-taste tail", "Соль — по вкусу", true, "по вкусу"},
		{"last separator wins", "Мука — белая — 2 стакана", false, "2 стакана"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := qtylessDisplay(tc.raw, tc.optional); got != tc.want {
				t.Errorf("qtylessDisplay(%q, %v) = %q, want %q", tc.raw, tc.optional, got, tc.want)
			}
		})
	}
}

func TestScaledCardLineDisplayQtyless(t *testing.T) {
	// Regression: a line without a quantity showed its name as the quantity.
	s := scaledCardLine{line: db.FoodRecipeCardLinesRow{Raw: "Мука пшеничная"}}
	if got := s.display(); got != "—" {
		t.Errorf("display = %q, want «—»", got)
	}
	s = scaledCardLine{line: db.FoodRecipeCardLinesRow{Raw: "Мука пшеничная — Мука"}}
	if got := s.display(); got != "Мука" {
		t.Errorf("display = %q, want the amount tail «Мука»", got)
	}
}
