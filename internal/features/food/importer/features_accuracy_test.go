package importer_test

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
	"github.com/maksimkurb/cublyverse/internal/features/food/seed"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

type labelled struct {
	URL         string   `json:"url"`
	Title       string   `json:"title"`
	Rubrics     []string `json:"rubrics"`
	Ingredients []string `json:"ingredients"`
	DishType    string   `json:"dish_type"`
	Cuisine     string   `json:"cuisine"`
	ProteinKind string   `json:"protein_kind"`
	Equipment   []string `json:"equipment"`
}

func loadLabelled(t *testing.T) []labelled {
	t.Helper()
	raw, err := os.ReadFile("testdata/labelled_recipes.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Recipes []labelled `json:"recipes"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f.Recipes
}

// seedMatcher is the matcher over the embedded reference ingredients, with the
// ingredient attributes the main-ingredient rule needs.
func seedMatcher(t *testing.T) (*importer.Matcher, map[pgtype.UUID]seed.Ingredient) {
	t.Helper()
	set, err := seed.Load(seed.Data())
	if err != nil {
		t.Fatal(err)
	}
	var rows []db.FoodIngredientDictionaryRow
	byID := map[pgtype.UUID]seed.Ingredient{}
	for i, in := range set.Ingredients {
		if in.Status != "approved" {
			continue
		}
		id := pgtype.UUID{Valid: true, Bytes: [16]byte{14: byte(i >> 8), 15: byte(i)}}
		rows = append(rows, db.FoodIngredientDictionaryRow{ID: id, Name: in.Name, Synonyms: in.Synonyms, PieceGrams: in.PieceGrams, MlGrams: in.MlGrams})
		byID[id] = in
	}
	return importer.NewMatcher(rows, nil), byID
}

func newClassifier(t *testing.T) *importer.Classifier {
	t.Helper()
	set, err := seed.Load(seed.Data())
	if err != nil {
		t.Fatal(err)
	}
	d, err := seed.LoadDictionaries(seed.Data(), set)
	if err != nil {
		t.Fatal(err)
	}
	return importer.NewClassifier(d)
}

// TestFeaturesAccuracy runs the classifier and the protein rule over the 100
// hand-labelled recipes of N-9 and reports the accuracy of every field. The
// dataset keeps no recipe texts, so equipment here comes from the title and
// the rubrics only; the real run measures it on the steps too.
func TestFeaturesAccuracy(t *testing.T) {
	recipes := loadLabelled(t)
	c := newClassifier(t)
	m, byID := seedMatcher(t)
	var dish, cuisine, protein, equipSets int
	var tp, fp, fn int
	for _, r := range recipes {
		got := c.Classify(r.Title, r.Rubrics, nil)
		var lines []importer.MainLine
		for _, name := range r.Ingredients {
			l := m.Parse(name)
			ml := importer.MainLine{Matched: l.Match != importer.MatchNone, Grams: l.Grams}
			if ml.Matched {
				in := byID[l.Ingredient]
				ml.Staple, ml.ProteinKind = in.Staple, in.ProteinKind
			}
			lines = append(lines, ml)
		}
		pk := importer.ProteinKind(lines)

		if got.DishType == r.DishType {
			dish++
		} else {
			t.Logf("dish_type %q: got %s want %s", r.Title, got.DishType, r.DishType)
		}
		if got.Cuisine == r.Cuisine {
			cuisine++
		} else {
			t.Logf("cuisine %q: got %s want %s", r.Title, got.Cuisine, r.Cuisine)
		}
		if pk == r.ProteinKind {
			protein++
		} else {
			t.Logf("protein_kind %q: got %s want %s", r.Title, pk, r.ProteinKind)
		}
		want := slices.Clone(r.Equipment)
		slices.Sort(want)
		if slices.Equal(got.Equipment, want) {
			equipSets++
		} else {
			t.Logf("equipment %q: got %v want %v", r.Title, got.Equipment, want)
		}
		for _, e := range got.Equipment {
			if slices.Contains(want, e) {
				tp++
			} else {
				fp++
			}
		}
		for _, e := range want {
			if !slices.Contains(got.Equipment, e) {
				fn++
			}
		}
	}
	n := float64(len(recipes))
	pct := func(k int) float64 { return 100 * float64(k) / n }
	t.Logf("accuracy over %d recipes: dish_type %.0f%%, cuisine %.0f%%, protein_kind %.0f%%, equipment set %.0f%% (tp %d, fp %d, fn %d)",
		len(recipes), pct(dish), pct(cuisine), pct(protein), pct(equipSets), tp, fp, fn)

	// Floors, a little below what the rules reached when they were written
	// (90 / 81 / 67 %): N-9 measured 90 % for the type and 74 % for the cuisine
	// on its first 50. The cuisine misses are homely dishes a person calls
	// Russian that the data does not mark. The protein floor is low because the
	// seed has `мясо` and `фарш` only as drafts, so the generic lines of the
	// labelled recipes do not match (the labels call them beef); it follows the
	// seed data. Equipment is judged from titles and rubrics alone here (no
	// recipe texts are kept), so only its precision is pinned: a code the
	// labels do not have must not appear.
	for _, f := range []struct {
		name  string
		got   float64
		floor float64
	}{{"dish_type", pct(dish), 87}, {"cuisine", pct(cuisine), 78}, {"protein_kind", pct(protein), 60}} {
		if f.got < f.floor {
			t.Errorf("%s accuracy %.0f%% is below the floor of %.0f%%", f.name, f.got, f.floor)
		}
	}
	if fp != 0 {
		t.Errorf("%d equipment codes outside the labels", fp)
	}
}
