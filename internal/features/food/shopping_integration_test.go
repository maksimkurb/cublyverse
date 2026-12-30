package food_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

type shoppingFixture struct {
	*env
	svc      *food.Service
	notifier *recorder
	user     string
	space    string
	monday   time.Time
	ids      map[string]string
}

func newShoppingFixture(t *testing.T) *shoppingFixture {
	t.Helper()
	e := newEnv(t)
	e.seedReference(t)
	e.exec(t, `INSERT INTO food_aisles (code, name, sort) VALUES ('produce', 'Овощи', 1), ('dairy', 'Молочка', 2), ('meat_fish', 'Мясо и рыба', 4), ('grocery', 'Бакалея', 5), ('other', 'Прочее', 99) ON CONFLICT (code) DO UPDATE SET name = excluded.name, sort = excluded.sort`)
	rec := &recorder{}
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC) // a Monday
	f := &shoppingFixture{env: e, notifier: rec, ids: map[string]string{}, monday: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)}
	f.svc = food.New(e.st, e.workspaces, food.WithNotifier(rec), food.WithClock(func() time.Time { return now }))
	f.user = e.user(t, "owner")
	space, err := e.workspaces.Create(context.Background(), f.user, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	f.space = space.ID
	f.ingredient(t, "морковь", "produce", false, 75, 0)
	f.ingredient(t, "молоко", "dairy", false, 0, 1)
	f.ingredient(t, "соль", "grocery", true, 0, 0)
	return f
}

func (f *shoppingFixture) ingredient(t *testing.T, name, aisle string, staple bool, piece, ml float64) {
	t.Helper()
	var pieceArg, mlArg any
	if piece > 0 {
		pieceArg = piece
	}
	if ml > 0 {
		mlArg = ml
	}
	var id string
	if err := f.st.Pool().QueryRow(context.Background(),
		`INSERT INTO food_ingredients (name, aisle, staple, piece_grams, ml_grams) VALUES ($1, $2, $3, $4, $5) RETURNING id::text`,
		name, aisle, staple, pieceArg, mlArg).Scan(&id); err != nil {
		t.Fatalf("insert ingredient: %v", err)
	}
	f.ids[name] = id
}

func (f *shoppingFixture) recipe(t *testing.T, title string, servings int, lines ...[]any) string {
	t.Helper()
	var id string
	if err := f.st.Pool().QueryRow(context.Background(),
		`INSERT INTO food_recipes (source, source_id, title, servings) VALUES ('manual', gen_random_uuid()::text, $1, $2) RETURNING id::text`,
		title, servings).Scan(&id); err != nil {
		t.Fatalf("insert recipe: %v", err)
	}
	for i, l := range lines {
		var ing any
		if name := l[0].(string); name != "" {
			if id, ok := f.ids[name]; ok {
				ing = id
			}
		}
		f.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw, qty, unit, grams) VALUES ($1::uuid, $2, $3::uuid, $4, $5, $6, $7)`,
			id, i, ing, l[0].(string), l[1], l[2], l[3])
	}
	return id
}

func (f *shoppingFixture) plan(t *testing.T, day string, slot, recipeID string, servings int, cookMode, status string) {
	t.Helper()
	f.exec(t, `INSERT INTO food_plan_entries (workspace_id, day, slot, recipe_id, title_snapshot, servings, cook_mode, status)
		VALUES ((SELECT id FROM workspaces WHERE id::text = $1), $2::date, $3, $4::uuid, 'Блюдо', $5, $6, $7)`,
		f.space, day, slot, recipeID, servings, cookMode, status)
}

func (f *shoppingFixture) pantry(t *testing.T, name string, qty *float64, unit, level string) {
	t.Helper()
	var ing any
	if id, ok := f.ids[name]; ok {
		ing = id
	}
	f.exec(t, `INSERT INTO food_pantry_items (workspace_id, ingredient_id, name, qty, unit, level)
		VALUES ((SELECT id FROM workspaces WHERE id::text = $1), $2::uuid, $3, $4, $5, $6)`,
		f.space, ing, name, qty, unit, level)
}

func (f *shoppingFixture) purchase(t *testing.T, productKey string, qty *float64, unit string) {
	t.Helper()
	f.exec(t, `INSERT INTO food_purchases (workspace_id, product_key, qty, unit) VALUES
		((SELECT id FROM workspaces WHERE id::text = $1), $2, $3, $4)`,
		f.space, productKey, qty, unit)
}

func shoppingQty(t *testing.T, lines []food.ShoppingLine, key string) *food.ShoppingLine {
	t.Helper()
	for i, l := range lines {
		if l.ProductKey == key && !l.NoQty {
			return &lines[i]
		}
	}
	return nil
}

func TestShoppingGramsAndToTaste(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	rid := f.recipe(t, "Суп", 2, []any{"морковь", 300.0, "g", 300.0}, []any{"морковь", 2.0, "pcs", nil})
	f.plan(t, "2026-12-14", "dinner", rid, 2, "cook", "planned")
	if _, err := f.svc.AddShoppingRecipes(ctx, f.user, f.space, "2026-12-14"); err != nil {
		t.Fatal(err)
	}
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	// 300 g + 2 pcs (75 g each) = 450 g.
	l := shoppingQty(t, list.Lines, "ing:"+f.ids["морковь"])
	if l == nil || l.Qty == nil || *l.Qty != 450 {
		t.Fatalf("carrot = %+v, want 450 g", l)
	}
	if len(l.Sources) != 1 || l.Sources[0].Title != "Блюдо" || l.Sources[0].Day != "2026-12-14" {
		t.Errorf("sources = %+v, want the dish and its day", l.Sources)
	}
}

func TestShoppingPantryAndStaples(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	rid := f.recipe(t, "Каша", 1, []any{"молоко", 500.0, "ml", 500.0}, []any{"соль", 5.0, "g", 5.0})
	f.plan(t, "2026-12-14", "breakfast", rid, 1, "cook", "planned")
	if _, err := f.svc.AddShoppingRecipes(ctx, f.user, f.space, "2026-12-14"); err != nil {
		t.Fatal(err)
	}

	// Both products are explicit rows; the pantry only annotates them.
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	salt := shoppingQty(t, list.Lines, "ing:"+f.ids["соль"])
	if salt == nil || salt.Have != "none" {
		t.Errorf("salt = %+v, want listed and not claimed to be at home", salt)
	}
	milk := shoppingQty(t, list.Lines, "ing:"+f.ids["молоко"])
	if milk == nil || milk.Qty == nil || *milk.Qty != 500 || milk.Have != "none" {
		t.Fatalf("milk = %+v, want 500 and have none", milk)
	}

	// What is at home never subtracts the row; it changes the annotation.
	f.pantry(t, "молоко", f64(200), "ml", "have")
	f.pantry(t, "соль", nil, "", "out")
	list, err = f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	milk = shoppingQty(t, list.Lines, "ing:"+f.ids["молоко"])
	if milk == nil || milk.Qty == nil || *milk.Qty != 500 || milk.Have != "low" {
		t.Errorf("milk after pantry = %+v, want 500 and have low", milk)
	}
	salt = shoppingQty(t, list.Lines, "ing:"+f.ids["соль"])
	if salt == nil || salt.Have != "none" {
		t.Errorf("salt with out row = %+v, want listed and have none", salt)
	}
}

func TestShoppingSkipsNonPlanned(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	r1 := f.recipe(t, "Суп", 1, []any{"морковь", 100.0, "g", 100.0})
	r2 := f.recipe(t, "Каша", 1, []any{"молоко", 100.0, "ml", 100.0})
	f.plan(t, "2026-12-14", "dinner", r1, 1, "cook", "cooked")
	f.plan(t, "2026-12-15", "dinner", r2, 1, "cook", "skipped")
	r3 := f.recipe(t, "Остатки", 1, []any{"морковь", 50.0, "g", 50.0})
	f.plan(t, "2026-12-15", "lunch", r3, 1, "leftover", "planned")
	res, err := f.svc.AddShoppingRecipes(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 0 || res.Skipped != 0 {
		t.Errorf("add recipes = %+v, want nothing for cooked/skipped/leftover", res)
	}
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Lines) != 0 {
		t.Errorf("lines = %+v, want none", list.Lines)
	}
}

func TestShoppingManualMergeAndAdjust(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	rid := f.recipe(t, "Каша", 1, []any{"молоко", 500.0, "ml", 500.0})
	f.plan(t, "2026-12-14", "breakfast", rid, 1, "cook", "planned")

	created, err := f.svc.CreateShoppingManualLines(ctx, f.user, f.space, []food.ShoppingManualInput{{
		Week: "2026-12-14", Name: "молоко", Qty: f64(200), Unit: "ml",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(created) != 1 || created[0].AddedByName == "" && created[0].AddedBy == "" {
		t.Errorf("manual author = %+v, want the caller", created[0])
	}
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	// The explicit line stands alone; the recipe only annotates it.
	milk := shoppingQty(t, list.Lines, "ing:"+f.ids["молоко"])
	if milk == nil || milk.Qty == nil || *milk.Qty != 200 {
		t.Fatalf("milk = %+v, want 200 (no automatic recipe add)", milk)
	}
	if len(milk.Manual) != 1 {
		t.Fatalf("manual parts = %+v, want 1", milk.Manual)
	}
	if len(milk.Sources) != 1 || milk.Sources[0].Title != "Блюдо" {
		t.Errorf("sources = %+v, want the planned dish annotation", milk.Sources)
	}

	// Adjust via op_id, replay is idempotent.
	adj, err := f.svc.AdjustShoppingManualLine(ctx, f.user, f.space, created[0].ID, "op1", 100)
	if err != nil {
		t.Fatal(err)
	}
	if adj.Qty == nil || *adj.Qty != 300 {
		t.Fatalf("adjusted qty = %v, want 300", adj.Qty)
	}
	again, err := f.svc.AdjustShoppingManualLine(ctx, f.user, f.space, created[0].ID, "op1", 100)
	if err != nil || again.Qty == nil || *again.Qty != 300 {
		t.Fatalf("replay = %v %v, want 300", again.Qty, err)
	}
	if f.notifier.count() == 0 {
		t.Errorf("notifier was not called")
	}

	// Deleting the explicit line removes the row: the recipe does not bring
	// it back on its own.
	if err := f.svc.DeleteShoppingManualLine(ctx, f.user, f.space, created[0].ID); err != nil {
		t.Fatal(err)
	}
	list, err = f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	if milk = shoppingQty(t, list.Lines, "ing:"+f.ids["молоко"]); milk != nil {
		t.Errorf("after delete = %+v, want no row", milk)
	}
}

func TestShoppingOverrideEditHideRestore(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	rid := f.recipe(t, "Каша", 1, []any{"молоко", 500.0, "ml", 500.0})
	f.plan(t, "2026-12-14", "breakfast", rid, 1, "cook", "planned")
	if _, err := f.svc.AddShoppingRecipes(ctx, f.user, f.space, "2026-12-14"); err != nil {
		t.Fatal(err)
	}
	key := "ing:" + f.ids["молоко"]

	if _, err := f.svc.SetShoppingOverride(ctx, f.user, f.space, key, "2026-12-14", f64(100), strp("g"), false); err != nil {
		t.Fatal(err)
	}
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	milk := shoppingQty(t, list.Lines, key)
	if milk == nil || milk.Qty == nil || *milk.Qty != 100 || !milk.Edited {
		t.Fatalf("edited = %+v, want 100 edited", milk)
	}

	// The edit survives a plan change: recipes never recompute the list.
	rid2 := f.recipe(t, "Омлет", 1, []any{"молоко", 200.0, "ml", 200.0})
	f.plan(t, "2026-12-15", "breakfast", rid2, 1, "cook", "planned")
	list, err = f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	milk = shoppingQty(t, list.Lines, key)
	if milk == nil || milk.Qty == nil || *milk.Qty != 100 {
		t.Fatalf("after plan change = %+v, want override 100 kept", milk)
	}

	// Hide, then restore by clearing.
	if _, err := f.svc.SetShoppingOverride(ctx, f.user, f.space, key, "2026-12-14", nil, nil, true); err != nil {
		t.Fatal(err)
	}
	list, _ = f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	milk = shoppingQty(t, list.Lines, key)
	if milk == nil || !milk.Hidden {
		t.Fatalf("hidden = %+v, want hidden", milk)
	}
	if _, err := f.svc.SetShoppingOverride(ctx, f.user, f.space, key, "2026-12-14", nil, nil, false); err != nil {
		t.Fatal(err)
	}
	list, _ = f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	milk = shoppingQty(t, list.Lines, key)
	if milk == nil || milk.Hidden || milk.Qty == nil || *milk.Qty != 500 {
		t.Errorf("restored = %+v, want 500 visible", milk)
	}
}

func TestShoppingUnrecognisedPantrySubtractsNothing(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	rid := f.recipe(t, "Каша", 1, []any{"молоко", 500.0, "ml", 500.0})
	f.plan(t, "2026-12-14", "breakfast", rid, 1, "cook", "planned")
	if _, err := f.svc.AddShoppingRecipes(ctx, f.user, f.space, "2026-12-14"); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO food_pantry_items (workspace_id, name, qty, unit, level) VALUES
		((SELECT id FROM workspaces WHERE id::text = $1), 'что-то неведомое', 500, 'ml', 'have')`, f.space)
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	milk := shoppingQty(t, list.Lines, "ing:"+f.ids["молоко"])
	if milk == nil || milk.Qty == nil || *milk.Qty != 500 || milk.Have != "none" {
		t.Errorf("milk = %+v, want 500 untouched and have none", milk)
	}
}

func TestShoppingPurchasesAndAisleOrder(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	r1 := f.recipe(t, "Суп", 1, []any{"морковь", 100.0, "g", 100.0})
	r2 := f.recipe(t, "Каша", 1, []any{"молоко", 100.0, "ml", 100.0})
	f.plan(t, "2026-12-14", "dinner", r1, 1, "cook", "planned")
	f.plan(t, "2026-12-14", "breakfast", r2, 1, "cook", "planned")
	if _, err := f.svc.AddShoppingRecipes(ctx, f.user, f.space, "2026-12-14"); err != nil {
		t.Fatal(err)
	}
	// Purchase rows of this week do not subtract the pantry, but mark bought.
	f.purchase(t, "ing:"+f.ids["молоко"], f64(100), "ml")
	f.exec(t, `INSERT INTO food_pantry_items (workspace_id, ingredient_id, name, qty, unit, level, purchase_id) VALUES
		((SELECT id FROM workspaces WHERE id::text = $1), $2::uuid, 'молоко', 100, 'ml', 'have',
		(SELECT id FROM food_purchases WHERE workspace_id = (SELECT id FROM workspaces WHERE id::text = $1) AND product_key = $3))`,
		f.space, f.ids["молоко"], "ing:"+f.ids["молоко"])
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	milk := shoppingQty(t, list.Lines, "ing:"+f.ids["молоко"])
	if milk == nil || !milk.Bought {
		t.Fatalf("milk = %+v, want bought", milk)
	}
	if len(list.Lines) != 2 || list.Lines[0].Aisle != "produce" {
		t.Errorf("aisles = %+v, want produce first (space order)", list.Lines)
	}
	if len(milk.Sources) != 1 {
		t.Errorf("sources = %+v, want the dish", milk.Sources)
	}
}

func TestShoppingAddRecipesReadsRawAmounts(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	rid := f.recipe(t, "Щи", 1, []any{"Лук — 1 шт", nil, nil, nil})
	f.plan(t, "2026-12-14", "dinner", rid, 1, "cook", "planned")
	if _, err := f.svc.AddShoppingRecipes(ctx, f.user, f.space, "2026-12-14"); err != nil {
		t.Fatal(err)
	}
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Lines) != 1 {
		t.Fatalf("lines = %+v, want one line", list.Lines)
	}
	l := list.Lines[0]
	if l.Name != "Лук" || l.Qty == nil || *l.Qty != 1 || l.NoQty || len(l.Manual) != 1 || l.Manual[0].Name != "Лук" {
		t.Fatalf("line = %+v, want Лук 1 with no «по вкусу»", l)
	}
}

func TestShoppingAddRecipesButton(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	r1 := f.recipe(t, "Суп", 1, []any{"морковь", 300.0, "g", 300.0})
	r2 := f.recipe(t, "Каша", 1, []any{"молоко", 500.0, "ml", 500.0})
	f.plan(t, "2026-12-14", "dinner", r1, 1, "cook", "planned")
	f.plan(t, "2026-12-15", "breakfast", r2, 1, "cook", "planned")

	// Nothing is in the list until the person asks for the recipe products.
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil || len(list.Lines) != 0 {
		t.Fatalf("before = %+v (%v), want empty", list, err)
	}
	res, err := f.svc.AddShoppingRecipes(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 2 || res.Skipped != 0 {
		t.Fatalf("first add = %+v, want added 2", res)
	}
	list, err = f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	carrot := shoppingQty(t, list.Lines, "ing:"+f.ids["морковь"])
	if carrot == nil || carrot.Qty == nil || *carrot.Qty != 300 || len(carrot.Sources) != 1 {
		t.Fatalf("carrot = %+v, want 300 annotated", carrot)
	}
	if len(carrot.Manual) != 1 || carrot.Manual[0].Origin != "recipe" {
		t.Errorf("carrot parts = %+v, want one recipe part", carrot.Manual)
	}
	// Repeating the button leaves existing products alone.
	res, err = f.svc.AddShoppingRecipes(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 0 || res.Skipped != 2 {
		t.Fatalf("second add = %+v, want skipped 2", res)
	}
	// Deleting a line and pressing the button again adds it back: an explicit
	// command wins over the earlier delete.
	if err := f.svc.DeleteShoppingManualLine(ctx, f.user, f.space, carrot.Manual[0].ID); err != nil {
		t.Fatal(err)
	}
	res, err = f.svc.AddShoppingRecipes(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 1 {
		t.Fatalf("readd = %+v, want added 1", res)
	}
}

func TestShoppingManualAddClearsHiddenOverride(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	rid := f.recipe(t, "Каша", 1, []any{"молоко", 500.0, "ml", 500.0})
	f.plan(t, "2026-12-14", "breakfast", rid, 1, "cook", "planned")
	f.pantry(t, "молоко", f64(500), "ml", "have")
	key := "ing:" + f.ids["молоко"]

	// Hide the product, then add it by hand: the addition always wins.
	if _, err := f.svc.SetShoppingOverride(ctx, f.user, f.space, key, "2026-12-14", nil, nil, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CreateShoppingManualLines(ctx, f.user, f.space, []food.ShoppingManualInput{{
		Week: "2026-12-14", Name: "молоко", Qty: f64(200), Unit: "ml",
	}}); err != nil {
		t.Fatal(err)
	}
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	milk := shoppingQty(t, list.Lines, key)
	if milk == nil || milk.Hidden || milk.Qty == nil || *milk.Qty != 200 {
		t.Fatalf("milk = %+v, want visible 200 even with milk at home and recipe need", milk)
	}
	if milk.Have != "have" {
		t.Errorf("milk have = %q, want have annotation", milk.Have)
	}
}

func TestShoppingAddMissingBulk(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	// A recipe outside the plan: carrot fully missing, milk partially at home.
	rid := f.recipe(t, "Рагу", 2, []any{"морковь", 400.0, "g", 400.0}, []any{"молоко", 500.0, "ml", 500.0})
	_ = rid
	f.pantry(t, "молоко", f64(200), "ml", "have")
	// The client computed the missing amounts and posts them as one batch.
	created, err := f.svc.CreateShoppingManualLines(ctx, f.user, f.space, []food.ShoppingManualInput{
		{Week: "2026-12-14", Name: "морковь", Qty: f64(400), Unit: "g"},
		{Week: "2026-12-14", Name: "молоко", Qty: f64(300), Unit: "ml"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(created) != 2 {
		t.Fatalf("created = %+v, want 2", created)
	}
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	carrot := shoppingQty(t, list.Lines, "ing:"+f.ids["морковь"])
	if carrot == nil || carrot.Qty == nil || *carrot.Qty != 400 {
		t.Errorf("carrot = %+v, want 400 manual", carrot)
	}
}

func TestShoppingGuardsSpace(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	stranger := f.user + "-x"
	_ = stranger
	other := f.env.user(t, "stranger")
	if _, err := f.svc.ShoppingList(ctx, other, f.space, "2026-12-14"); err == nil {
		t.Errorf("foreign ShoppingList succeeded")
	}
	if _, err := f.svc.CreateShoppingManualLines(ctx, other, f.space, []food.ShoppingManualInput{{Week: "2026-12-14", Name: "хлеб"}}); err == nil {
		t.Errorf("foreign create succeeded")
	}
	if _, err := f.svc.SetShoppingOverride(ctx, other, f.space, "name:хлеб", "2026-12-14", f64(1), nil, false); err == nil {
		t.Errorf("foreign override succeeded")
	}
}

func strp(s string) *string { return &s }

var _ = uuid.NewString
var _ pgtype.UUID

func TestShoppingClearSingleList(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	qty := 2.0
	// Lines with different legacy weeks merge into the same workspace list.
	for _, week := range []string{"2026-12-14", "2026-12-21"} {
		if _, err := f.svc.CreateShoppingManualLines(ctx, f.user, f.space,
			[]food.ShoppingManualInput{{Week: week, Name: "морковь", Qty: &qty, Unit: "pcs"}}); err != nil {
			t.Fatalf("add line: %v", err)
		}
	}
	if _, err := f.svc.SetShoppingOverride(ctx, f.user, f.space, "name:соль", "2026-12-14", &qty, nil, true); err != nil {
		t.Fatalf("set override: %v", err)
	}
	f.purchase(t, "name:соль", &qty, "pcs")

	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	carrot := shoppingQty(t, list.Lines, "ing:"+f.ids["морковь"])
	if carrot == nil || carrot.Qty == nil || *carrot.Qty != 300 || carrot.Unit != "g" || len(carrot.Manual) != 2 {
		t.Fatalf("merged carrot = %+v, want 300 g (4 pcs from two weeks)", carrot)
	}

	cleared, err := f.svc.ClearShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("clear: %v", err)
	}
	if cleared != 2 {
		t.Errorf("cleared = %d, want 2 explicit lines", cleared)
	}
	for _, week := range []string{"2026-12-14", "2026-12-21"} {
		list, err := f.svc.ShoppingList(ctx, f.user, f.space, week)
		if err != nil {
			t.Fatalf("list after clear: %v", err)
		}
		if len(list.Lines) != 0 {
			t.Errorf("list has %d lines after clear, want 0: %+v", len(list.Lines), list.Lines)
		}
	}
	if _, err := f.svc.ClearShoppingList(ctx, f.user, f.space, "2026-12-15"); err == nil {
		t.Error("clearing with a non-Monday legacy week did not fail")
	}
}

func TestShoppingRecipesMergeEggSubproducts(t *testing.T) {
	f := newShoppingFixture(t)
	f.ingredient(t, "яйцо куриное", "dairy", false, 55, 0)
	f.ingredient(t, "желток яичный", "dairy", false, 18, 0)
	ctx := context.Background()
	recipeID := f.recipe(t, "Омлет", 1,
		[]any{"желток яичный", 2.0, "", nil},
		[]any{"яйцо куриное", 1.0, "", nil},
	)
	f.plan(t, "2026-12-14", "breakfast", recipeID, 1, "cook", "planned")

	if _, err := f.svc.AddShoppingRecipes(ctx, f.user, f.space, "2026-12-14"); err != nil {
		t.Fatalf("add recipes: %v", err)
	}
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	eggKey := "ing:" + f.ids["яйцо куриное"]
	yolkKey := "ing:" + f.ids["желток яичный"]
	if line := shoppingQty(t, list.Lines, yolkKey); line != nil {
		t.Errorf("yolk line still in the list: %+v", line)
	}
	egg := shoppingQty(t, list.Lines, eggKey)
	// 3 eggs weigh 3 × the 55 g piece weight; the list sums in grams.
	if egg == nil || egg.Qty == nil || *egg.Qty != 165 || egg.Unit != "g" {
		t.Fatalf("egg line = %+v, want 165 g (3 eggs: 2 yolks + 1 whole)", egg)
	}
}

func TestShoppingRename(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	add := func(name string, qty float64) {
		t.Helper()
		if _, err := f.svc.CreateShoppingManualLines(ctx, f.user, f.space, []food.ShoppingManualInput{{Name: name, Qty: f64(qty), Unit: "pcs"}}); err != nil {
			t.Fatal(err)
		}
	}
	list := func() []food.ShoppingLine {
		t.Helper()
		l, err := f.svc.ShoppingList(ctx, f.user, f.space, "")
		if err != nil {
			t.Fatal(err)
		}
		return l.Lines
	}
	add("тарталетка", 2)
	old := list()[0].ProductKey
	if _, err := f.svc.SetShoppingOverride(ctx, f.user, f.space, old, "", f64(5), nil, false); err != nil {
		t.Fatal(err)
	}

	key, err := f.svc.RenameShoppingLine(ctx, f.user, f.space, old, "корзиночка")
	if err != nil {
		t.Fatal(err)
	}
	got := list()
	if len(got) != 1 || got[0].ProductKey != key || got[0].Name != "корзиночка" || !got[0].Edited {
		t.Fatalf("after rename = %+v, want one edited row under the new name", got)
	}

	// Renaming onto a product already listed merges the rows without the edit.
	add("морковь", 1)
	if _, err := f.svc.RenameShoppingLine(ctx, f.user, f.space, key, "морковь"); err != nil {
		t.Fatal(err)
	}
	got = list()
	if len(got) != 1 || got[0].Edited || len(got[0].Manual) != 2 {
		t.Fatalf("after merge = %+v, want one row of two parts", got)
	}
}
