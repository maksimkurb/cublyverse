package importer

import (
	"math"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store/db"
)

func uid(n byte) pgtype.UUID { return pgtype.UUID{Bytes: [16]byte{15: n}, Valid: true} }

func fptr(v float64) *float64 { return &v }

// testDictionary is a few real rows of the seed, ids 1..n in the order given.
func testDictionary() []db.FoodIngredientDictionaryRow {
	return []db.FoodIngredientDictionaryRow{
		{ID: uid(1), Name: "свекла", Synonyms: []string{"свёкла", "буряк", "свеклы", "свекла вареная"}, PieceGrams: fptr(150)},
		{ID: uid(2), Name: "яйцо куриное", Synonyms: []string{"яйца", "яйцо", "яйца куриные"}, PieceGrams: fptr(55)},
		{ID: uid(3), Name: "соль", Synonyms: []string{"соль поваренная", "соль по вкусу"}, MlGrams: fptr(1.2)},
		{ID: uid(4), Name: "мука пшеничная", Synonyms: []string{"мука", "мука в/с"}, MlGrams: fptr(0.55)},
		{ID: uid(5), Name: "молоко", Synonyms: []string{"молоко коровье"}, MlGrams: fptr(1.03)},
		{ID: uid(6), Name: "помидор", Synonyms: []string{"томат", "помидоры", "томаты"}, PieceGrams: fptr(120)},
		{ID: uid(7), Name: "перец черный", Synonyms: []string{"черный перец"}, MlGrams: fptr(0.5)},
		{ID: uid(8), Name: "чеснок", Synonyms: []string{"зубчик чеснока"}, PieceGrams: fptr(5)},
	}
}

func TestNormalizeName(t *testing.T) {
	tests := map[string]string{
		"Свёкла":                 "свекла",
		"  Яйцо   куриное ":      "яйцо куриное",
		"Мука в/с":               "мука в с",
		"Сахар-песок":            "сахар песок",
		"Огурцы (маринованные).": "огурцы маринованные",
		"Mouliné":                "mouline",
		"":                       "",
		"—":                      "",
	}
	for in, want := range tests {
		if got := NormalizeName(in); got != want {
			t.Errorf("NormalizeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSplitLine(t *testing.T) {
	tests := []struct{ raw, name, amount string }{
		{"Яйцо куриное — 2 шт", "Яйцо куриное", "2 шт"},
		{"Соль", "Соль", ""},
		{"Соль — по вкусу", "Соль", "по вкусу"},
		{"Мука — — 1 г", "Мука —", "1 г"},
		{"Мука — ", "Мука", ""},
	}
	for _, tt := range tests {
		if n, a := SplitLine(tt.raw); n != tt.name || a != tt.amount {
			t.Errorf("SplitLine(%q) = (%q, %q), want (%q, %q)", tt.raw, n, a, tt.name, tt.amount)
		}
	}
}

func TestMatchTable(t *testing.T) {
	m := NewMatcher(testDictionary(), nil)
	tests := []struct {
		name string
		want byte // id of the ingredient, 0 for none
		kind MatchKind
	}{
		{"Свекла", 1, MatchExact},
		{"Свёкла", 1, MatchExact},
		{"свёкла", 1, MatchExact},
		{"Буряк", 1, MatchExact},
		{"СВЕКЛЫ", 1, MatchExact},
		{"Яйца", 2, MatchExact},
		{"яйца   куриные", 2, MatchExact},
		{"Мука в/с", 4, MatchExact},
		{"Помидоры", 6, MatchExact},
		{"Томаты", 6, MatchExact},
		// A name beats the synonym of another ingredient.
		{"Мука пшеничная", 4, MatchExact},
		// Trigram: a form the dictionary does not list.
		{"Свеклу", 1, MatchFuzzy},
		{"Помидорчики", 6, MatchFuzzy},
		{"Молоко цельное", 5, MatchFuzzy},
		{"Чеснока", 8, MatchFuzzy},
		// Brackets are dropped before the trigram search.
		{"Молоко (теплое)", 5, MatchExact},
		{"Молоко цельное (теплое)", 5, MatchFuzzy},
		{"Соль (по вкусу)", 3, MatchExact},
		// Unknown.
		{"Аспирин", 0, MatchNone},
		{"Кора дуба", 0, MatchNone},
		{"Ом", 0, MatchNone},
		{"", 0, MatchNone},
		{"100 г", 0, MatchNone},
	}
	for _, tt := range tests {
		l := m.Parse(tt.name)
		var got byte
		if l.Ingredient.Valid {
			got = l.Ingredient.Bytes[15]
		}
		if got != tt.want || l.Match != tt.kind {
			t.Errorf("%q -> ingredient %d kind %d, want %d kind %d", tt.name, got, l.Match, tt.want, tt.kind)
		}
	}
}

// TestFuzzyThreshold pins the cut: a name is taken from MatchThreshold up, and
// of two equally similar ingredients the smaller id wins.
func TestFuzzyThreshold(t *testing.T) {
	a := newTrigrams("помидоры")
	b := newTrigrams("помидор")
	if s := similarity(a, b); math.Abs(s-0.7) > 1e-9 {
		t.Errorf("similarity = %v, want 0.7", s)
	}
	// «огурцы» and «огурец» share 4 of 10 trigrams: exactly the threshold.
	if s := similarity(newTrigrams("огурцы"), newTrigrams("огурец")); s < MatchThreshold-1e-9 || s > MatchThreshold+1e-9 {
		t.Errorf("similarity(огурцы, огурец) = %v, want the threshold", s)
	}
	d := []db.FoodIngredientDictionaryRow{
		{ID: uid(1), Name: "огурец", Synonyms: []string{}},
		{ID: uid(2), Name: "огурец", Synonyms: []string{"огурчик"}},
	}
	m := NewMatcher(d, nil)
	if idx, kind := m.Match("огурцы"); kind != MatchFuzzy || m.ID(idx) != uid(1) {
		t.Errorf("tie: ingredient %v kind %d, want id 1 fuzzy", m.ID(idx), kind)
	}
	if _, kind := m.Match("кабачок"); kind != MatchNone {
		t.Errorf("кабачок matched kind %d", kind)
	}
}

func TestResolvedNamesMatchExactly(t *testing.T) {
	resolved := []db.FoodResolvedUnmatchedRow{{RawNorm: "зелень петрушки", IngredientID: uid(8)}, {RawNorm: "чеснок", IngredientID: uid(1)}}
	m := NewMatcher(testDictionary(), resolved)
	if l := m.Parse("Зелень петрушки — 1 пуч."); l.Ingredient != uid(8) || l.Match != MatchExact {
		t.Errorf("resolved name: %+v", l)
	}
	// A resolved name never overrides a real name.
	if l := m.Parse("Чеснок"); l.Ingredient != uid(8) {
		t.Errorf("name overridden: %+v", l)
	}
}

func TestParseLine(t *testing.T) {
	m := NewMatcher(testDictionary(), nil)
	tests := []struct {
		raw      string
		matched  bool
		qty      *float64
		qtyMax   *float64
		unit     string
		grams    *float64
		optional bool
	}{
		{"Яйцо куриное — 2 шт", true, fptr(2), nil, "pcs", fptr(110), false},
		{"Свёкла — 2 шт", true, fptr(2), nil, "pcs", fptr(300), false},
		{"Мука — 1 ст. л.", true, fptr(1), nil, "tbsp", fptr(15 * 0.55), false},
		{"Молоко — 1 стак.", true, fptr(1), nil, "glass", fptr(250 * 1.03), false},
		{"Молоко — 200 мл", true, fptr(200), nil, "ml", fptr(206), false},
		{"Помидоры — 300 г", true, fptr(300), nil, "g", fptr(300), false},
		{"Помидоры — 1/2 кг", true, fptr(0.5), nil, "kg", fptr(500), false},
		{"Помидоры — 2-3 шт", true, fptr(2), fptr(3), "pcs", fptr(300), false},
		{"Чеснок — 3 зуб.", true, fptr(3), nil, "clove", fptr(15), false},
		{"Чеснок — 2 шт", true, fptr(2), nil, "pcs", fptr(10), false},
		{"Соль — по вкусу", true, nil, nil, "", nil, true},
		{"Соль", true, nil, nil, "", nil, false},
		// A bare number is a count.
		{"Яйца — 3", true, fptr(3), nil, "", fptr(165), false},
		// No grams: the ingredient has no piece weight.
		{"Перец черный — 1 шт", true, fptr(1), nil, "pcs", nil, false},
		// Grams without a match: a mass needs no ingredient.
		{"Аспирин — 100 г", false, fptr(100), nil, "g", fptr(100), false},
		// A product name where the unit goes: the amount stays raw.
		{"Мука пшеничная — Мука", true, nil, nil, "", nil, false},
		{"Зелень — для украшения", false, nil, nil, "", nil, false},
		{"Зелень — по 1 пуч.", false, nil, nil, "", nil, false},
		// Unparseable amount.
		{"Яйцо куриное — 1(400ml) бан.", true, nil, nil, "", nil, false},
		{"Яйцо куриное — abc", true, nil, nil, "", nil, false},
	}
	for _, tt := range tests {
		l := m.Parse(tt.raw)
		if l.Ingredient.Valid != tt.matched || l.Optional != tt.optional || l.Unit != tt.unit ||
			!sameFloat(l.Qty, tt.qty) || !sameFloat(l.QtyMax, tt.qtyMax) || !sameFloat(l.Grams, tt.grams) {
			t.Errorf("%q = matched %v qty %v max %v unit %q grams %v optional %v; want matched %v qty %v max %v unit %q grams %v optional %v",
				tt.raw, l.Ingredient.Valid, show(l.Qty), show(l.QtyMax), l.Unit, show(l.Grams), l.Optional,
				tt.matched, show(tt.qty), show(tt.qtyMax), tt.unit, show(tt.grams), tt.optional)
		}
	}
}

func sameFloat(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return math.Abs(*a-*b) < 1e-9
}

func show(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}
