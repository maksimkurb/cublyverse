package seed_test

import (
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/maksimkurb/cublyverse/internal/features/food/seed"
	"github.com/maksimkurb/cublyverse/internal/features/food/units"
)

// fixture is a minimal valid file set; tests override single files.
func fixture(over map[string]string) fstest.MapFS {
	m := fstest.MapFS{
		"food_sources.csv":   {Data: []byte("code,name,attribution\nmanual,Свой,\n")},
		"food_aisles.csv":    {Data: []byte("code,name,sort\ngrocery,Бакалея,1\n")},
		"food_equipment.csv": {Data: []byte("code,name,sort\nstove,Плита,1\nwok,Вок,2\n")},
		"food_cuisines.csv":  {Data: []byte("code,name,familiar\nrussian,Русская,true\n")},
		"food_ingredients.csv": {Data: []byte("name,synonyms,aisle,protein_kind,piece_grams,ml_grams,unit_grams,staple,spicy,kcal,protein,fat,carbs,fiber,allergens,fdc_id,default_shelf_days,suggest_qty,suggest_unit,status\n" +
			"соль,соль поваренная|соль морская,grocery,none,,1.2,bunch:30|can:185,true,false,0,0,0,0,0,,1,3650,1,kg,approved\n")},
		"food_known_dishes.csv":          {Data: []byte("title,kind\nборщ,liked\n")},
		"rubric_map.csv":                 {Data: []byte("rubric,level,recipes,dish_type,cuisine,equipment\nСупы,1,5,soup,russian,wok|stove\n")},
		"title_words.csv":                {Data: []byte("stem,match,dish_type,cuisine,note\nборщ,prefix,soup,russian,\n")},
		"equipment_words.csv":            {Data: []byte("stem,equipment_code,strength,note,match\nвок,wok,hard,,word\n")},
		"equipment_optional_markers.csv": {Data: []byte("marker,match\nили,word\n")},
	}
	for name, content := range over {
		m[name] = &fstest.MapFile{Data: []byte(content)}
	}
	return m
}

func TestLoadFixture(t *testing.T) {
	set, err := seed.Load(fixture(nil))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	in := set.Ingredients[0]
	if in.Name != "соль" || len(in.Synonyms) != 2 || !in.Staple || in.MlGrams == nil || *in.MlGrams != 1.2 || in.PieceGrams != nil ||
		len(in.UnitGrams) != 2 || in.UnitGrams["bunch"] != 30 || in.UnitGrams["can"] != 185 {
		t.Errorf("ingredient parsed wrong: %+v", in)
	}
	d, err := seed.LoadDictionaries(fixture(nil), set)
	if err != nil {
		t.Fatalf("dictionaries: %v", err)
	}
	if got := d.Rubrics[0].EquipmentCodes; len(got) != 2 {
		t.Errorf("rubric equipment = %v", got)
	}
}

func TestLoadRejectsBadCodes(t *testing.T) {
	const head = "name,synonyms,aisle,protein_kind,piece_grams,ml_grams,unit_grams,staple,spicy,kcal,protein,fat,carbs,fiber,allergens,fdc_id,default_shelf_days,suggest_qty,suggest_unit,status\n"
	tests := []struct {
		name  string
		files map[string]string
		dict  bool
		want  string
	}{
		{"protein kind", map[string]string{"food_ingredients.csv": head + "соль,соль,grocery,tofu,,,,false,false,,,,,,,,,,g,approved\n"}, false, `column "protein_kind": unknown code "tofu"`},
		{"aisle", map[string]string{"food_ingredients.csv": head + "соль,соль,nowhere,none,,,,false,false,,,,,,,,,,g,approved\n"}, false, `unknown aisle "nowhere"`},
		{"allergen", map[string]string{"food_ingredients.csv": head + "соль,соль,grocery,none,,,,false,false,,,,,,wheat,,,,g,approved\n"}, false, `unknown allergen "wheat"`},
		{"no synonym", map[string]string{"food_ingredients.csv": head + "соль,,grocery,none,,,,false,false,,,,,,,,,,g,approved\n"}, false, "at least one synonym"},
		{"unit grams unit", map[string]string{"food_ingredients.csv": head + "соль,соль,grocery,none,,,pcs:5,false,false,,,,,,,,,,g,approved\n"}, false, `unit "pcs" cannot have its own weight`},
		{"unit grams value", map[string]string{"food_ingredients.csv": head + "соль,соль,grocery,none,,,can:x,false,false,,,,,,,,,,g,approved\n"}, false, `want unit:grams`},
		{"bool", map[string]string{"food_ingredients.csv": head + "соль,соль,grocery,none,,,,yes,false,,,,,,,,,,g,approved\n"}, false, `column "staple"`},
		{"duplicate", map[string]string{"food_ingredients.csv": head + "соль,соль,grocery,none,,,,false,false,,,,,,,,,,g,approved\nсоль,x,grocery,none,,,,false,false,,,,,,,,,,g,approved\n"}, false, `duplicate key "соль"`},
		{"no default unit", map[string]string{"food_ingredients.csv": head + "соль,соль,grocery,none,,,,false,false,,,,,,,,,,,approved\n"}, false, "needs a default unit"},
		{"unknown default unit", map[string]string{"food_ingredients.csv": head + "соль,соль,grocery,none,,,,false,false,,,,,,,,,1,box,approved\n"}, false, `unknown default unit "box"`},
		{"quantity without unit", map[string]string{"food_ingredients.csv": head + "соль,соль,grocery,none,,,,false,false,,,,,,,,,1,,draft\n"}, false, "suggest_qty needs a suggest_unit"},
		{"missing column", map[string]string{"food_aisles.csv": "code,name\ngrocery,Бакалея\n"}, false, `missing column "sort"`},
		{"known dish kind", map[string]string{"food_known_dishes.csv": "title,kind\nборщ,maybe\n"}, false, `unknown code "maybe"`},
		{"dictionary dish type", map[string]string{"rubric_map.csv": "rubric,level,recipes,dish_type,cuisine,equipment\nСупы,1,5,gruel,,\n"}, true, `unknown code "gruel"`},
		{"dictionary equipment", map[string]string{"equipment_words.csv": "stem,equipment_code,strength,note,match\nпар,steamer,hard,,prefix\n"}, true, `unknown equipment "steamer"`},
		{"dictionary cuisine", map[string]string{"title_words.csv": "stem,match,dish_type,cuisine,note\nборщ,prefix,soup,martian,\n"}, true, `unknown cuisine "martian"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := fixture(tt.files)
			set, err := seed.Load(fsys)
			if err == nil && tt.dict {
				_, err = seed.LoadDictionaries(fsys, set)
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestEmbeddedDataIsValid(t *testing.T) {
	set, err := seed.Load(seed.Data())
	if err != nil {
		t.Fatalf("load embedded: %v", err)
	}
	if _, err := seed.LoadDictionaries(seed.Data(), set); err != nil {
		t.Fatalf("dictionaries: %v", err)
	}
	if n := len(set.Ingredients); n < 500 {
		t.Errorf("ingredients = %d, want >= 500", n)
	}
	for _, in := range set.Ingredients {
		if in.Status == "approved" && (in.SuggestUnit == nil || !units.IsBasic(*in.SuggestUnit)) {
			t.Errorf("%q: no default unit among %v", in.Name, units.Basic)
		}
		if in.Aisle == "" || len(in.Synonyms) == 0 {
			t.Errorf("%q: aisle %q, %d synonyms", in.Name, in.Aisle, len(in.Synonyms))
		}
	}
	var sources []string
	for _, s := range set.Sources {
		sources = append(sources, s.Code)
	}
	if got := strings.Join(sources, ","); got != "povarenok,eda,foodru,url,manual" {
		t.Errorf("sources = %s", got)
	}
}

// The owner's examples of how products are bought: a change of the data that
// breaks one of them is a mistake.
func TestEmbeddedDefaultUnits(t *testing.T) {
	set, err := seed.Load(seed.Data())
	if err != nil {
		t.Fatalf("load embedded: %v", err)
	}
	got := map[string]string{}
	for _, in := range set.Ingredients {
		amount := ""
		if in.SuggestQty != nil {
			amount = strconv.FormatFloat(*in.SuggestQty, 'f', -1, 64) + " "
		}
		if in.SuggestUnit != nil {
			got[in.Name] = amount + *in.SuggestUnit
		}
	}
	for name, want := range map[string]string{
		"молоко": "1 l", "кефир": "1 l", "масло растительное": "1 l", "масло подсолнечное": "1 l",
		"масло сливочное": "200 g", "картофель": "1 kg", "мука пшеничная": "1 kg", "фарш мясной": "1 kg",
		"яйцо куриное": "10 pcs", "хлеб": "1 pcs", "чеснок": "1 pcs", "лимон": "2 pcs", "укроп": "1 pcs",
		"сливки": "200 ml", "соевый соус": "250 ml", "уксус": "500 ml", "сок лимонный": "100 ml",
		"перец черный": "g", "корица": "g",
	} {
		if got[name] != want {
			t.Errorf("%q = %q, want %q", name, got[name], want)
		}
	}
}

// Products whose bought «шт» is not the piece a recipe counts weigh it apart,
// and recipes keep their own weights.
func TestEmbeddedShopPieces(t *testing.T) {
	set, err := seed.Load(seed.Data())
	if err != nil {
		t.Fatalf("load embedded: %v", err)
	}
	want := map[string][2]float64{ // recipe piece, shop piece
		"чеснок": {5, 50}, "укроп": {10, 40}, "петрушка": {10, 40}, "йогурт": {125, 125},
	}
	packs := map[string]float64{"сметана": 300, "молоко": 1030, "масло сливочное": 180}
	for _, in := range set.Ingredients {
		measure := ""
		if in.SuggestUnit != nil {
			measure = *in.SuggestUnit
		}
		if w, ok := packs[in.Name]; ok && units.ShopPieceGrams(measure, 0, in.UnitGrams) != w {
			t.Errorf("%q: pack weighs %v, want %v", in.Name, units.ShopPieceGrams(measure, 0, in.UnitGrams), w)
		}
		if w, ok := want[in.Name]; ok && (in.PieceGrams == nil || *in.PieceGrams != w[0] || in.UnitGrams[units.ShopUnit] != w[1]) {
			t.Errorf("%q: piece %v, shop %v, want %v", in.Name, in.PieceGrams, in.UnitGrams[units.ShopUnit], w)
		}
	}
}
