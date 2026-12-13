package nutrition

import (
	"math"
	"slices"
	"testing"
)

func f(v float64) *float64 { return &v }
func n(v int32) *int32     { return &v }

func near(got *float64, want float64) bool { return got != nil && math.Abs(*got-want) < 1e-9 }

// veg is 100 g of something with 20 kcal, 1 g protein, 0.5 g fat, 4 g carbs and 2 g fibre.
var veg = &Per100{Kcal: f(20), Protein: f(1), Fat: f(0.5), Carbs: f(4), Fiber: f(2)}

func TestPortion(t *testing.T) {
	tests := []struct {
		name     string
		lines    []Line
		servings *int32
		fiber    *float64 // nil: unknown
		partial  bool
		complete bool
		kcal     *float64
	}{
		{"all lines count", []Line{{Per100: veg, Grams: f(300)}, {Per100: veg, Grams: f(100)}}, n(2), f(4), false, true, f(40)},
		{"a line without grams is a gap", []Line{{Per100: veg, Grams: f(200)}, {Per100: veg}}, n(1), f(4), true, false, f(40)},
		{"an unmatched line is a gap", []Line{{Per100: veg, Grams: f(200)}, {Grams: f(50)}}, n(1), f(4), true, false, f(40)},
		{"salt to taste is not a gap", []Line{{Per100: veg, Grams: f(200)}, {Per100: veg, Optional: true}, {Optional: true}}, n(1), f(4), false, true, f(40)},
		{"no fibre data is a gap for fibre only", []Line{
			{Per100: veg, Grams: f(100)},
			{Per100: &Per100{Kcal: f(100), Protein: f(0), Fat: f(0), Carbs: f(0)}, Grams: f(100)},
		}, n(1), f(2), true, true, f(120)},
		{"servings unknown", []Line{{Per100: veg, Grams: f(100)}}, nil, nil, false, false, nil},
		{"servings zero", []Line{{Per100: veg, Grams: f(100)}}, n(0), nil, false, false, nil},
		{"nothing counts", []Line{{Per100: veg}, {Grams: f(10)}}, n(2), nil, false, false, nil},
		{"no lines", nil, n(2), nil, false, false, nil},
		{"an absurd amount is thrown away", []Line{{Per100: veg, Grams: f(1500000)}, {Per100: veg, Grams: f(100)}}, n(6), nil, false, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Portion(tt.lines, tt.servings)
			if (tt.fiber == nil) != (r.Fiber == nil) || (tt.fiber != nil && !near(r.Fiber, *tt.fiber)) {
				t.Errorf("fiber = %v, want %v", r.Fiber, tt.fiber)
			}
			if r.FiberPartial != tt.partial && tt.fiber != nil {
				t.Errorf("fiber partial = %v, want %v", r.FiberPartial, tt.partial)
			}
			if r.MacrosComplete != tt.complete {
				t.Errorf("macros complete = %v, want %v", r.MacrosComplete, tt.complete)
			}
			if (tt.kcal == nil) != (r.Kcal == nil) || (tt.kcal != nil && !near(r.Kcal, *tt.kcal)) {
				t.Errorf("kcal = %v, want %v", r.Kcal, tt.kcal)
			}
		})
	}
}

func TestLabels(t *testing.T) {
	tests := []struct {
		name       string
		fiber, fat *float64
		want       []string
	}{
		{"both", f(5), f(10), []string{LabelFiberHigh, LabelLowFat}},
		{"just under the fibre line", f(4.99), f(10.01), []string{}},
		{"fibre only", f(7), f(25), []string{LabelFiberHigh}},
		{"fat only", f(1), f(3), []string{LabelLowFat}},
		{"unknown values earn nothing", nil, nil, []string{}},
		{"zero fat", nil, f(0), []string{LabelLowFat}},
	}
	for _, tt := range tests {
		if got := Labels(tt.fiber, tt.fat); !slices.Equal(got, tt.want) {
			t.Errorf("%s: Labels = %v, want %v", tt.name, got, tt.want)
		}
	}
}
