package importer_test

import (
	"math"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
)

func TestPovarenokRating(t *testing.T) {
	i := func(n int) *int { return &n }
	tests := []struct {
		name  string
		likes *int
		views int64
		wantR float64
		wantN int
		ok    bool
	}{
		{"no likes known", nil, 1000, 0, 0, false},
		{"no views", i(10), 0, 0, 0, false},
		{"zero likes", i(0), 1000, 3.5, 0, true},
		{"15 per 1000 views is halfway", i(15), 1000, 4.15, 1, true},
		{"30 per 1000 views is the top", i(30), 1000, 4.8, 3, true},
		{"above the cap stays at the top", i(900), 1000, 4.8, 90, true},
		{"many likes, few per view", i(3000), 1_000_000, 3.5 + 1.3*3.0/30, 300, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, n, ok := importer.PovarenokRating(tt.likes, tt.views)
			if ok != tt.ok || n != tt.wantN || math.Abs(r-tt.wantR) > 1e-9 {
				t.Errorf("= %v, %d, %v; want %v, %d, %v", r, n, ok, tt.wantR, tt.wantN, tt.ok)
			}
		})
	}
}

func TestBayes(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	const m = 4.0
	if got := importer.Bayes(nil, 0, m); got != m {
		t.Errorf("no rating = %v, want the mean %v", got, m)
	}
	if got := importer.Bayes(f(5), 0, m); got != m {
		t.Errorf("no votes = %v, want the mean %v", got, m)
	}
	few, many := importer.Bayes(f(4.9), 3, m), importer.Bayes(f(4.7), 3000, m)
	if few >= many {
		t.Errorf("4.9 with 3 votes (%v) must rank below 4.7 with 3000 votes (%v)", few, many)
	}
	if want := (50*m + 3*4.9) / 53; math.Abs(few-want) > 1e-9 {
		t.Errorf("4.9 with 3 votes = %v, want %v", few, want)
	}
}
