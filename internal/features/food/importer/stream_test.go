package importer

// Bounded-memory streaming import: the scan pass keeps one compact record
// per recipe and the write pass holds only one batch of normalized recipes.
// These tests prove both halves: the write pass never holds more than a
// batch, and the compact record carries exactly what the full normalization
// computes.

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/parquet-go/parquet-go"
	"strconv"

	"github.com/maksimkurb/cublyverse/internal/features/food/seed"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"
)

func streamStore(t *testing.T) *store.Store {
	t.Helper()
	ctx := context.Background()
	u := testdb.StartMigrated(t)
	if err := store.Migrate(ctx, u, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st, err := store.Open(ctx, u)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(st.Close)
	set, err := seed.Load(seed.Data())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Run(ctx, st, set); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return st
}

// TestSummarizeCompactMatchesFull checks the replication the streaming scan
// relies on: for the same mapped recipe the compact record must carry the
// same rating inputs, all-matched flag, showcase count and dedupe key as the
// full normalization.
func TestSummarizeCompactMatchesFull(t *testing.T) {
	egg := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	norm := &Normalizer{
		Matcher: NewMatcher([]db.FoodIngredientDictionaryRow{
			{ID: egg, Name: "яйцо куриное", PieceGrams: ptr(50.0)},
		}, nil),
		Refs: map[pgtype.UUID]RefIngredient{},
	}
	classes, err := loadClassifier()
	if err != nil {
		t.Fatal(err)
	}
	norm.Classes = classes

	kcal, protein, fat, carbs := 400.0, 20.0, 10.0, 50.0
	servings, total := int32(2), int32(30)
	cases := map[string]Mapped{
		"matched with source kcal": {
			SourceID: "1", SourceURL: "https://www.povarenok.ru/recipes/show/1/", Title: "Омлет",
			Description: "Пышный омлет.", Servings: &servings, TotalMin: &total,
			Kcal: &kcal, Protein: &protein, Fat: &fat, Carbs: &carbs,
			Ingredients: []string{"Яйцо куриное — 2 шт"},
			Steps:       []string{"Взбить.", "Запечь."},
			ImageURL:    ptr("https://www.povarenok.ru/images/recipes/0/1/153.jpg"),
		},
		"computed kcal only": {
			SourceID: "2", SourceURL: "https://www.povarenok.ru/recipes/show/2/", Title: "Омлет на молоке",
			Ingredients: []string{"Яйцо куриное — 2 шт"},
			Steps:       []string{"Взбить.", "Запечь."},
		},
		"too many unmatched": {
			SourceID: "3", SourceURL: "https://www.povarenok.ru/recipes/show/3/", Title: "Каша из топора",
			Ingredients: []string{"Яйцо куриное — 2 шт", "кора дуба", "мох исландский", "пыльца фей"},
			Steps:       []string{"Смешать.", "Запечь."},
		},
		"optional unknown": {
			SourceID: "4", SourceURL: "https://www.povarenok.ru/recipes/show/4/", Title: "Яичница",
			Ingredients: []string{"Яйцо куриное — 2 шт", "Соль — по вкусу"},
			Steps:       []string{"Разбить.", "Зажарить."},
		},
	}
	for name, m := range cases {
		t.Run(name, func(t *testing.T) {
			full := norm.NormalizeSource(m)
			titleKey := "омлет"
			fullKey := DedupeKey(&titleKey, full.Lines)
			c := summarizeCompact(m, norm)
			if (c.rating != 0) != (full.RatingValue != nil) || c.votes != int(full.RatingCount) {
				t.Errorf("rating inputs = (%v, %d), want (%v, %d)", c.rating, c.votes, full.RatingValue, full.RatingCount)
			}
			if c.allMatched != full.AllMatched {
				t.Errorf("allMatched = %v, want %v", c.allMatched, full.AllMatched)
			}
			if c.filled != full.Filled() {
				t.Errorf("filled = %d, want %d", c.filled, full.Filled())
			}
			tk := titleKey
			if got, want := dedupeKeyOf(&tk, c.pendingIDs, c.pendingUnmatched, c.pendingTotal), fullKey; (got == nil) != (want == nil) || (got != nil && *got != *want) {
				t.Errorf("dedupe key = %v, want %v", got, want)
			}
			if c.views != full.Views {
				t.Errorf("views = %d, want %d", c.views, full.Views)
			}
		})
	}
}

// TestImportBoundedBatches proves the write pass processes the input in
// bounded batches: with BatchSize 2 no flushed batch is larger, and the
// small-batch run stores exactly what a large-batch run stores.
func TestImportBoundedBatches(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	mk := func(id int, title string) PovarenokRecipe {
		s := title
		return PovarenokRecipe{
			Title: ptr(s), PageURL: ptr("https://www.povarenok.ru/recipes/show/" + strconv.Itoa(id) + "/"),
			Views:        ptr(int64(100 * id)),
			Ingredients:  []Ingredient{{Name: ptr("Яйцо куриное"), Count: ptr("2 шт")}, {Name: ptr("Соль")}},
			CookingSteps: []string{"Смешать.", "Запечь."},
		}
	}
	a := filepath.Join(dir, "0.parquet")
	rows := []PovarenokRecipe{mk(1, "Блюдо один"), mk(2, "Блюдо два"), mk(3, "Блюдо три")}
	if err := parquet.WriteFile(a, rows); err != nil {
		t.Fatal(err)
	}
	b := filepath.Join(dir, "1.parquet")
	rowsB := []PovarenokRecipe{mk(4, "Блюдо четыре"), mk(2, "Блюдо два повтор"), mk(5, "Блюдо пять")}
	nosteps := mk(6, "Блюдо шесть")
	nosteps.CookingSteps = nil
	rowsB = append(rowsB, nosteps)
	if err := parquet.WriteFile(b, rowsB); err != nil {
		t.Fatal(err)
	}

	run := func(batch int, hook func(int)) string {
		st := streamStore(t)
		r := &Runner{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), LockClass: 0x464f4f44, BatchSize: batch, batchHook: hook}
		if _, err := r.RunPovarenok(ctx, PovarenokConfig{Recipes: []string{a, b}}); err != nil {
			t.Fatal(err)
		}
		return dumpCatalogue(t, ctx, st)
	}

	var sizes []int
	small := run(2, func(n int) { sizes = append(sizes, n) })
	if len(sizes) == 0 {
		t.Fatal("no batch was flushed")
	}
	for _, n := range sizes {
		if n > 2 {
			t.Errorf("flushed batch of %d, want at most 2", n)
		}
	}
	large := run(1000, nil)
	if small != large {
		t.Errorf("small-batch and large-batch runs store different recipes:\n%s\n%s", small, large)
	}
}

// dumpCatalogue renders the stored catalogue as comparable text: every
// recipe with its rating, its canonical version by source id, its columns
// and its lines (with ingredient names, not the per-database random ids),
// steps and equipment.
func dumpCatalogue(t *testing.T, ctx context.Context, st *store.Store) string {
	t.Helper()
	var s string
	err := st.Pool().QueryRow(ctx, `
SELECT coalesce(string_agg(row, chr(10) ORDER BY row), '') FROM (
  SELECT r.source_id || '|' || r.rating_bayes::text || '|' ||
    coalesce((SELECT c.source_id FROM food_recipes c WHERE c.id = r.canonical_id), '') || '|' ||
    r.title || '|' || coalesce(r.description, '') || '|' ||
    CASE WHEN r.dedupe_key IS NULL THEN '-'
      ELSE split_part(r.dedupe_key, ':', 1) || ':' || coalesce((
        SELECT md5(string_agg(DISTINCT g2.name, ',' ORDER BY g2.name))
        FROM food_recipe_ingredients i2 JOIN food_ingredients g2 ON g2.id = i2.ingredient_id
        WHERE i2.recipe_id = r.id AND NOT i2.optional AND NOT g2.staple), '') END || '|' ||
    r.all_matched::text || '|' || r.views::text || '|' || coalesce(r.likes::text, '') || '|' ||
    coalesce(r.total_min::text, '') || '|' || coalesce(r.kcal::text, '') || '|' ||
    coalesce((
      SELECT string_agg(i.raw || '~' || coalesce(g.name, '-') || '~' || coalesce(i.qty::text, '') || '~' ||
        coalesce(i.qty_max::text, '') || '~' || coalesce(i.unit, '') || '~' || coalesce(i.grams::text, '') || '~' ||
        i.optional::text || '~' || i.is_main::text, ';' ORDER BY i.pos)
      FROM food_recipe_ingredients i LEFT JOIN food_ingredients g ON g.id = i.ingredient_id
      WHERE i.recipe_id = r.id), '') || '|' ||
    coalesce((
      SELECT string_agg(s.text, ';' ORDER BY s.pos) FROM food_recipe_steps s WHERE s.recipe_id = r.id), '') || '|' ||
    coalesce((
      SELECT string_agg(e.equipment_code, ',' ORDER BY e.equipment_code)
      FROM food_recipe_equipment e WHERE e.recipe_id = r.id), '') AS row
  FROM food_recipes r WHERE r.workspace_id IS NULL
) s`).Scan(&s)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
