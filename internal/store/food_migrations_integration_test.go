package store_test

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"

	// Registers the "pgx" driver with database/sql for goose.
	_ "github.com/jackc/pgx/v5/stdlib"
)

// lastBeforeFood is the migration the food module builds on (00024_food_app).
const lastBeforeFood = 24

// foodTables are the tables of the food migrations; the list grows with them.
var foodTables = []string{
	"food_sources", "food_recipes", "food_recipe_ingredients", "food_recipe_steps",
	"food_recipe_equipment", "food_ingredients", "food_ingredient_unmatched", "food_aisles",
	"food_equipment", "food_cuisines", "food_known_dishes", "food_import_runs",
	"food_prefs", "food_member_prefs", "food_recipe_feedback", "food_favorites", "food_plan_entries",
	"food_plan_comments", "food_pantry_items", "food_shopping_manual", "food_shopping_overrides",
	"food_purchases", "food_applied_ops", "food_rate_events",
}

func tableExists(t *testing.T, sqlDB *sql.DB, name string) bool {
	t.Helper()
	var exists bool
	if err := sqlDB.QueryRow(`SELECT to_regclass($1) IS NOT NULL`, "public."+name).Scan(&exists); err != nil {
		t.Fatalf("check table %s: %v", name, err)
	}
	return exists
}

func extensionExists(t *testing.T, sqlDB *sql.DB, name string) bool {
	t.Helper()
	var exists bool
	if err := sqlDB.QueryRow(`SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = $1)`, name).Scan(&exists); err != nil {
		t.Fatalf("check extension %s: %v", name, err)
	}
	return exists
}

// TestFoodMigrations applies the food migrations on top of a database that
// already holds data, rolls them back with Down and applies them again.
func TestFoodMigrations(t *testing.T) {
	url := testdb.Start(t)
	ctx := context.Background()

	sqlDB, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}

	// A copy of the current schema with a user and a warehouse in it.
	if _, err := provider.UpTo(ctx, lastBeforeFood); err != nil {
		t.Fatalf("migrate to %d: %v", lastBeforeFood, err)
	}
	var userID string
	if err := sqlDB.QueryRow(`INSERT INTO users (oidc_issuer, oidc_subject) VALUES ('https://idp', 'u1') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := sqlDB.Exec(`INSERT INTO workspaces (name, created_by, app) VALUES ('Склад', $1, 'warehouse')`, userID); err != nil {
		t.Fatalf("insert workspace: %v", err)
	}
	if tableExists(t, sqlDB, "food_recipes") {
		t.Fatal("food tables exist before their migrations")
	}

	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("migrate up over existing data: %v", err)
	}
	for _, table := range foodTables {
		if !tableExists(t, sqlDB, table) {
			t.Errorf("table %s is missing after Up", table)
		}
	}
	if !extensionExists(t, sqlDB, "pg_trgm") {
		t.Error("pg_trgm is missing after Up")
	}
	var spaces int
	if err := sqlDB.QueryRow(`SELECT count(*) FROM workspaces`).Scan(&spaces); err != nil || spaces != 1 {
		t.Errorf("workspaces after Up = %d (%v), want 1", spaces, err)
	}

	if _, err := provider.DownTo(ctx, lastBeforeFood); err != nil {
		t.Fatalf("down to %d: %v", lastBeforeFood, err)
	}
	for _, table := range foodTables {
		if tableExists(t, sqlDB, table) {
			t.Errorf("table %s is still there after Down", table)
		}
	}
	if extensionExists(t, sqlDB, "pg_trgm") {
		t.Error("pg_trgm is still there after Down")
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}

// TestFoodMealsByDayMigration checks 00041: the old {"weekday","weekend"}
// meals become the positional {"days":[[...]×7]} schedule (snack dropped,
// missing weekday defaults to all meals, missing weekend to none), and
// Down rebuilds weekday from Monday and weekend from Saturday.
func TestFoodMealsByDayMigration(t *testing.T) {
	url := testdb.Start(t)
	ctx := context.Background()
	sqlDB, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 40); err != nil {
		t.Fatalf("migrate to 40: %v", err)
	}
	var userID string
	if err := sqlDB.QueryRow(`INSERT INTO users (oidc_issuer, oidc_subject) VALUES ('https://idp', 'u41') RETURNING id`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	insert := func(meals string) string {
		t.Helper()
		var ws string
		if err := sqlDB.QueryRow(`INSERT INTO workspaces (name, created_by, app) VALUES ('Семья', $1, 'food') RETURNING id`, userID).Scan(&ws); err != nil {
			t.Fatalf("insert workspace: %v", err)
		}
		if _, err := sqlDB.Exec(`INSERT INTO food_prefs (workspace_id, meals) VALUES ($1, $2::jsonb)`, ws, meals); err != nil {
			t.Fatalf("insert prefs: %v", err)
		}
		return ws
	}
	prod := insert(`{"weekday": ["breakfast", "lunch", "dinner", "snack"], "weekend": []}`)
	noWeekend := insert(`{"weekday": ["dinner", "breakfast"]}`)
	noWeekday := insert(`{"weekend": ["lunch"]}`)

	if _, err := provider.UpTo(ctx, 41); err != nil {
		t.Fatalf("migrate to 41: %v", err)
	}
	read := func(ws string) string {
		t.Helper()
		var meals string
		if err := sqlDB.QueryRow(`SELECT meals::text FROM food_prefs WHERE workspace_id = $1`, ws).Scan(&meals); err != nil {
			t.Fatalf("read meals: %v", err)
		}
		return meals
	}
	full := `["breakfast", "lunch", "dinner"]`
	wantProd := `{"days": [` + full + `, ` + full + `, ` + full + `, ` + full + `, ` + full + `, [], []]}`
	if got := read(prod); got != wantProd {
		t.Errorf("prod meals = %s, want %s", got, wantProd)
	}
	wd := `["breakfast", "dinner"]`
	wantNoWeekend := `{"days": [` + wd + `, ` + wd + `, ` + wd + `, ` + wd + `, ` + wd + `, [], []]}`
	if got := read(noWeekend); got != wantNoWeekend {
		t.Errorf("no-weekend meals = %s, want %s", got, wantNoWeekend)
	}
	wantNoWeekday := `{"days": [` + full + `, ` + full + `, ` + full + `, ` + full + `, ` + full + `, ["lunch"], ["lunch"]]}`
	if got := read(noWeekday); got != wantNoWeekday {
		t.Errorf("no-weekday meals = %s, want %s", got, wantNoWeekday)
	}

	if _, err := provider.DownTo(ctx, 40); err != nil {
		t.Fatalf("down to 40: %v", err)
	}
	if got, want := read(prod), `{"weekday": ["breakfast", "lunch", "dinner"], "weekend": []}`; got != want {
		t.Errorf("down prod meals = %s, want %s", got, want)
	}
	if got, want := read(noWeekday), `{"weekday": ["breakfast", "lunch", "dinner"], "weekend": ["lunch"]}`; got != want {
		t.Errorf("down no-weekday meals = %s, want %s", got, want)
	}
}

// TestFoodCatalogQueries runs the sqlc queries that use pg_trgm and full-text
// search against real rows: they prove sqlc generates code for % and
// similarity and that the folded search finds ё/е variants and synonyms.
func TestFoodCatalogQueries(t *testing.T) {
	url := testdb.Start(t)
	ctx := context.Background()
	if err := store.Migrate(ctx, url, testLogger()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	pool := st.Pool()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	exec(`INSERT INTO food_sources (code, name) VALUES ('manual', 'Свои рецепты')`)
	exec(`INSERT INTO food_aisles (code, name, sort) VALUES ('produce', 'Овощи', 1), ('other', 'Прочее', 9)`)
	exec(`INSERT INTO food_ingredients (name, synonyms, aisle) VALUES
		('свёкла', ARRAY['буряк', 'бурак'], 'produce'),
		('говядина', ARRAY[]::text[], 'other')`)
	exec(`INSERT INTO food_recipes (source, source_id, title, description) VALUES
		('manual', '1', 'Борщ с говядиной', 'Классический свёкла капуста'),
		('manual', '2', 'Шарлотка', 'Яблочный пирог')`)

	q := st.Queries()
	for _, word := range []string{"свекла", "буряк", "бурак"} {
		rows, err := q.FindFoodIngredients(ctx, db.FindFoodIngredientsParams{Word: word, RowLimit: 5})
		if err != nil {
			t.Fatalf("FindFoodIngredients(%q): %v", word, err)
		}
		if len(rows) != 1 || rows[0].Name != "свёкла" {
			t.Errorf("FindFoodIngredients(%q) = %+v, want only свёкла", word, rows)
		}
	}

	rows, err := q.SearchFoodRecipeTitles(ctx, db.SearchFoodRecipeTitlesParams{Query: "борщ", RowLimit: 10})
	if err != nil {
		t.Fatalf("SearchFoodRecipeTitles: %v", err)
	}
	if len(rows) != 1 || rows[0].Title != "Борщ с говядиной" || rows[0].Rank <= 0 {
		t.Errorf("SearchFoodRecipeTitles(борщ) = %+v, want the borscht only", rows)
	}
	// ё in the stored text is found by е in the query.
	rows, err = q.SearchFoodRecipeTitles(ctx, db.SearchFoodRecipeTitlesParams{Query: "свекла", RowLimit: 10})
	if err != nil || len(rows) != 1 {
		t.Errorf("SearchFoodRecipeTitles(свекла) = %+v (%v), want the borscht through the description", rows, err)
	}
}
