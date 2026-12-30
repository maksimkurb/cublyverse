package shopping

import (
	"fmt"
	"strings"
	"testing"
)

// line is the amounts of the only row Build makes of the given lines.
func line(t *testing.T, p Product, manual ...Manual) string {
	t.Helper()
	for i := range manual {
		manual[i].ProductKey = "ing:x"
	}
	got := Build(nil, nil, map[string]Product{"ing:x": p}, manual, nil, nil, nil)
	if len(got) != 1 || got[0].Qty == nil {
		t.Fatalf("lines = %+v, want one with an amount", got)
	}
	unit := func(u string) string {
		if u == "" {
			return "pcs"
		}
		return u
	}
	out := []string{fmt.Sprintf("%g %s", *got[0].Qty, unit(got[0].Unit))}
	for _, a := range got[0].More {
		out = append(out, fmt.Sprintf("%g %s", a.Qty, unit(a.Unit)))
	}
	return strings.Join(out, " + ")
}

func TestBuildMergesInTheProductMeasure(t *testing.T) {
	milk := Product{Measure: "l", MlGrams: 1.03}
	oil := Product{Measure: "l", MlGrams: 0.92}
	mince := Product{Measure: "kg"}
	eggs := Product{Measure: "pcs", PieceGrams: 55}
	garlic := Product{Measure: "pcs", PieceGrams: 5, UnitGrams: map[string]float64{"shop": 50}}
	typed := func(q float64, u string) Manual { return Manual{Qty: f(q), Unit: u} }
	needed := func(q float64, u string) Manual { return Manual{Qty: f(q), Unit: u, Origin: originRecipe} }

	tests := []struct {
		name  string
		p     Product
		lines []Manual
		want  string
	}{
		{"milk litres and millilitres", milk, []Manual{typed(1, "l"), typed(500, "ml")}, "1.5 l"},
		{"oil litres and millilitres", oil, []Manual{typed(1, "l"), typed(200, "ml")}, "1.2 l"},
		{"milk litres and grams", milk, []Manual{typed(1, "l"), needed(206, "g")}, "1.2 l"},
		{"one entered unit stays", milk, []Manual{typed(500, "ml")}, "500 ml"},
		{"a recipe weight of a liquid", milk, []Manual{needed(206, "g")}, "200 ml"},
		{"a weighed product", mince, []Manual{typed(1, "kg"), typed(300, "g")}, "1300 g"},
		{"no density", Product{Measure: "l"}, []Manual{typed(1, "l"), typed(500, "ml")}, "1 l + 500 ml"},
		{"eggs add up", eggs, []Manual{typed(10, "pcs"), needed(4, "pcs")}, "14 pcs"},
		{"eggs with a weight", eggs, []Manual{typed(10, "pcs"), needed(110, "g")}, "12 pcs"},
		{"cloves are a head", garlic, []Manual{needed(15, "g")}, "1 pcs"},
		{"a head covers the cloves", garlic, []Manual{typed(1, "pcs"), needed(15, "g")}, "1 pcs"},
		{"many cloves are two heads", garlic, []Manual{typed(1, "pcs"), needed(20, "clove")}, "2 pcs"},
		{"heads typed twice", garlic, []Manual{typed(1, "pcs"), typed(1, "pcs")}, "2 pcs"},
		{"a typed weight stays", garlic, []Manual{typed(100, "g")}, "100 g"},
		{"packs of a gram product", Product{Measure: "g"}, []Manual{typed(2, "pcs")}, "2 pcs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := line(t, tt.p, tt.lines...); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}
