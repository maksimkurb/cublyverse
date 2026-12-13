package importer_test

import (
	"context"
	"math"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/parquet-go/parquet-go"

	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
	"github.com/maksimkurb/cublyverse/internal/store"
)

func line(name, amount string) importer.Ingredient {
	in := importer.Ingredient{Name: ptr(name)}
	if amount != "" {
		in.Count = ptr(amount)
	}
	return in
}

// importLines imports one recipe per slice of ingredient lines, recipe ids
// start..; it returns the file so the test can re-import everything.
func importLines(t *testing.T, st *store.Store, start int, recipes ...[]importer.Ingredient) string {
	t.Helper()
	rows := make([]importer.PovarenokRecipe, len(recipes))
	for i, lines := range recipes {
		rows[i] = rec(start+i, "v1")
		rows[i].Ingredients = lines
	}
	f := filepath.Join(t.TempDir(), "0.parquet")
	if err := parquet.WriteFile(f, rows); err != nil {
		t.Fatal(err)
	}
	return f
}

// reimport runs a full idempotent import over the given files.
func reimport(t *testing.T, st *store.Store, files ...string) {
	t.Helper()
	if _, err := runner(st).RunPovarenok(context.Background(), importer.PovarenokConfig{Recipes: files}); err != nil {
		t.Fatalf("import: %v", err)
	}
}

type ingRow struct {
	Raw        string
	Matched    bool
	Name       string
	Qty, Max   *float64
	Unit       *string
	Grams      *float64
	Optional   bool
	Pos        int
	Ingredient pgtype.UUID
}

func ingRows(t *testing.T, st *store.Store, sourceID int) []ingRow {
	t.Helper()
	rows, err := st.Pool().Query(context.Background(), `
		SELECT ri.pos, ri.raw, ri.ingredient_id, coalesce(i.name, ''), ri.qty, ri.qty_max, ri.unit, ri.grams, ri.optional
		FROM food_recipe_ingredients ri
		JOIN food_recipes r ON r.id = ri.recipe_id
		LEFT JOIN food_ingredients i ON i.id = ri.ingredient_id
		WHERE r.source = 'povarenok' AND r.source_id = $1 ORDER BY ri.pos`, strconv.Itoa(sourceID))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []ingRow
	for rows.Next() {
		var r ingRow
		if err := rows.Scan(&r.Pos, &r.Raw, &r.Ingredient, &r.Name, &r.Qty, &r.Max, &r.Unit, &r.Grams, &r.Optional); err != nil {
			t.Fatal(err)
		}
		r.Matched = r.Ingredient.Valid
		out = append(out, r)
	}
	return out
}

func unmatchedCounts(t *testing.T, st *store.Store) map[string]int {
	t.Helper()
	rows, err := st.Pool().Query(context.Background(), `SELECT raw_norm, seen_count FROM food_ingredient_unmatched`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			t.Fatal(err)
		}
		out[k] = n
	}
	return out
}

func eq(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// TestIngredientsNormalization uses one database for all of it: the steps
// build on the state the previous ones left.
func TestIngredientsNormalization(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)

	recipeA := []importer.Ingredient{line("Яйцо куриное", "2 шт"), line("Свёкла", "1/2 шт"), line("Соль", "по вкусу"), line("Мука пшеничная", "Мука"), line("Аспирин", "1 шт")}
	recipeB := []importer.Ingredient{line("Молоко", "200 мл"), line("Аспирин", "2 шт"), line("Кора дуба", ""), line("Яйцо куриное", "bad &amp; amount")}

	t.Run("import stores the match in final form", func(t *testing.T) {
		f := importLines(t, st, 1, recipeA, recipeB)
		reimport(t, st, f)
		a := ingRows(t, st, 1)
		if len(a) != 5 {
			t.Fatalf("recipe 1 has %d lines", len(a))
		}
		if !a[0].Matched || a[0].Name != "яйцо куриное" || a[0].Qty == nil || *a[0].Qty != 2 || a[0].Unit == nil || *a[0].Unit != "pcs" {
			t.Errorf("egg line = %+v", a[0])
		}
		if a[0].Grams == nil || !eq(*a[0].Grams, 110) {
			t.Errorf("egg grams = %v, want 110 (2 x 55)", a[0].Grams)
		}
		if !a[1].Matched || a[1].Name != "свекла" || a[1].Qty == nil || !eq(*a[1].Qty, 0.5) {
			t.Errorf("beet line = %+v", a[1])
		}
		if !a[2].Matched || !a[2].Optional || a[2].Qty != nil || a[2].Grams != nil {
			t.Errorf("salt line = %+v", a[2])
		}
		if !a[3].Matched || a[3].Qty != nil || a[3].Unit != nil || a[3].Raw != "Мука пшеничная — Мука" {
			t.Errorf("product name in the unit slot = %+v", a[3])
		}
		if a[4].Matched || a[4].Qty == nil {
			t.Errorf("unknown line = %+v", a[4])
		}
		b := ingRows(t, st, 2)
		if !b[0].Matched || b[0].Grams == nil || !eq(*b[0].Grams, 206) {
			t.Errorf("milk line = %+v", b[0])
		}
		if !b[3].Matched || b[3].Qty != nil {
			t.Errorf("unparseable amount = %+v", b[3])
		}
		got := unmatchedCounts(t, st)
		if len(got) != 2 || got["аспирин"] != 2 || got["кора дуба"] != 1 {
			t.Errorf("unmatched = %v", got)
		}
		var example string
		if err := st.Pool().QueryRow(ctx, `SELECT example_raw FROM food_ingredient_unmatched WHERE raw_norm = 'кора дуба'`).Scan(&example); err != nil || example != "Кора дуба" {
			t.Errorf("example_raw = %q, %v", example, err)
		}
	})

	t.Run("a re-import changes nothing", func(t *testing.T) {
		f := importLines(t, st, 1, recipeA, recipeB)
		rep, err := runner(st).RunPovarenok(ctx, importer.PovarenokConfig{Recipes: []string{f}})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Stats.Inserted != 0 || rep.Stats.Updated != 0 || rep.Stats.Unchanged != 2 {
			t.Errorf("second run stats = %+v, want 2 unchanged", rep.Stats)
		}
		if a := ingRows(t, st, 1); a[0].Grams == nil || !eq(*a[0].Grams, 110) || !a[2].Optional {
			t.Errorf("re-import result = %+v", a)
		}
		if got := unmatchedCounts(t, st); got["аспирин"] != 2 || got["кора дуба"] != 1 {
			t.Errorf("unmatched = %v", got)
		}
	})

	t.Run("a resolved name matches on the next import, a vanished one is dropped", func(t *testing.T) {
		// Owner maps «аспирин» to milk; recipe 2 goes away from the files.
		if _, err := st.Pool().Exec(ctx, `UPDATE food_ingredient_unmatched SET resolved_ingredient_id = (SELECT id FROM food_ingredients WHERE name = 'молоко') WHERE raw_norm = 'аспирин'`); err != nil {
			t.Fatal(err)
		}
		f := importLines(t, st, 1, recipeA)
		reimport(t, st, f)
		if a := ingRows(t, st, 1); !a[4].Matched || a[4].Name != "молоко" {
			t.Errorf("resolved line = %+v", a[4])
		}
		got := unmatchedCounts(t, st)
		if len(got) != 1 || got["аспирин"] != 0 {
			t.Errorf("unmatched = %v (кора дуба must be gone, аспирин kept at 0)", got)
		}
	})

	t.Run("a draft ingredient matches only once approved", func(t *testing.T) {
		var id pgtype.UUID
		if err := st.Pool().QueryRow(ctx, `INSERT INTO food_ingredients (name, synonyms, status) VALUES ('тестовый продукт', '{продукт для теста}', 'draft') RETURNING id`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		f := importLines(t, st, 20, []importer.Ingredient{line("Продукт для теста", "200 г")})
		reimport(t, st, f)
		if r := ingRows(t, st, 20); r[0].Matched || unmatchedCounts(t, st)["продукт для теста"] != 1 {
			t.Fatalf("draft matched: %+v", r)
		}
		if name, err := st.Queries().FoodApproveIngredient(ctx, id); err != nil || name != "тестовый продукт" {
			t.Fatalf("approve = %q, %v", name, err)
		}
		reimport(t, st, f)
		if r := ingRows(t, st, 20); !r[0].Matched || r[0].Name != "тестовый продукт" {
			t.Errorf("approved ingredient did not match: %+v", r)
		}
	})

	t.Run("go similarity equals pg_trgm", func(t *testing.T) {
		pairs := [][2]string{{"помидоры", "помидор"}, {"огурцы", "огурец"}, {"масло чесночное", "масло сливочное"}, {"молоко или вода", "молоко"}, {"a b", "b a"}, {"перец красный", "перец черный"}}
		for _, p := range pairs {
			var want float64
			if err := st.Pool().QueryRow(ctx, `SELECT similarity($1, $2)::float8`, p[0], p[1]).Scan(&want); err != nil {
				t.Fatal(err)
			}
			if got := importer.TrigramSimilarity(p[0], p[1]); math.Abs(got-want) > 1e-6 {
				t.Errorf("similarity(%q, %q) = %v, pg_trgm says %v", p[0], p[1], got, want)
			}
		}
	})
}
