package importer_test

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/parquet-go/parquet-go"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
	"github.com/maksimkurb/cublyverse/internal/store"
)

type featureRow struct {
	Dish, Cuisine, Protein string
	Kcal, Fat, Fiber       *float64
	FiberPartial, Computed bool
	Labels, Equipment      []string
	MainPos                *int32
}

func featureRowOf(t *testing.T, st *store.Store, sourceID int) featureRow {
	t.Helper()
	var r featureRow
	err := st.Pool().QueryRow(context.Background(), `
		SELECT dish_type, coalesce(cuisine, ''), protein_kind, kcal, fat, fiber, fiber_partial, nutrition_computed, labels,
		       coalesce((SELECT array_agg(equipment_code ORDER BY equipment_code) FROM food_recipe_equipment WHERE recipe_id = r.id), '{}'),
		       (SELECT pos FROM food_recipe_ingredients WHERE recipe_id = r.id AND is_main)
		FROM food_recipes r WHERE source = 'povarenok' AND source_id = $1`, strconv.Itoa(sourceID)).
		Scan(&r.Dish, &r.Cuisine, &r.Protein, &r.Kcal, &r.Fat, &r.Fiber, &r.FiberPartial, &r.Computed, &r.Labels, &r.Equipment, &r.MainPos)
	if err != nil {
		t.Fatalf("recipe %d: %v", sourceID, err)
	}
	return r
}

func importFeatureRecipes(t *testing.T, st *store.Store, p *importer.Pipeline, recipes ...importer.PovarenokRecipe) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "0.parquet")
	if err := parquet.WriteFile(f, recipes); err != nil {
		t.Fatal(err)
	}
	if _, err := runner(st, p).RunPovarenok(context.Background(), importer.PovarenokConfig{Recipes: []string{f}, Restart: true}); err != nil {
		t.Fatalf("import: %v", err)
	}
}

func TestFeaturesStage(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	pipe := importer.NewPipeline(importer.DefaultStages()...)

	// Borscht with beans for six, no nutrition in the source.
	borscht := rec(1, "")
	borscht.Title = ptr("Борщ с фасолью")
	borscht.Kroshki = []string{"Бульоны и супы", "Горячие супы", "Борщ"}
	borscht.PortionsCount = ptr("6")
	borscht.NAEValue = nil
	borscht.Ingredients = []importer.Ingredient{
		line("Свёкла", "300 г"), line("Говядина", "500 г"), line("Капуста белокочанная", "300 г"),
		line("Картофель", "300 г"), line("Морковь", "150 г"), line("Лук репчатый", "100 г"),
		line("Томатная паста", "40 г"), line("Фасоль консервированная", "250 г"), line("Соль", "по вкусу"),
	}
	// A pie from a multicooker: baking words, no oven. Source nutrition kept.
	pie := rec(2, "")
	pie.Title = ptr("Курица в мультиварке")
	pie.Kroshki = []string{"Готовим в мультиварке"}
	pie.CookingSteps = []string{"Включите режим выпечка. Запекать 60 минут.", "Подавать горячим."}
	pie.PortionsCount = ptr("2")
	pie.NAEValue = &importer.NAEValue{PerPortion: &importer.Nutrition{Kcal: ptr(300.0), Protein: ptr(30.0), Fats: ptr(9.0), Carb: ptr(5.0)}}
	pie.Ingredients = []importer.Ingredient{line("Курица", "400 г"), line("Морковь", "100 г")}
	// Servings unknown, source nutrition per portion given: fibre cannot be said.
	noServings := rec(3, "")
	noServings.Title = ptr("Овощи в духовке")
	noServings.Kroshki = []string{"Горячие блюда"}
	noServings.CookingSteps = []string{"Запекать в духовке 30 минут."}
	noServings.PortionsCount = nil
	noServings.Ingredients = []importer.Ingredient{line("Морковь", "500 г"), line("Свёкла", "500 г")}

	importFeatureRecipes(t, st, pipe, borscht, pie, noServings)

	t.Run("borscht", func(t *testing.T) {
		r := featureRowOf(t, st, 1)
		if r.Dish != "soup" || r.Cuisine != "ukrainian" || r.Protein != "beef" {
			t.Errorf("dish/cuisine/protein = %s/%s/%s", r.Dish, r.Cuisine, r.Protein)
		}
		if r.Fiber == nil || *r.Fiber < 6.5 || *r.Fiber > 7.5 {
			t.Errorf("fibre = %v, want 6.5-7.5 g per serving", r.Fiber)
		}
		if r.FiberPartial {
			t.Errorf("fibre is partial though every line has grams")
		}
		if !slices.Equal(r.Labels, []string{"fiber_high", "low_fat"}) {
			t.Errorf("labels = %v", r.Labels)
		}
		if !r.Computed || r.Kcal == nil {
			t.Errorf("nutrition was not computed from the ingredients: %+v", r)
		}
		if r.MainPos == nil || *r.MainPos != 1 {
			t.Errorf("main ingredient pos = %v, want 1 (the beef, 500 g)", r.MainPos)
		}
		if len(r.Equipment) != 0 {
			t.Errorf("equipment = %v", r.Equipment)
		}
	})

	t.Run("source nutrition wins, baking words in a multicooker give no oven", func(t *testing.T) {
		r := featureRowOf(t, st, 2)
		if r.Computed || r.Kcal == nil || *r.Kcal != 300 || r.Fat == nil || *r.Fat != 9 {
			t.Errorf("source nutrition replaced: %+v", r)
		}
		if !slices.Equal(r.Labels, []string{"low_fat"}) {
			t.Errorf("labels = %v (fat 9 g, fibre %v)", r.Labels, r.Fiber)
		}
		if !slices.Equal(r.Equipment, []string{"multicooker"}) || r.Protein != "chicken" {
			t.Errorf("equipment/protein = %v/%s", r.Equipment, r.Protein)
		}
	})

	t.Run("unknown servings leave the fibre unknown", func(t *testing.T) {
		r := featureRowOf(t, st, 3)
		if r.Fiber != nil || r.Computed || len(r.Labels) != 1 || r.Labels[0] != "low_fat" {
			t.Errorf("row = %+v", r)
		}
		if !slices.Equal(r.Equipment, []string{"oven"}) {
			t.Errorf("equipment = %v", r.Equipment)
		}
	})

	t.Run("recompute reprocesses recipes loaded before the stage", func(t *testing.T) {
		if _, err := st.Pool().Exec(ctx, `TRUNCATE food_recipes CASCADE`); err != nil {
			t.Fatal(err)
		}
		importFeatureRecipes(t, st, importer.NewPipeline(importer.IngredientsStage()), borscht, pie, noServings)
		if r := featureRowOf(t, st, 1); r.Dish != "other" || r.Fiber != nil {
			t.Fatalf("features present before the stage: %+v", r)
		}
		if _, err := pipe.Recompute(ctx, st, food.LockClassFood, quiet(), importer.FeaturesStageName); err != nil {
			t.Fatal(err)
		}
		if r := featureRowOf(t, st, 1); r.Dish != "soup" || r.Protein != "beef" || r.Fiber == nil || *r.Fiber < 6.5 {
			t.Errorf("after recompute: %+v", r)
		}
	})

	t.Run("recompute refreshes computed nutrition and keeps the source's", func(t *testing.T) {
		before := featureRowOf(t, st, 1)
		// Twice the beef: the computed kcal must follow, the source kcal of recipe 2 must not.
		if _, err := st.Pool().Exec(ctx, `
			UPDATE food_recipe_ingredients SET grams = grams * 2
			WHERE recipe_id IN (SELECT id FROM food_recipes WHERE source_id IN ('1', '2')) AND (raw LIKE 'Говядина%' OR raw LIKE 'Курица%')`); err != nil {
			t.Fatal(err)
		}
		if _, err := pipe.Recompute(ctx, st, food.LockClassFood, quiet(), importer.FeaturesStageName); err != nil {
			t.Fatal(err)
		}
		after := featureRowOf(t, st, 1)
		if before.Kcal == nil || after.Kcal == nil || *after.Kcal <= *before.Kcal {
			t.Errorf("computed kcal %v -> %v, want an increase", before.Kcal, after.Kcal)
		}
		if r := featureRowOf(t, st, 2); r.Kcal == nil || *r.Kcal != 300 || r.Computed {
			t.Errorf("source kcal changed: %+v", r)
		}
	})

	t.Run("a changed source record drops the computed flag", func(t *testing.T) {
		changed := borscht
		changed.NAEValue = &importer.NAEValue{PerPortion: &importer.Nutrition{Kcal: ptr(200.0), Protein: ptr(10.0), Fats: ptr(5.0), Carb: ptr(20.0)}}
		importFeatureRecipes(t, st, pipe, changed)
		if r := featureRowOf(t, st, 1); r.Computed || r.Kcal == nil || *r.Kcal != 200 {
			t.Errorf("row = %+v", r)
		}
	})
}
