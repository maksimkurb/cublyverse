package shopping

import "testing"

func TestEggSubproduct(t *testing.T) {
	cases := []struct {
		name string
		role string
		ok   bool
	}{
		{"желток яичный", EggRoleYolk, true},
		{"желток куриный", EggRoleYolk, true},
		{"яичный желток", EggRoleYolk, true},
		{"белок яичный", EggRoleWhite, true},
		{"яичный белок", EggRoleWhite, true},
		{"белки куриные", EggRoleWhite, true},
		{"яйцо куриное", "", false},
		{"капуста белокочанная", "", false},
		{"белковый крем", "", false},
		{"желток", "", false},
	}
	for _, c := range cases {
		role, ok := EggSubproduct(c.name)
		if role != c.role || ok != c.ok {
			t.Errorf("EggSubproduct(%q) = %q, %v; want %q, %v", c.name, role, ok, c.role, c.ok)
		}
	}
}

func TestMergeEggNeeds(t *testing.T) {
	q := func(v float64) *float64 { return &v }
	eggKey := "ing:egg"
	products := map[string]Product{
		eggKey:          {Key: eggKey, Name: "яйцо куриное", Aisle: "dairy", PieceGrams: 55},
		"ing:yolk":      {Key: "ing:yolk", Name: "желток яичный", Aisle: "dairy", PieceGrams: 18},
		"ing:white":     {Key: "ing:white", Name: "белок яичный", Aisle: "dairy", PieceGrams: 33},
		"name:желток куриный": {Key: "name:желток куриный", Name: "желток куриный", Aisle: "other"},
		"ing:flour":     {Key: "ing:flour", Name: "мука пшеничная", Aisle: "grocery"},
	}
	egg := products[eggKey]

	t.Run("yolk and white of one egg count once", func(t *testing.T) {
		out := MergeEggNeeds([]Needed{
			{ProductKey: "ing:yolk", Qty: q(2), Unit: ""},
			{ProductKey: "ing:white", Qty: q(2), Unit: ""},
		}, products, eggKey, egg)
		if len(out) != 1 || out[0].ProductKey != eggKey || out[0].Qty == nil || *out[0].Qty != 2 || out[0].Unit != "" {
			t.Fatalf("got %+v, want one egg line of 2 pcs", out)
		}
	})

	t.Run("whole eggs add to the larger of yolks and whites", func(t *testing.T) {
		out := MergeEggNeeds([]Needed{
			{ProductKey: eggKey, Qty: q(1), Unit: "pcs"},
			{ProductKey: "ing:yolk", Qty: q(3), Unit: ""},
			{ProductKey: "ing:white", Qty: q(1), Unit: ""},
		}, products, eggKey, egg)
		if len(out) != 1 || out[0].Qty == nil || *out[0].Qty != 4 {
			t.Fatalf("got %+v, want 4 eggs", out)
		}
	})

	t.Run("grams are converted by the piece weight", func(t *testing.T) {
		out := MergeEggNeeds([]Needed{
			{ProductKey: "ing:yolk", Qty: q(36), Unit: "g"},
		}, products, eggKey, egg)
		if len(out) != 1 || out[0].Qty == nil || *out[0].Qty != 2 {
			t.Fatalf("got %+v, want 2 eggs from 36 g of yolk", out)
		}
	})

	t.Run("free-text subproduct name", func(t *testing.T) {
		out := MergeEggNeeds([]Needed{
			{ProductKey: "name:желток куриный", Qty: q(1), Unit: ""},
		}, products, eggKey, egg)
		if len(out) != 1 || out[0].ProductKey != eggKey || out[0].Qty == nil || *out[0].Qty != 1 {
			t.Fatalf("got %+v, want one egg", out)
		}
	})

	t.Run("other products stay and no egg need returns the input", func(t *testing.T) {
		in := []Needed{{ProductKey: "ing:flour", Qty: q(500), Unit: "g"}}
		out := MergeEggNeeds(in, products, eggKey, egg)
		if len(out) != 1 || out[0].ProductKey != "ing:flour" {
			t.Fatalf("got %+v, want the flour line untouched", out)
		}
	})

	t.Run("no-quantity need stays a no-quantity egg line", func(t *testing.T) {
		out := MergeEggNeeds([]Needed{
			{ProductKey: "ing:yolk", NoQty: true},
			{ProductKey: "ing:yolk", Qty: q(1), Unit: ""},
		}, products, eggKey, egg)
		if len(out) != 2 || !out[1].NoQty || out[0].Qty == nil || *out[0].Qty != 1 {
			t.Fatalf("got %+v, want one egg and one no-quantity line", out)
		}
	})
}
