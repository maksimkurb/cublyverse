package importer_test

import (
	"context"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
)

// TestRecipeCounts pins food_ingredients.recipe_count: the import and the
// source switch keep it current, it counts distinct visible main catalogue
// recipes and drops to 0 when they go away.
func TestRecipeCounts(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	recipes, likes := fixture(t, "v1", false)
	if _, err := runner(st).RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes}); err != nil {
		t.Fatalf("import: %v", err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := st.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	recompute := func() int64 {
		t.Helper()
		n, err := st.Queries().FoodRecomputeIngredientRecipeCounts(ctx)
		if err != nil {
			t.Fatalf("recompute: %v", err)
		}
		return n
	}
	// stale counts the ingredients whose stored count differs from the truth.
	const stale = `SELECT count(*) FROM food_ingredients i WHERE i.recipe_count <>
		(SELECT count(DISTINCT r.id) FROM food_recipe_ingredients ri JOIN food_recipes r ON r.id = ri.recipe_id
		 WHERE ri.ingredient_id = i.id AND r.workspace_id IS NULL AND r.canonical_id IS NULL AND r.hidden_at IS NULL)`
	const used = `SELECT coalesce(max(recipe_count), 0) FROM food_ingredients`
	if got := count(t, st, used); got == 0 {
		t.Fatal("the import stored no recipe counts")
	}
	if got := count(t, st, stale); got != 0 {
		t.Fatalf("%d stale counts after the import", got)
	}
	if n := recompute(); n != 0 {
		t.Errorf("an unchanged catalogue rewrote %d rows", n)
	}

	// Two lines of one ingredient in one recipe count once.
	top := count(t, st, used)
	exec(`INSERT INTO food_recipe_ingredients (recipe_id, pos, raw, ingredient_id)
		SELECT recipe_id, pos + 100, raw, ingredient_id FROM food_recipe_ingredients WHERE ingredient_id IS NOT NULL`)
	recompute()
	if got := count(t, st, used); got != top {
		t.Errorf("top count with repeated lines = %d, want %d", got, top)
	}

	// Hidden and non-main recipes do not count.
	var ids []string
	rows, err := st.Pool().Query(ctx, `SELECT id::text FROM food_recipes ORDER BY source_id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil || len(ids) < 3 {
		t.Fatalf("recipes = %d (%v), want at least 3", len(ids), err)
	}
	exec(`UPDATE food_recipes SET canonical_id = NULL, hidden_at = NULL`)
	recompute()
	all := count(t, st, used)
	exec(`UPDATE food_recipes SET hidden_at = now() WHERE id = $1`, ids[0])
	exec(`UPDATE food_recipes SET canonical_id = $1 WHERE id = $2`, ids[2], ids[1])
	recompute()
	if got := count(t, st, used); got != all-2 {
		t.Errorf("top count with a hidden and a non-main recipe = %d, want %d", got, all-2)
	}

	// Switching the source off recomputes to zero, on brings them back.
	if _, err := importer.SetSourceEnabled(ctx, st, food.LockClassFood, importer.SourcePovarenok, false); err != nil {
		t.Fatal(err)
	}
	if got := count(t, st, used); got != 0 {
		t.Errorf("top count with the source off = %d, want 0", got)
	}
	if _, err := importer.SetSourceEnabled(ctx, st, food.LockClassFood, importer.SourcePovarenok, true); err != nil {
		t.Fatal(err)
	}
	if got := count(t, st, used); got == 0 {
		t.Error("counts did not come back with the source")
	}

	// Recipes that are gone leave nothing behind.
	exec(`DELETE FROM food_recipes WHERE workspace_id IS NULL`)
	recompute()
	if got := count(t, st, used); got != 0 {
		t.Errorf("top count without recipes = %d, want 0", got)
	}
}
