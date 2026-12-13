package shopping

import (
	"testing"
)

func f(v float64) *float64 { return &v }

func TestGramsSum(t *testing.T) {
	products := map[string]Product{
		"ing:carrot": {Key: "ing:carrot", Name: "морковь", Aisle: "produce", PieceGrams: 75},
	}
	entries := []Entry{{
		Dish:     Dish{RecipeID: "r1", Title: "Суп"},
		Status:   StatusPlanned,
		CookMode: CookModeCook,
		Needs: []Need{
			{ProductKey: "ing:carrot", Grams: f(300), Dish: Dish{RecipeID: "r1", Title: "Суп"}},
			{ProductKey: "ing:carrot", Qty: f(2), Unit: "pcs", Dish: Dish{RecipeID: "r1", Title: "Суп"}},
		},
	}}
	got := Build(entries, nil, products, nil, nil, nil, []string{"produce"})
	if len(got) != 1 {
		t.Fatalf("lines = %d, want 1: %+v", len(got), got)
	}
	if got[0].Qty == nil || *got[0].Qty != 450 || got[0].Unit != "g" {
		t.Errorf("qty = %v %q, want 450 g", got[0].Qty, got[0].Unit)
	}
}

func TestToTasteNotSummed(t *testing.T) {
	products := map[string]Product{
		"ing:herbs": {Key: "ing:herbs", Name: "зелень", Aisle: "produce"},
	}
	entries := []Entry{{
		Dish:     Dish{RecipeID: "r1", Title: "Суп"},
		Status:   StatusPlanned,
		CookMode: CookModeCook,
		Needs: []Need{
			{ProductKey: "ing:herbs", Qty: f(30), Unit: "g", Grams: f(30), Dish: Dish{RecipeID: "r1", Title: "Суп"}},
			{ProductKey: "ing:herbs", Dish: Dish{RecipeID: "r2", Title: "Салат"}},
		},
	}}
	got := Build(entries, nil, products, nil, nil, nil, []string{"produce"})
	if len(got) != 2 {
		t.Fatalf("lines = %d, want 2 (numeric + to-taste): %+v", len(got), got)
	}
	var numeric, plain int
	for _, l := range got {
		if l.NoQty {
			plain++
		} else {
			numeric++
		}
	}
	if numeric != 1 || plain != 1 {
		t.Errorf("numeric=%d plain=%d, want 1 and 1", numeric, plain)
	}
}

func TestDifferentUnitsStaySeparate(t *testing.T) {
	products := map[string]Product{
		"ing:flour": {Key: "ing:flour", Name: "мука", Aisle: "grocery"},
	}
	entries := []Entry{{
		Dish:     Dish{RecipeID: "r1", Title: "Блины"},
		Status:   StatusPlanned,
		CookMode: CookModeCook,
		Needs: []Need{
			{ProductKey: "ing:flour", Qty: f(2), Unit: "glass", Dish: Dish{RecipeID: "r1", Title: "Блины"}},
			{ProductKey: "ing:flour", Qty: f(3), Unit: "pcs", Dish: Dish{RecipeID: "r2", Title: "Кекс"}},
		},
	}}
	// glass without ml_grams and pcs without piece_grams: no conversion.
	got := Build(entries, nil, products, nil, nil, nil, []string{"grocery"})
	if len(got) != 2 {
		t.Fatalf("lines = %d, want 2 separate units: %+v", len(got), got)
	}
}

func TestPantrySubtraction(t *testing.T) {
	products := map[string]Product{
		"ing:milk": {Key: "ing:milk", Name: "молоко", Aisle: "dairy", MlGrams: 1},
	}
	newEntries := func() []Entry {
		return []Entry{{
			Dish:     Dish{RecipeID: "r1", Title: "Каша"},
			Status:   StatusPlanned,
			CookMode: CookModeCook,
			Needs:    []Need{{ProductKey: "ing:milk", Qty: f(500), Unit: "ml", Grams: f(500), Dish: Dish{RecipeID: "r1", Title: "Каша"}}},
		}}
	}
	tests := []struct {
		name   string
		pantry map[string][]PantryRow
		want   *float64
	}{
		{"have with qty subtracts", map[string][]PantryRow{
			"ing:milk": {{ProductKey: "ing:milk", Qty: f(200), Unit: "ml", Level: LevelHave, Recognised: true}},
		}, f(300)},
		{"have without qty closes", map[string][]PantryRow{
			"ing:milk": {{ProductKey: "ing:milk", Level: LevelHave, Recognised: true}},
		}, nil},
		{"low does not close", map[string][]PantryRow{
			"ing:milk": {{ProductKey: "ing:milk", Qty: f(200), Unit: "ml", Level: LevelLow, Recognised: true}},
		}, f(500)},
		{"out does not close", map[string][]PantryRow{
			"ing:milk": {{ProductKey: "ing:milk", Level: LevelOut, Recognised: true}},
		}, f(500)},
		{"expired does not subtract", map[string][]PantryRow{
			"ing:milk": {{ProductKey: "ing:milk", Qty: f(500), Unit: "ml", Level: LevelHave, Recognised: true, Expired: true}},
		}, f(500)},
		{"purchase rows do not subtract", map[string][]PantryRow{
			"ing:milk": {{ProductKey: "ing:milk", Qty: f(500), Unit: "ml", Level: LevelHave, Recognised: true, FromPurchase: true}},
		}, f(500)},
		{"unrecognised subtracts nothing", map[string][]PantryRow{
			"ing:milk": {{ProductKey: "ing:milk", Qty: f(500), Unit: "ml", Level: LevelHave, Recognised: false}},
		}, f(500)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Build(newEntries(), tc.pantry, products, nil, nil, nil, []string{"dairy"})
			if tc.want == nil {
				if len(got) != 0 {
					t.Fatalf("lines = %+v, want none (closed)", got)
				}
				return
			}
			if len(got) != 1 || got[0].Qty == nil || *got[0].Qty != *tc.want {
				t.Fatalf("lines = %+v, want qty %v", got, *tc.want)
			}
		})
	}
}

func TestStapleClosedUnlessOut(t *testing.T) {
	products := map[string]Product{
		"ing:salt": {Key: "ing:salt", Name: "соль", Aisle: "grocery", Staple: true},
	}
	entries := []Entry{{
		Dish:     Dish{RecipeID: "r1", Title: "Суп"},
		Status:   StatusPlanned,
		CookMode: CookModeCook,
		Needs:    []Need{{ProductKey: "ing:salt", Qty: f(5), Unit: "g", Grams: f(5), Dish: Dish{RecipeID: "r1", Title: "Суп"}}},
	}}
	if got := Build(entries, nil, products, nil, nil, nil, []string{"grocery"}); len(got) != 0 {
		t.Errorf("staple without out = %+v, want closed", got)
	}
	pantry := map[string][]PantryRow{
		"ing:salt": {{ProductKey: "ing:salt", Level: LevelOut, Recognised: true}},
	}
	if got := Build(entries, pantry, products, nil, nil, nil, []string{"grocery"}); len(got) != 1 {
		t.Errorf("staple with out = %+v, want one line", got)
	}
}

func TestSkippedCookedLeftoverGiveNothing(t *testing.T) {
	products := map[string]Product{
		"ing:carrot": {Key: "ing:carrot", Name: "морковь", Aisle: "produce", PieceGrams: 75},
	}
	mk := func(status, mode string) Entry {
		return Entry{
			Dish: Dish{RecipeID: "r1", Title: "Суп"}, Status: status, CookMode: mode,
			Needs: []Need{{ProductKey: "ing:carrot", Grams: f(100), Dish: Dish{RecipeID: "r1", Title: "Суп"}}},
		}
	}
	for _, tc := range []struct{ status, mode string }{
		{"cooked", "cook"}, {"skipped", "cook"}, {"planned", "leftover"},
	} {
		if got := Build([]Entry{mk(tc.status, tc.mode)}, nil, products, nil, nil, nil, []string{"produce"}); len(got) != 0 {
			t.Errorf("%s/%s = %+v, want nothing", tc.status, tc.mode, got)
		}
	}
	if got := Build([]Entry{mk("planned", "cook")}, nil, products, nil, nil, nil, []string{"produce"}); len(got) != 1 {
		t.Errorf("planned/cook = %+v, want one line", got)
	}
}

func TestManualMergesWithPlan(t *testing.T) {
	products := map[string]Product{
		"ing:milk": {Key: "ing:milk", Name: "молоко", Aisle: "dairy", MlGrams: 1},
	}
	entries := []Entry{{
		Dish: Dish{RecipeID: "r1", Title: "Каша"}, Status: StatusPlanned, CookMode: CookModeCook,
		Needs: []Need{{ProductKey: "ing:milk", Grams: f(500), Dish: Dish{RecipeID: "r1", Title: "Каша"}}},
	}}
	manual := []Manual{{
		ID: "m1", ProductKey: "ing:milk", Name: "молоко", Qty: f(200), Unit: "ml",
		AddedBy: "u1", AddedByName: "Максим", Origin: "manual",
	}}
	got := Build(entries, nil, products, manual, nil, nil, []string{"dairy"})
	if len(got) != 1 {
		t.Fatalf("lines = %+v, want 1 merged", got)
	}
	if got[0].Qty == nil || *got[0].Qty != 700 {
		t.Errorf("qty = %v, want 700", got[0].Qty)
	}
	if len(got[0].Manual) != 1 || got[0].Manual[0].AddedByName != "Максим" {
		t.Errorf("manual = %+v, want the author", got[0].Manual)
	}
	if len(got[0].Sources) != 1 || got[0].Sources[0].Title != "Каша" {
		t.Errorf("sources = %+v, want the dish", got[0].Sources)
	}
}

func TestOverrideSurvives(t *testing.T) {
	products := map[string]Product{
		"ing:milk": {Key: "ing:milk", Name: "молоко", Aisle: "dairy", MlGrams: 1},
	}
	overrides := map[string]Override{"ing:milk": {Qty: f(100), Unit: "g"}}
	entries := func(g float64) []Entry {
		return []Entry{{
			Dish: Dish{RecipeID: "r1", Title: "Каша"}, Status: StatusPlanned, CookMode: CookModeCook,
			Needs: []Need{{ProductKey: "ing:milk", Grams: f(g), Dish: Dish{RecipeID: "r1", Title: "Каша"}}},
		}}
	}
	for _, g := range []float64{500, 900} {
		got := Build(entries(g), nil, products, nil, overrides, nil, []string{"dairy"})
		if len(got) != 1 || got[0].Qty == nil || *got[0].Qty != 100 || !got[0].Edited {
			t.Errorf("plan %v -> %+v, want override 100", g, got)
		}
	}
	hidden := map[string]Override{"ing:milk": {Hidden: true}}
	if got := Build(entries(500), nil, products, nil, hidden, nil, []string{"dairy"}); len(got) != 1 || !got[0].Hidden {
		t.Errorf("hidden = %+v, want one hidden line", got)
	}
}

func TestAisleOrder(t *testing.T) {
	products := map[string]Product{
		"ing:a": {Key: "ing:a", Name: "молоко", Aisle: "dairy"},
		"ing:b": {Key: "ing:b", Name: "хлеб", Aisle: "bread"},
	}
	entries := []Entry{{
		Dish: Dish{RecipeID: "r1", Title: "Завтрак"}, Status: StatusPlanned, CookMode: CookModeCook,
		Needs: []Need{
			{ProductKey: "ing:a", Qty: f(1), Unit: "l", Dish: Dish{RecipeID: "r1", Title: "Завтрак"}},
			{ProductKey: "ing:b", Qty: f(1), Unit: "pcs", Dish: Dish{RecipeID: "r1", Title: "Завтрак"}},
		},
	}}
	// Space order: bread first.
	got := Build(entries, nil, products, nil, nil, nil, []string{"bread", "dairy"})
	if len(got) != 2 || got[0].Aisle != "bread" || got[1].Aisle != "dairy" {
		t.Errorf("order = %+v, want bread then dairy", got)
	}
}
