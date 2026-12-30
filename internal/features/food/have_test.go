package food

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func fp(v float64) *float64 { return &v }

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func date(y int, m time.Month, d int) pgtype.Date {
	return pgtype.Date{Time: day(y, m, d), Valid: true}
}

func TestHaveState(t *testing.T) {
	today := day(2026, 12, 14)
	flour := newWeights(nil, nil, nil, nil)
	egg := newWeights(fp(60), nil, nil, nil)
	milk := newWeights(nil, fp(1.03), nil, nil)
	need := func(qty float64, unit string, w weights) HaveNeed {
		n := HaveNeed{Qty: fp(qty), Unit: unit, w: w}
		if g, ok := w.grams(qty, unit); ok {
			n.Grams = &g
		}
		return n
	}
	tests := []struct {
		name string
		need HaveNeed
		rows []HaveRow
		want Have
	}{
		{"no rows", need(200, "g", flour), nil, HaveNone},
		{"have without quantity", need(200, "g", flour), []HaveRow{{Level: LevelHave}}, HaveYes},
		{"enough in one row", need(200, "g", flour), []HaveRow{{Qty: fp(500), Unit: "g", Level: LevelHave}}, HaveYes},
		{"sum over places", need(500, "g", flour), []HaveRow{
			{Qty: fp(300), Unit: "g", Level: LevelHave}, {Qty: fp(0.3), Unit: "kg", Level: LevelHave},
		}, HaveYes},
		{"not enough", need(500, "g", flour), []HaveRow{{Qty: fp(300), Unit: "g", Level: LevelHave}}, HaveLow},
		{"expired does not count", need(200, "g", flour), []HaveRow{
			{Qty: fp(500), Unit: "g", Level: LevelHave, ExpiresOn: date(2026, 12, 13)},
		}, HaveNone},
		{"expiring today counts", need(200, "g", flour), []HaveRow{
			{Qty: fp(500), Unit: "g", Level: LevelHave, ExpiresOn: date(2026, 12, 14)},
		}, HaveYes},
		{"unit without conversion is low", need(2, "pcs", flour), []HaveRow{{Qty: fp(1), Unit: "kg", Level: LevelHave}}, HaveLow},
		{"same unit without weights", need(2, "pcs", flour), []HaveRow{{Qty: fp(3), Unit: "pcs", Level: LevelHave}}, HaveYes},
		{"bare count equals pieces", need(2, "pcs", flour), []HaveRow{{Qty: fp(3), Level: LevelHave}}, HaveYes},
		{"pieces against grams", need(120, "g", egg), []HaveRow{{Qty: fp(2), Unit: "pcs", Level: LevelHave}}, HaveYes},
		{"millilitres against grams", need(206, "g", milk), []HaveRow{{Qty: fp(0.2), Unit: "l", Level: LevelHave}}, HaveYes},
		{"only low is low", need(200, "g", flour), []HaveRow{{Level: LevelLow}}, HaveLow},
		{"expired low does not count", need(200, "g", flour), []HaveRow{{Level: LevelLow, ExpiresOn: date(2026, 1, 1)}}, HaveNone},
		{"only out", need(200, "g", flour), []HaveRow{{Level: LevelOut}}, HaveNone},
		{"to taste needs any have", HaveNeed{w: flour}, []HaveRow{{Qty: fp(5), Unit: "g", Level: LevelHave}}, HaveYes},
		{"staple without rows", HaveNeed{Staple: true}, nil, HaveYes},
		{"staple with low", HaveNeed{Staple: true}, []HaveRow{{Level: LevelLow}}, HaveYes},
		{"staple marked out", HaveNeed{Staple: true}, []HaveRow{{Level: LevelOut}}, HaveNone},
		{"staple out then bought again", HaveNeed{Staple: true}, []HaveRow{{Level: LevelOut}, {Level: LevelHave}}, HaveYes},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := HaveState(tc.need, tc.rows, today); got != tc.want {
				t.Errorf("HaveState = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestExpiry(t *testing.T) {
	today := day(2026, 12, 14)
	tests := []struct {
		name          string
		expires       pgtype.Date
		soon, expired bool
	}{
		{"no date", pgtype.Date{}, false, false},
		{"yesterday", date(2026, 12, 13), false, true},
		{"today", date(2026, 12, 14), true, false},
		{"in three days", date(2026, 12, 17), true, false},
		{"in four days", date(2026, 12, 18), false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			soon, expired := Expiry(tc.expires, today)
			if soon != tc.soon || expired != tc.expired {
				t.Errorf("Expiry = (%v, %v), want (%v, %v)", soon, expired, tc.soon, tc.expired)
			}
		})
	}
}

func TestLocationForAisle(t *testing.T) {
	want := map[string]string{
		"frozen": LocationFreezer, "produce": LocationFridge, "dairy": LocationFridge, "meat_fish": LocationFridge,
		"bread": LocationPantry, "grocery": LocationPantry, "other": LocationPantry, "": LocationPantry,
	}
	for aisle, loc := range want {
		if got := LocationForAisle(aisle); got != loc {
			t.Errorf("LocationForAisle(%q) = %s, want %s", aisle, got, loc)
		}
	}
}

func TestNormalizeUnit(t *testing.T) {
	for in, want := range map[string]string{"g": "g", "г": "g", "кг": "kg", "шт": "pcs", "": "", "ст. л.": "tbsp"} {
		if got, err := normalizeUnit(in); err != nil || got != want {
			t.Errorf("normalizeUnit(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := normalizeUnit("бочка"); err == nil {
		t.Error("normalizeUnit(бочка) = nil error, want one")
	}
}
