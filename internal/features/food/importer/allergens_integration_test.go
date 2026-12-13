package importer_test

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
	"github.com/maksimkurb/cublyverse/internal/store"
)

func allergenRow(t *testing.T, st *store.Store, sourceID int) (allergens []string, allMatched bool) {
	t.Helper()
	err := st.Pool().QueryRow(context.Background(),
		`SELECT allergens, all_matched FROM food_recipes WHERE source = 'povarenok' AND source_id = $1`,
		strconv.Itoa(sourceID)).Scan(&allergens, &allMatched)
	if err != nil {
		t.Fatal(err)
	}
	return allergens, allMatched
}

func wantAllergens(t *testing.T, st *store.Store, sourceID int, wantA []string, wantMatched bool) {
	t.Helper()
	got, matched := allergenRow(t, st, sourceID)
	if !slices.Equal(got, wantA) || matched != wantMatched {
		t.Errorf("recipe %d: allergens = %v all_matched = %v, want %v %v", sourceID, got, matched, wantA, wantMatched)
	}
}

// TestAllergensNormalization uses one database for all of it: the steps build
// on the state the previous ones left.
func TestAllergensNormalization(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := st.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Reference rows of the test, independent of the seed data.
	exec(`INSERT INTO food_ingredients (name, synonyms, allergens, status) VALUES
		('аллергенный тест один', '{}', '{nuts,sesame}', 'approved'),
		('черновой тест два', '{}', '{peanuts}', 'draft'),
		('простой тест три', '{}', '{}', 'approved'),
		('соль', '{}', '{}', 'approved'),
		('перец черный', '{}', '{}', 'approved')
		ON CONFLICT DO NOTHING`)

	t.Run("allergens come from the dictionary and from the text", func(t *testing.T) {
		f := importLines(t, st, 1,
			[]importer.Ingredient{line("Аллергенный тест один", "100 г"), line("Простой тест три", "1 шт")},
			[]importer.Ingredient{line("Простой тест три", "1 шт"), line("Майонез", "2 ст. л.")},
			[]importer.Ingredient{line("Простой тест три", "1 шт"), line("Соевый соус", "3 ст. л.")},
		)
		reimport(t, st, f)
		wantAllergens(t, st, 1, []string{"nuts", "sesame"}, true)
		// The text barrier fires on the line whether or not it matched.
		got, _ := allergenRow(t, st, 2)
		if !slices.Contains(got, "eggs") {
			t.Errorf("mayonnaise recipe allergens = %v, want eggs", got)
		}
		got, _ = allergenRow(t, st, 3)
		if !slices.Contains(got, "soy") || !slices.Contains(got, "gluten") {
			t.Errorf("soy sauce recipe allergens = %v, want soy and gluten", got)
		}
	})

	t.Run("salt and pepper to taste are known and carry nothing", func(t *testing.T) {
		f := importLines(t, st, 10, []importer.Ingredient{line("Простой тест три", "1 шт"), line("Соль", "по вкусу"), line("Перец черный", "по вкусу")})
		reimport(t, st, f)
		wantAllergens(t, st, 10, []string{}, true)
	})

	t.Run("an unrecognised line makes the recipe unknown", func(t *testing.T) {
		f := importLines(t, st, 11, []importer.Ingredient{line("Простой тест три", "1 шт"), line("Кора дуба", "50 г")})
		reimport(t, st, f)
		wantAllergens(t, st, 11, []string{}, false)
	})

	t.Run("a draft line is unknown and its allergens do not count until approved", func(t *testing.T) {
		var id pgtype.UUID
		exec(`UPDATE food_ingredients SET synonyms = '{черновая штука}' WHERE name = 'черновой тест два'`)
		if err := st.Pool().QueryRow(ctx, `SELECT id FROM food_ingredients WHERE name = 'черновой тест два'`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		f := importLines(t, st, 20, []importer.Ingredient{line("Простой тест три", "1 шт"), line("Черновая штука", "10 г")})
		reimport(t, st, f)
		wantAllergens(t, st, 20, []string{}, false)

		if _, err := st.Queries().FoodApproveIngredient(ctx, id); err != nil {
			t.Fatal(err)
		}
		reimport(t, st, f)
		wantAllergens(t, st, 20, []string{"peanuts"}, true)
	})

	t.Run("a re-import follows a changed dictionary", func(t *testing.T) {
		exec(`UPDATE food_ingredients SET allergens = '{lupin}' WHERE name = 'аллергенный тест один'`)
		wantAllergens(t, st, 1, []string{"nuts", "sesame"}, true) // stored values stay until the next import
		f := importLines(t, st, 1,
			[]importer.Ingredient{line("Аллергенный тест один", "100 г"), line("Простой тест три", "1 шт")},
			[]importer.Ingredient{line("Простой тест три", "1 шт"), line("Майонез", "2 ст. л.")},
			[]importer.Ingredient{line("Простой тест три", "1 шт"), line("Соевый соус", "3 ст. л.")},
		)
		reimport(t, st, f)
		wantAllergens(t, st, 1, []string{"lupin"}, true)
		wantAllergens(t, st, 11, []string{}, false)
	})

	t.Run("the report counts recipes per allergen", func(t *testing.T) {
		s, err := importer.ReadAllergenStatus(ctx, st.Queries())
		if err != nil {
			t.Fatal(err)
		}
		if s.Recipes != 6 || s.Unknown != 1 || s.ByAllergen["lupin"] != 1 || s.ByAllergen["peanuts"] != 1 {
			t.Errorf("status = %+v", s)
		}
	})
}
