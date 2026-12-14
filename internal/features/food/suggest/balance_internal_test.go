package suggest

import (
	"math"
	"strings"
	"testing"
	"time"
)

// The protein preset saturates at ProteinGoalG and the light preset ramps
// between LightKcalFreeG and LightKcalFullG; unknown values score nothing.
func TestBalancePresetContribs(t *testing.T) {
	day := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	protein := 40.0
	kcal := 800.0
	c := Candidate{ID: "x", Group: "g-x", Title: "Блюдо", DishType: "main", Protein: "beef", Cuisine: "russian", RatingBayes: 4, ProteinG: &protein, Kcal: &kcal}

	_, out := scoreOne(c, day, nil, nil, 0, BalanceProtein, 7)
	found := false
	for _, contrib := range out {
		if contrib.reason == "белок 40 г" && math.Abs(contrib.points-ProteinGoalWeight) < 1e-9 {
			found = true
		}
	}
	if !found {
		t.Fatalf("protein preset contribs = %+v, want a full белок bonus", out)
	}

	_, out = scoreOne(c, day, nil, nil, 0, BalanceLight, 7)
	found = false
	for _, contrib := range out {
		if contrib.reason == "калорийно" && math.Abs(contrib.points+LightKcalWeight) < 1e-9 {
			found = true
		}
	}
	if !found {
		t.Fatalf("light preset contribs = %+v, want a full калорийно penalty", out)
	}

	// Unknown protein/kcal: no preset contrib at all.
	unknown := c
	unknown.ProteinG, unknown.Kcal = nil, nil
	for _, balance := range []string{BalanceProtein, BalanceLight} {
		_, out = scoreOne(unknown, day, nil, nil, 0, balance, 7)
		for _, contrib := range out {
			if contrib.reason == "калорийно" || strings.HasPrefix(contrib.reason, "белок") {
				t.Fatalf("balance=%q unknown value scored: %+v", balance, out)
			}
		}
	}

	// Below the light ramp and at half protein: half bonus, no penalty.
	half := 20.0
	lightKcal := 350.0
	c2 := c
	c2.ProteinG, c2.Kcal = &half, &lightKcal
	_, out = scoreOne(c2, day, nil, nil, 0, BalanceProtein, 7)
	found = false
	for _, contrib := range out {
		if contrib.reason == "белок 20 г" && math.Abs(contrib.points-1) < 1e-9 {
			found = true
		}
	}
	if !found {
		t.Fatalf("half protein contribs = %+v, want белок 20 г at half weight", out)
	}
	_, out = scoreOne(c2, day, nil, nil, 0, BalanceLight, 7)
	for _, contrib := range out {
		if contrib.reason == "калорийно" {
			t.Fatalf("350 kcal penalised: %+v", out)
		}
	}
}
