package units

import "testing"

func TestBareUnit(t *testing.T) {
	tests := []struct {
		name                 string
		qty                  float64
		catalogue, household string
		want                 string
	}{
		{"milk in litres", 2, "l", "", "l"},
		{"potatoes in kilograms", 3, "kg", "", "kg"},
		{"eggs in pieces", 10, "pcs", "", "pcs"},
		{"many pieces stay pieces", 100, "pcs", "", "pcs"},
		{"butter in grams", 200, "g", "", "g"},
		{"a small number of grams stays grams", 5, "g", "", "g"},
		{"a big number of a kg product is grams", 500, "kg", "", "g"},
		{"the line is inclusive", 50, "kg", "", "g"},
		{"just below the line", 49, "kg", "", "kg"},
		{"a big number of a litre product is millilitres", 250, "l", "", "ml"},
		{"the household wins", 2, "l", "pcs", "pcs"},
		{"the household's kilograms of a gram product", 1, "g", "kg", "kg"},
		{"the household's kilograms with a big number", 300, "g", "kg", "g"},
		{"household grams of a kg product, small number", 2, "kg", "g", "kg"},
		{"household grams of a litre product, small number", 2, "l", "g", "l"},
		{"household grams of a kg product, big number", 700, "kg", "g", "g"},
		{"household grams of a counted product, small number", 10, "pcs", "g", "pcs"},
		{"household grams of a counted product, big number", 600, "pcs", "g", "g"},
		{"household pieces of a kg product, big number", 500, "kg", "pcs", "g"},
		{"household pieces of a gram product, big number", 200, "g", "pcs", "g"},
		{"household pieces of a kg product, small number", 3, "kg", "pcs", "pcs"},
		{"no catalogue unit", 2, "", "l", "l"},
		{"nothing known", 2, "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := BareUnit(tt.qty, tt.catalogue, tt.household); got != tt.want {
				t.Errorf("BareUnit(%v, %q, %q) = %q, want %q", tt.qty, tt.catalogue, tt.household, got, tt.want)
			}
		})
	}
}
