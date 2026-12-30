package shopping

import (
	"math"
	"testing"
)

func f(v float64) *float64 { return &v }

func TestPlanNeedsGramsAndToTaste(t *testing.T) {
	products := map[string]Product{
		"ing:carrot": {Key: "ing:carrot", Name: "морковь", Aisle: "produce", PieceGrams: 75},
		"ing:herbs":  {Key: "ing:herbs", Name: "зелень", Aisle: "produce"},
	}
	entries := []Entry{{
		Dish:     Dish{RecipeID: "r1", Title: "Суп"},
		Status:   StatusPlanned,
		CookMode: CookModeCook,
		Needs: []Need{
			{ProductKey: "ing:carrot", Grams: f(300), Dish: Dish{RecipeID: "r1", Title: "Суп"}},
			{ProductKey: "ing:carrot", Qty: f(2), Unit: "pcs", Dish: Dish{RecipeID: "r1", Title: "Суп"}},
			{ProductKey: "ing:herbs", Qty: f(30), Unit: "g", Grams: f(30), Dish: Dish{RecipeID: "r1", Title: "Суп"}},
			{ProductKey: "ing:herbs", Dish: Dish{RecipeID: "r2", Title: "Салат"}},
		},
	}}
	got := PlanNeeds(entries, products, []string{"produce"})
	// carrot 450 g; herbs 30 g + a separate "по вкусу" row.
	if len(got) != 3 {
		t.Fatalf("needed = %+v, want 3", got)
	}
	carrot := findNeeded(got, "ing:carrot", false)
	if carrot == nil || carrot.Qty == nil || *carrot.Qty != 450 || carrot.Unit != "g" {
		t.Errorf("carrot = %+v, want 450 g", carrot)
	}
	herbsPlain := findNeeded(got, "ing:herbs", true)
	if herbsPlain == nil {
		t.Errorf("herbs no-qty row missing: %+v", got)
	}
}

func TestPlanNeedsDifferentUnitsStaySeparate(t *testing.T) {
	products := map[string]Product{
		"ing:flour": {Key: "ing:flour", Name: "мука", Aisle: "grocery"},
	}
	entries := []Entry{{
		Dish:     Dish{RecipeID: "r1", Title: "Блины"},
		Status:   StatusPlanned,
		CookMode: CookModeCook,
		Needs: []Need{
			{ProductKey: "ing:flour", Qty: f(2), Unit: "glass", Dish: Dish{RecipeID: "r1"}},
			{ProductKey: "ing:flour", Qty: f(3), Unit: "pcs", Dish: Dish{RecipeID: "r2"}},
		},
	}}
	got := PlanNeeds(entries, products, []string{"grocery"})
	if len(got) != 2 {
		t.Fatalf("needed = %+v, want two separate units", got)
	}
}

func TestPlanNeedsSkipsCookedSkippedLeftover(t *testing.T) {
	products := map[string]Product{
		"ing:carrot": {Key: "ing:carrot", Name: "морковь", Aisle: "produce"},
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
		if got := PlanNeeds([]Entry{mk(tc.status, tc.mode)}, products, nil); len(got) != 0 {
			t.Errorf("%s/%s = %+v, want nothing", tc.status, tc.mode, got)
		}
	}
	if got := PlanNeeds([]Entry{mk("planned", "cook")}, products, nil); len(got) != 1 {
		t.Errorf("planned/cook = %+v, want one line", got)
	}
}

func TestBuildIsExplicitOnly(t *testing.T) {
	products := map[string]Product{
		"ing:carrot": {Key: "ing:carrot", Name: "морковь", Aisle: "produce"},
	}
	entries := []Entry{{
		Dish: Dish{RecipeID: "r1", Title: "Суп"}, Status: StatusPlanned, CookMode: CookModeCook,
		Needs: []Need{{ProductKey: "ing:carrot", Grams: f(300), Dish: Dish{RecipeID: "r1", Title: "Суп"}}},
	}}
	// A plan need alone never creates a shopping row.
	if got := Build(entries, nil, products, nil, nil, nil, []string{"produce"}); len(got) != 0 {
		t.Fatalf("lines without explicit rows = %+v, want none", got)
	}
	// An explicit row gives the row and the plan only annotates it.
	manual := []Manual{{ID: "m1", ProductKey: "ing:carrot", Name: "морковь", Qty: f(100), Unit: "g", Origin: "manual"}}
	got := Build(entries, nil, products, manual, nil, nil, []string{"produce"})
	if len(got) != 1 {
		t.Fatalf("lines = %+v, want 1 explicit line", got)
	}
	if got[0].Qty == nil || *got[0].Qty != 100 {
		t.Errorf("qty = %v, want 100 (explicit only, plan not added)", got[0].Qty)
	}
	if len(got[0].Sources) != 1 || got[0].Sources[0].Title != "Суп" {
		t.Errorf("sources = %+v, want the dish annotation", got[0].Sources)
	}
}

func TestBuildManualGramsAndUnits(t *testing.T) {
	products := map[string]Product{
		"ing:carrot": {Key: "ing:carrot", Name: "морковь", Aisle: "produce", PieceGrams: 75},
		"ing:flour":  {Key: "ing:flour", Name: "мука", Aisle: "grocery"},
	}
	manual := []Manual{
		{ID: "m1", ProductKey: "ing:carrot", Name: "морковь", Qty: f(300), Unit: "g"},
		{ID: "m2", ProductKey: "ing:carrot", Name: "морковь", Qty: f(2), Unit: "pcs"},
		{ID: "m3", ProductKey: "ing:flour", Name: "мука", Qty: f(2), Unit: "glass"},
		{ID: "m4", ProductKey: "ing:flour", Name: "мука", Qty: f(3), Unit: "pcs"},
	}
	got := Build(nil, nil, products, manual, nil, nil, []string{"produce", "grocery"})
	if carrot := findLine(got, "ing:carrot", false); carrot == nil || carrot.Qty == nil || *carrot.Qty != 450 || carrot.Unit != "g" {
		t.Errorf("carrot = %+v, want 450 g", carrot)
	}
	flour := findLine(got, "ing:flour", false)
	if len(got) != 2 || flour == nil || flour.Unit != "glass" || len(flour.More) != 1 || flour.More[0] != (Amount{Qty: 3}) {
		t.Errorf("lines = %+v, want one flour row: 2 glass + 3", got)
	}
}

func TestBuildPreservesSingleUnitWithoutDensityConversion(t *testing.T) {
	products := map[string]Product{
		"ing:kefir": {Key: "ing:kefir", Name: "кефир", Aisle: "dairy", MlGrams: 1.03},
	}
	manual := []Manual{
		{ID: "m1", ProductKey: "ing:kefir", Name: "Кефир", Qty: f(500), Unit: "ml", Origin: "manual"},
	}
	got := Build(nil, nil, products, manual, nil, nil, []string{"dairy"})
	if len(got) != 1 || got[0].Qty == nil || math.Abs(*got[0].Qty-500) > 1e-9 || got[0].Unit != "ml" {
		t.Fatalf("lines = %+v, want one 500 ml line (not 515 g)", got)
	}
	// Two ml parts of the same product add up in ml as well.
	manual = append(manual, Manual{ID: "m2", ProductKey: "ing:kefir", Name: "Кефир", Qty: f(250), Unit: "ml", Origin: "recipe"})
	got = Build(nil, nil, products, manual, nil, nil, []string{"dairy"})
	if len(got) != 1 || got[0].Qty == nil || math.Abs(*got[0].Qty-750) > 1e-9 || got[0].Unit != "ml" {
		t.Fatalf("lines = %+v, want one 750 ml line", got)
	}
}

func TestBuildManualToTaste(t *testing.T) {
	products := map[string]Product{
		"ing:herbs": {Key: "ing:herbs", Name: "зелень", Aisle: "produce"},
	}
	manual := []Manual{
		{ID: "m1", ProductKey: "ing:herbs", Name: "зелень", Qty: f(30), Unit: "g"},
		{ID: "m2", ProductKey: "ing:herbs", Name: "зелень"},
	}
	got := Build(nil, nil, products, manual, nil, nil, []string{"produce"})
	if len(got) != 1 || got[0].Qty == nil || *got[0].Qty != 30 || got[0].NoQty {
		t.Fatalf("lines = %+v, want one 30 g row", got)
	}
}

func TestBuildOverrideReplacesTotalAndHidden(t *testing.T) {
	products := map[string]Product{
		"ing:milk": {Key: "ing:milk", Name: "молоко", Aisle: "dairy", MlGrams: 1},
	}
	manual := []Manual{{ID: "m1", ProductKey: "ing:milk", Name: "молоко", Qty: f(500), Unit: "ml"}}
	overrides := map[string]Override{"ing:milk": {Qty: f(100), Unit: "g"}}
	got := Build(nil, nil, products, manual, overrides, nil, []string{"dairy"})
	if len(got) != 1 || got[0].Qty == nil || *got[0].Qty != 100 || got[0].Unit != "g" || !got[0].Edited {
		t.Fatalf("edited = %+v, want override 100 g", got)
	}
	hidden := map[string]Override{"ing:milk": {Hidden: true}}
	got = Build(nil, nil, products, manual, hidden, nil, []string{"dairy"})
	if len(got) != 1 || !got[0].Hidden || got[0].Qty == nil || *got[0].Qty != 500 {
		t.Errorf("hidden = %+v, want hidden row with 500", got)
	}
}

func TestBuildHaveAnnotation(t *testing.T) {
	products := map[string]Product{
		"ing:milk": {Key: "ing:milk", Name: "молоко", Aisle: "dairy", MlGrams: 1},
		"ing:salt": {Key: "ing:salt", Name: "соль", Aisle: "grocery", Staple: true},
	}
	manual := []Manual{
		{ID: "m1", ProductKey: "ing:milk", Name: "молоко", Qty: f(500), Unit: "ml"},
		{ID: "m2", ProductKey: "ing:salt", Name: "соль", Qty: f(5), Unit: "g"},
	}
	tests := []struct {
		name   string
		pantry map[string][]PantryRow
		milk   string
		salt   string
	}{
		{"nothing at home", nil, HaveNone, HaveNone}, // a staple too needs a row
		{"have with qty covers", map[string][]PantryRow{
			"ing:milk": {{ProductKey: "ing:milk", Qty: f(500), Unit: "ml", Level: LevelHave, Recognised: true}},
		}, HaveHave, HaveNone},
		{"have partial is low", map[string][]PantryRow{
			"ing:milk": {{ProductKey: "ing:milk", Qty: f(200), Unit: "ml", Level: LevelHave, Recognised: true}},
		}, HaveLow, HaveNone},
		{"have without qty covers", map[string][]PantryRow{
			"ing:milk": {{ProductKey: "ing:milk", Level: LevelHave, Recognised: true}},
		}, HaveHave, HaveNone},
		{"low mark only", map[string][]PantryRow{
			"ing:milk": {{ProductKey: "ing:milk", Level: LevelLow, Recognised: true}},
		}, HaveLow, HaveNone},
		{"out only", map[string][]PantryRow{
			"ing:milk": {{ProductKey: "ing:milk", Level: LevelOut, Recognised: true}},
			"ing:salt": {{ProductKey: "ing:salt", Level: LevelOut, Recognised: true}},
		}, HaveNone, HaveNone},
		{"expired and unrecognised ignored", map[string][]PantryRow{
			"ing:milk": {{ProductKey: "ing:milk", Qty: f(500), Unit: "ml", Level: LevelHave, Recognised: true, Expired: true},
				{ProductKey: "ing:milk", Qty: f(500), Unit: "ml", Level: LevelHave, Recognised: false}},
		}, HaveNone, HaveNone},
		{"staple with a row, used-up milk", map[string][]PantryRow{
			"ing:milk": {{ProductKey: "ing:milk", Qty: f(7e-7), Unit: "g", Level: LevelHave, Recognised: true}},
			"ing:salt": {{ProductKey: "ing:salt", Level: LevelHave, Recognised: true}},
		}, HaveNone, HaveHave},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Build(nil, tc.pantry, products, manual, nil, nil, []string{"dairy", "grocery"})
			milk := findLine(got, "ing:milk", false)
			salt := findLine(got, "ing:salt", false)
			if milk == nil || milk.Have != tc.milk {
				t.Errorf("milk have = %+v, want %q", milk, tc.milk)
			}
			if salt == nil || salt.Have != tc.salt {
				t.Errorf("salt have = %+v, want %q", salt, tc.salt)
			}
		})
	}
}

func TestBuildPurchasesAndAisleOrder(t *testing.T) {
	products := map[string]Product{
		"ing:a": {Key: "ing:a", Name: "молоко", Aisle: "dairy"},
		"ing:b": {Key: "ing:b", Name: "хлеб", Aisle: "bread"},
	}
	manual := []Manual{
		{ID: "m1", ProductKey: "ing:a", Name: "молоко", Qty: f(1), Unit: "l"},
		{ID: "m2", ProductKey: "ing:b", Name: "хлеб", Qty: f(1), Unit: "pcs"},
	}
	purchases := map[string]Purchase{"ing:a": {Qty: f(1), Unit: "l"}}
	got := Build(nil, nil, products, manual, nil, purchases, []string{"bread", "dairy"})
	if len(got) != 2 || got[0].Aisle != "bread" || got[1].Aisle != "dairy" {
		t.Fatalf("order = %+v, want bread then dairy", got)
	}
	milk := findLine(got, "ing:a", false)
	if milk == nil || !milk.Bought || milk.BoughtQty == nil || *milk.BoughtQty != 1 {
		t.Errorf("milk = %+v, want bought", milk)
	}
}

func TestBuildSourcesOnlyFromPlannedCook(t *testing.T) {
	products := map[string]Product{
		"ing:carrot": {Key: "ing:carrot", Name: "морковь", Aisle: "produce"},
	}
	manual := []Manual{{ID: "m1", ProductKey: "ing:carrot", Name: "морковь", Qty: f(100), Unit: "g"}}
	entries := []Entry{
		{Dish: Dish{RecipeID: "r1", Title: "Суп"}, Status: "cooked", CookMode: CookModeCook,
			Needs: []Need{{ProductKey: "ing:carrot", Grams: f(100), Dish: Dish{RecipeID: "r1", Title: "Суп"}}}},
		{Dish: Dish{RecipeID: "r2", Title: "Остатки"}, Status: StatusPlanned, CookMode: "leftover",
			Needs: []Need{{ProductKey: "ing:carrot", Grams: f(100), Dish: Dish{RecipeID: "r2", Title: "Остатки"}}}},
	}
	got := Build(entries, nil, products, manual, nil, nil, []string{"produce"})
	if len(got) != 1 {
		t.Fatalf("lines = %+v, want 1 explicit line", got)
	}
	if len(got[0].Sources) != 0 {
		t.Errorf("sources = %+v, want none from cooked/leftover", got[0].Sources)
	}
}

func findNeeded(got []Needed, key string, noQty bool) *Needed {
	for i := range got {
		if got[i].ProductKey == key && got[i].NoQty == noQty {
			return &got[i]
		}
	}
	return nil
}

func findLine(got []Line, key string, noQty bool) *Line {
	for i := range got {
		if got[i].ProductKey == key && got[i].NoQty == noQty {
			return &got[i]
		}
	}
	return nil
}
