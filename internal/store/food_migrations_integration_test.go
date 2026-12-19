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

// TestFoodSingleShoppingListMigration checks 00051: per-week shopping data merges
// into one list per workspace without losing rows; the latest override and
// purchase win, pantry links follow the kept purchase, and Down restores the
// week columns.
func TestFoodSingleShoppingListMigration(t *testing.T) {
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
	if _, err := provider.UpTo(ctx, 50); err != nil {
		t.Fatalf("migrate to 50: %v", err)
	}
	var userID, wsID string
	if err := sqlDB.QueryRow(`INSERT INTO users (oidc_issuer, oidc_subject) VALUES ('https://idp', 'u51') RETURNING id`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.QueryRow(`INSERT INTO workspaces (name, created_by, app) VALUES ('Семья', $1, 'food') RETURNING id`, userID).Scan(&wsID); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := sqlDB.Exec(query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	exec(`INSERT INTO food_shopping_manual (workspace_id, week, name, qty, unit) VALUES
		($1, '2026-12-07', 'молоко', 1, 'l'),
		($1, '2026-12-14', 'молоко', 2, 'l'),
		($1, '2026-12-14', 'хлеб', 1, NULL)`, wsID)
	exec(`INSERT INTO food_shopping_overrides (workspace_id, week, product_key, qty, hidden, updated_at) VALUES
		($1, '2026-12-07', 'name:молоко', 1, false, '2026-12-07T10:00:00Z'),
		($1, '2026-12-14', 'name:молоко', NULL, true, '2026-12-14T10:00:00Z')`, wsID)
	var oldPurchase, newPurchase string
	if err := sqlDB.QueryRow(`INSERT INTO food_purchases (workspace_id, week, product_key, qty, bought_at)
		VALUES ($1, '2026-12-07', 'name:хлеб', 1, '2026-12-07T10:00:00Z') RETURNING id`, wsID).Scan(&oldPurchase); err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.QueryRow(`INSERT INTO food_purchases (workspace_id, week, product_key, qty, bought_at)
		VALUES ($1, '2026-12-14', 'name:хлеб', 2, '2026-12-14T10:00:00Z') RETURNING id`, wsID).Scan(&newPurchase); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO food_pantry_items (workspace_id, name, purchase_id) VALUES ($1, 'хлеб', $2)`, wsID, oldPurchase)
	exec(`INSERT INTO food_shopping_widgets (workspace_id, user_id, week, platform, conversation_id, remote_message_id) VALUES
		($1, $2, '2026-12-07', 'telegram', 'c1', 'm1'),
		($1, $2, '2026-12-14', 'telegram', 'c1', 'm2')`, wsID, userID)
	exec(`INSERT INTO food_shopping_live_messages (workspace_id, user_id, week, platform, conversation_id, remote_message_id) VALUES
		($1, $2, '2026-12-07', 'telegram', 'c1', 'l1'),
		($1, $2, '2026-12-14', 'telegram', 'c1', 'l2')`, wsID, userID)

	if _, err := provider.UpTo(ctx, 51); err != nil {
		t.Fatalf("migrate to 51: %v", err)
	}
	for _, table := range []string{"food_shopping_manual", "food_shopping_overrides", "food_purchases", "food_shopping_widgets", "food_shopping_live_messages"} {
		var exists bool
		if err := sqlDB.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = $1 AND column_name = 'week')`, table).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists {
			t.Errorf("%s still has a week column after 00051", table)
		}
	}
	var manual int
	if err := sqlDB.QueryRow(`SELECT count(*) FROM food_shopping_manual WHERE workspace_id = $1`, wsID).Scan(&manual); err != nil || manual != 3 {
		t.Errorf("manual rows = %d (%v), want all 3 kept", manual, err)
	}
	var qty *float64
	var hidden bool
	if err := sqlDB.QueryRow(`SELECT qty, hidden FROM food_shopping_overrides WHERE workspace_id = $1 AND product_key = 'name:молоко'`, wsID).Scan(&qty, &hidden); err != nil {
		t.Fatal(err)
	}
	if qty != nil || !hidden {
		t.Errorf("override = (%v, %v), want latest hidden with no qty", qty, hidden)
	}
	var keptPurchase, pantryPurchase string
	if err := sqlDB.QueryRow(`SELECT id FROM food_purchases WHERE workspace_id = $1 AND product_key = 'name:хлеб'`, wsID).Scan(&keptPurchase); err != nil {
		t.Fatal(err)
	}
	if keptPurchase != newPurchase {
		t.Errorf("kept purchase = %s, want latest %s", keptPurchase, newPurchase)
	}
	if err := sqlDB.QueryRow(`SELECT purchase_id FROM food_pantry_items WHERE workspace_id = $1 AND name = 'хлеб'`, wsID).Scan(&pantryPurchase); err != nil {
		t.Fatal(err)
	}
	if pantryPurchase != newPurchase {
		t.Errorf("pantry purchase_id = %s, want repointed to %s", pantryPurchase, newPurchase)
	}
	for _, table := range []string{"food_shopping_widgets", "food_shopping_live_messages"} {
		var n int
		if err := sqlDB.QueryRow(`SELECT count(*) FROM `+table+` WHERE workspace_id = $1`, wsID).Scan(&n); err != nil || n != 2 {
			t.Errorf("%s rows = %d (%v), want 2 kept", table, n, err)
		}
	}

	if _, err := provider.DownTo(ctx, 50); err != nil {
		t.Fatalf("down to 50: %v", err)
	}
	var weekNotNull string
	if err := sqlDB.QueryRow(`SELECT is_nullable FROM information_schema.columns WHERE table_name = 'food_shopping_manual' AND column_name = 'week'`).Scan(&weekNotNull); err != nil {
		t.Fatal(err)
	}
	if weekNotNull != "NO" {
		t.Errorf("week nullable = %s after Down, want NO", weekNotNull)
	}
}
