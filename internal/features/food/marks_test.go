package food

import (
	"testing"
	"time"
)

// Unit tests of the slot-mark helpers (F6-4): write-off validation, the grams
// round trip and the move window. Database behaviour lives in
// marks_integration_test.go.
func TestValidateWriteoffLine(t *testing.T) {
	qty := 100.0
	neg := -1.0
	tests := []struct {
		name    string
		line    WriteoffLine
		wantErr bool
	}{
		{"subtract without qty", WriteoffLine{PantryID: "x", Action: WriteoffSubtract}, false},
		{"subtract with qty", WriteoffLine{PantryID: "x", Action: WriteoffSubtract, Qty: &qty}, false},
		{"low", WriteoffLine{PantryID: "x", Action: WriteoffLow}, false},
		{"out", WriteoffLine{PantryID: "x", Action: WriteoffOut}, false},
		{"remove", WriteoffLine{PantryID: "x", Action: WriteoffRemove}, false},
		{"unknown action", WriteoffLine{PantryID: "x", Action: "fry"}, true},
		{"negative qty", WriteoffLine{PantryID: "x", Action: WriteoffSubtract, Qty: &neg}, true},
		{"qty with low", WriteoffLine{PantryID: "x", Action: WriteoffLow, Qty: &qty}, true},
		{"empty pantry", WriteoffLine{Action: WriteoffSubtract}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateWriteoffLine(tc.line); (err != nil) != tc.wantErr {
				t.Errorf("validateWriteoffLine = %v, want error = %v", err, tc.wantErr)
			}
		})
	}
}

func weightsOf(piece, ml float64, unitGrams string) weights {
	var piecePtr, mlPtr *float64
	if piece > 0 {
		piecePtr = &piece
	}
	if ml > 0 {
		mlPtr = &ml
	}
	return newWeights(piecePtr, mlPtr, []byte(unitGrams), nil)
}

func TestNeedInUnit(t *testing.T) {
	qty := func(v float64) *float64 { return &v }
	tests := []struct {
		name    string
		need    *ingNeed
		rowUnit string
		want    float64
		ok      bool
	}{
		{
			"same unit scales directly",
			&ingNeed{qty: qty(600), unit: "g", grams: qty(600), w: weightsOf(0, 0, `{}`)},
			"g", 600, true,
		},
		{
			"bare count matches empty row unit",
			&ingNeed{qty: qty(3), unit: "", grams: qty(180), w: weightsOf(60, 0, `{}`)},
			"", 3, true,
		},
		{
			"mass converts through grams",
			&ingNeed{qty: qty(600), unit: "g", grams: qty(600), w: weightsOf(0, 0, `{}`)},
			"kg", 0.6, true,
		},
		{
			"volume converts through ml weight",
			&ingNeed{qty: qty(500), unit: "ml", grams: qty(500), w: weightsOf(0, 1, `{}`)},
			"l", 0.5, true,
		},
		{
			"volume without ml weight does not convert",
			&ingNeed{qty: qty(500), unit: "ml", grams: qty(500), w: weightsOf(0, 0, `{}`)},
			"l", 0, false,
		},
		{
			"pieces convert through the piece weight",
			&ingNeed{qty: qty(300), unit: "g", grams: qty(300), w: weightsOf(60, 0, `{}`)},
			"pcs", 5, true,
		},
		{
			"count unit converts through the ingredient weight",
			&ingNeed{qty: qty(370), unit: "g", grams: qty(370), w: weightsOf(0, 0, `{"can":185}`)},
			"can", 2, true,
		},
		{
			"count unit converts through the typical weight",
			&ingNeed{qty: qty(60), unit: "g", grams: qty(60), w: weightsOf(0, 0, `{}`)},
			"bunch", 2, true,
		},
		{
			"qty without grams converts through the weights",
			&ingNeed{qty: qty(2), unit: "pcs", w: weightsOf(75, 0, `{}`)},
			"g", 150, true,
		},
		{
			"to taste has no need",
			&ingNeed{w: weightsOf(0, 0, `{}`)},
			"g", 0, false,
		},
		{
			"nil need never converts",
			nil,
			"g", 0, false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := needInUnit(tc.need, tc.rowUnit)
			if ok != tc.ok {
				t.Fatalf("needInUnit ok = %v, want %v", ok, tc.ok)
			}
			if ok && got != tc.want {
				t.Errorf("needInUnit = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMoveWindow(t *testing.T) {
	monday := day(2026, time.December, 14)
	tests := []struct {
		name    string
		to      time.Time
		wantErr bool
	}{
		{"same monday", day(2026, time.December, 14), false},
		{"sunday of the week", day(2026, time.December, 20), false},
		{"monday of next week", day(2026, time.December, 21), false},
		{"sunday of next week", day(2026, time.December, 27), false},
		{"monday after next", day(2026, time.December, 28), true},
		{"sunday before", day(2026, time.December, 13), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := moveWindow(monday, tc.to); (err != nil) != tc.wantErr {
				t.Errorf("moveWindow = %v, want error = %v", err, tc.wantErr)
			}
		})
	}
}
