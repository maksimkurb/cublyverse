package food_test

import (
	"context"
	"slices"
	"testing"
)

func (e *env) exec(t testing.TB, query string, args ...any) {
	t.Helper()
	if _, err := e.st.Pool().Exec(context.Background(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func (e *env) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := e.st.Pool().QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// seedReference adds the reference rows the defaults read.
func (e *env) seedReference(t testing.TB) {
	t.Helper()
	e.exec(t, `INSERT INTO food_sources (code, name) VALUES ('manual', 'Свои рецепты')`)
	e.exec(t, `INSERT INTO food_aisles (code, name, sort) VALUES ('dairy', 'Молочное', 2), ('produce', 'Овощи', 1), ('other', 'Прочее', 9)`)
	e.exec(t, `INSERT INTO food_cuisines (code, name, familiar) VALUES ('russian', 'Русская', true), ('kazakh', 'Казахская', true), ('asian', 'Азиатская', false)`)
}

func TestPrefsDefaults(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seedReference(t)
	owner := e.user(t, "owner")
	friend := e.user(t, "friend")
	space, err := e.workspaces.Create(ctx, owner, "food", "Семья")
	if err != nil {
		t.Fatal(err)
	}

	// No row: every default of DESIGN §2.
	prefs, err := e.food.Prefs(ctx, owner, space.ID)
	if err != nil {
		t.Fatalf("Prefs: %v", err)
	}
	if prefs.Timezone != "Europe/Moscow" || prefs.WeekdayMaxMin != 45 || prefs.WeekendMaxMin != 90 || prefs.BreakfastMaxMin != 20 {
		t.Errorf("prefs = %+v, want Moscow, 45, 90, breakfast 20", prefs)
	}
	if !slices.Equal(prefs.Equipment, []string{"stove", "oven", "blender", "mixer"}) {
		t.Errorf("equipment = %v", prefs.Equipment)
	}
	if want := []string{"breakfast", "lunch", "dinner"}; len(prefs.Meals.Days) != 7 {
		t.Errorf("meals = %+v, want 7 days", prefs.Meals)
	} else {
		for i, day := range prefs.Meals.Days {
			if !slices.Equal(day, want) {
				t.Errorf("meals day %d = %v, want %v", i, day, want)
			}
		}
	}
	if !slices.Equal(prefs.CuisinesPrefer, []string{"kazakh", "russian"}) {
		t.Errorf("cuisines_prefer = %v, want the familiar ones", prefs.CuisinesPrefer)
	}
	if !slices.Equal(prefs.AisleOrder, []string{"produce", "dairy", "other"}) {
		t.Errorf("aisle_order = %v, want the table order", prefs.AisleOrder)
	}
	if prefs.OnboardedAt != nil || len(prefs.CuisinesAvoid) != 0 {
		t.Errorf("prefs = %+v, want not onboarded and nothing avoided", prefs)
	}

	// Servings follow the member count until somebody sets a number.
	if prefs.Servings != 1 || !prefs.ServingsAuto {
		t.Errorf("servings = %d (auto %v), want 1 (auto)", prefs.Servings, prefs.ServingsAuto)
	}
	if err := e.workspaces.AddMember(ctx, owner, space.ID, friend); err != nil {
		t.Fatal(err)
	}
	if prefs, err = e.food.Prefs(ctx, owner, space.ID); err != nil || prefs.Servings != 2 || !prefs.ServingsAuto {
		t.Errorf("servings after invite = %+v (%v), want 2 (auto)", prefs, err)
	}

	// A row with its own values wins; NULL columns still derive.
	e.exec(t, `INSERT INTO food_prefs (workspace_id, timezone, servings, weekday_max_min) VALUES ($1, 'Asia/Almaty', 3, 30)`, space.ID)
	if prefs, err = e.food.Prefs(ctx, owner, space.ID); err != nil {
		t.Fatal(err)
	}
	if prefs.Timezone != "Asia/Almaty" || prefs.Servings != 3 || prefs.ServingsAuto || prefs.WeekdayMaxMin != 30 || prefs.WeekendMaxMin != 90 {
		t.Errorf("prefs = %+v, want the stored values over the defaults", prefs)
	}
	if !slices.Equal(prefs.CuisinesPrefer, []string{"kazakh", "russian"}) {
		t.Errorf("cuisines_prefer = %v, want the default for a NULL column", prefs.CuisinesPrefer)
	}

	// Member settings are personal and default to "nothing set, nothing sent".
	member, err := e.food.MemberPrefs(ctx, friend, space.ID)
	if err != nil {
		t.Fatalf("MemberPrefs: %v", err)
	}
	if len(member.Allergens) != 0 || len(member.Notes) != 0 || member.OnboardedAt != nil ||
		member.Notify.Weekly || member.Notify.Morning || member.Notify.WeeklyAt != "sun 18:00" || member.Notify.MorningAt != "08:00" {
		t.Errorf("member prefs = %+v, want the defaults", member)
	}
	e.exec(t, `INSERT INTO food_member_prefs (workspace_id, user_id, allergens) VALUES ($1, $2, '{milk,nuts}')`, space.ID, friend)
	if member, err = e.food.MemberPrefs(ctx, friend, space.ID); err != nil || !slices.Equal(member.Allergens, []string{"milk", "nuts"}) {
		t.Errorf("member prefs = %+v (%v), want milk and nuts", member, err)
	}
	if member, err = e.food.MemberPrefs(ctx, owner, space.ID); err != nil || len(member.Allergens) != 0 {
		t.Errorf("owner sees %+v (%v), want their own empty settings", member, err)
	}
}

// planFixture creates a recipe owned by the space and a plan entry using it.
func (e *env) planFixture(t *testing.T, spaceID, userID string) (recipeID, entryID string) {
	t.Helper()
	ctx := context.Background()
	if err := e.st.Pool().QueryRow(ctx,
		`INSERT INTO food_recipes (workspace_id, source, source_id, title) VALUES ($1, 'manual', 'r1', 'Борщ') RETURNING id`,
		spaceID).Scan(&recipeID); err != nil {
		t.Fatalf("insert recipe: %v", err)
	}
	e.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, raw) VALUES ($1, 1, 'свёкла')`, recipeID)
	if err := e.st.Pool().QueryRow(ctx,
		`INSERT INTO food_plan_entries (workspace_id, day, slot, recipe_id, title_snapshot, servings, updated_by)
		 VALUES ($1, '2026-12-14', 'dinner', $2, 'Борщ', 2, $3) RETURNING id`,
		spaceID, recipeID, userID).Scan(&entryID); err != nil {
		t.Fatalf("insert plan entry: %v", err)
	}
	e.exec(t, `INSERT INTO food_plan_comments (workspace_id, day, user_id, text) VALUES ($1, '2026-12-14', $2, 'без лука')`, spaceID, userID)
	e.exec(t, `INSERT INTO food_recipe_feedback (workspace_id, recipe_id, user_id, stars) VALUES ($1, $2, $3, 5)`, spaceID, recipeID, userID)
	e.exec(t, `INSERT INTO food_favorites (workspace_id, recipe_id, added_by) VALUES ($1, $2, $3)`, spaceID, recipeID, userID)
	e.exec(t, `INSERT INTO food_prefs (workspace_id) VALUES ($1)`, spaceID)
	e.exec(t, `INSERT INTO food_member_prefs (workspace_id, user_id) VALUES ($1, $2)`, spaceID, userID)
	e.exec(t, `INSERT INTO food_purchases (workspace_id, product_key, bought_by) VALUES ($1, 'name:соль', $2)`, spaceID, userID)
	e.exec(t, `INSERT INTO food_pantry_items (workspace_id, name, purchase_id, updated_by)
		SELECT $1, 'соль', id, $2 FROM food_purchases`, spaceID, userID)
	e.exec(t, `INSERT INTO food_shopping_manual (workspace_id, name, added_by) VALUES ($1, 'хлеб', $2)`, spaceID, userID)
	e.exec(t, `INSERT INTO food_shopping_overrides (workspace_id, product_key, hidden) VALUES ($1, 'name:соль', true)`, spaceID)
	e.exec(t, `INSERT INTO food_applied_ops (workspace_id, op_id, kind) VALUES ($1, 'op-1', 'plan.set')`, spaceID)
	return recipeID, entryID
}

var spaceTables = []string{
	"food_recipes", "food_recipe_ingredients", "food_plan_entries", "food_plan_comments",
	"food_recipe_feedback", "food_favorites", "food_prefs", "food_member_prefs", "food_purchases",
	"food_pantry_items", "food_shopping_manual", "food_shopping_overrides", "food_applied_ops",
}

func TestDeleteSpaceRemovesFoodData(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seedReference(t)
	owner := e.user(t, "owner")
	space, err := e.workspaces.Create(ctx, owner, "food", "Семья")
	if err != nil {
		t.Fatal(err)
	}
	e.planFixture(t, space.ID, owner)
	for _, table := range spaceTables {
		if e.count(t, table) == 0 {
			t.Fatalf("fixture left %s empty", table)
		}
	}

	if err := e.workspaces.Delete(ctx, owner, space.ID); err != nil {
		t.Fatalf("delete space: %v", err)
	}
	for _, table := range spaceTables {
		if n := e.count(t, table); n != 0 {
			t.Errorf("%s has %d rows after the space is deleted, want 0", table, n)
		}
	}
}

func TestDeleteRecipeKeepsPlanEntry(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seedReference(t)
	owner := e.user(t, "owner")
	space, err := e.workspaces.Create(ctx, owner, "food", "Семья")
	if err != nil {
		t.Fatal(err)
	}
	recipeID, entryID := e.planFixture(t, space.ID, owner)

	e.exec(t, `DELETE FROM food_recipes WHERE id = $1`, recipeID)

	var recipe *string
	var title string
	if err := e.st.Pool().QueryRow(ctx, `SELECT recipe_id::text, title_snapshot FROM food_plan_entries WHERE id = $1`, entryID).Scan(&recipe, &title); err != nil {
		t.Fatalf("plan entry is gone: %v", err)
	}
	if recipe != nil || title != "Борщ" {
		t.Errorf("entry = (%v, %q), want (NULL, Борщ)", recipe, title)
	}
	if n := e.count(t, "food_recipe_feedback") + e.count(t, "food_favorites") + e.count(t, "food_recipe_ingredients"); n != 0 {
		t.Errorf("%d feedback, favourite or ingredient rows outlived the recipe", n)
	}
}

func TestSharedRowsOutliveTheirAuthor(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seedReference(t)
	owner := e.user(t, "owner")
	author := e.user(t, "author")
	space, err := e.workspaces.Create(ctx, owner, "food", "Семья")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.workspaces.AddMember(ctx, owner, space.ID, author); err != nil {
		t.Fatal(err)
	}
	e.planFixture(t, space.ID, author)

	e.exec(t, `DELETE FROM users WHERE id = $1`, author)

	// The family's plan stays; only the author's own data goes.
	for _, table := range []string{"food_plan_entries", "food_plan_comments", "food_favorites", "food_purchases", "food_pantry_items", "food_shopping_manual"} {
		if e.count(t, table) != 1 {
			t.Errorf("%s lost its row with the author", table)
		}
	}
	for _, table := range []string{"food_member_prefs", "food_recipe_feedback"} {
		if n := e.count(t, table); n != 0 {
			t.Errorf("%s keeps %d personal rows of a deleted user", table, n)
		}
	}
}

func TestShoppingTablesHaveNoWeekColumn(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, table := range []string{"food_shopping_manual", "food_shopping_overrides", "food_purchases", "food_shopping_widgets", "food_shopping_live_messages"} {
		var exists bool
		if err := e.st.Pool().QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = $1 AND column_name = 'week')`,
			table).Scan(&exists); err != nil {
			t.Fatalf("check %s: %v", table, err)
		}
		if exists {
			t.Errorf("%s still has a week column; the list is one per workspace", table)
		}
	}
}
