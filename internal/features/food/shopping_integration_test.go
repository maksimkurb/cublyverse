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
	e.exec(t, `INSERT INTO food_aisles (code, name, sort) VALUES ('produce', 'Овощи', 1), ('dairy', 'Молочка', 2), ('grocery', 'Бакалея', 5), ('other', 'Прочее', 99) ON CONFLICT (code) DO UPDATE SET name = excluded.name, sort = excluded.sort`)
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
	f.exec(t, `INSERT INTO food_purchases (workspace_id, week, product_key, qty, unit) VALUES
		((SELECT id FROM workspaces WHERE id::text = $1), '2026-12-14', $2, $3, $4)`,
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
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	// 300 g + 2 pcs (75 g each) = 450 g.
	l := shoppingQty(t, list.Lines, "ing:"+f.ids["морковь"])
	if l == nil || l.Qty == nil || *l.Qty != 450 {
		t.Fatalf("carrot = %+v, want 450 g", l)
	}
	if len(l.Sources) != 1 || l.Sources[0].Title != "Блюдо" {
		t.Errorf("sources = %+v, want the dish", l.Sources)
	}
}

func TestShoppingPantryAndStaples(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	rid := f.recipe(t, "Каша", 1, []any{"молоко", 500.0, "ml", 500.0}, []any{"соль", 5.0, "g", 5.0})
	f.plan(t, "2026-12-14", "breakfast", rid, 1, "cook", "planned")

	// Staple salt is closed without an out row; milk is listed fully.
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	if shoppingQty(t, list.Lines, "ing:"+f.ids["соль"]) != nil {
		t.Errorf("staple salt listed without an out row")
	}
	milk := shoppingQty(t, list.Lines, "ing:"+f.ids["молоко"])
	if milk == nil || milk.Qty == nil || *milk.Qty != 500 {
		t.Fatalf("milk = %+v, want 500", milk)
	}

	// Milk at home subtracts; salt marked out opens the full need.
	f.pantry(t, "молоко", f64(200), "ml", "have")
	f.pantry(t, "соль", nil, "", "out")
	list, err = f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	milk = shoppingQty(t, list.Lines, "ing:"+f.ids["молоко"])
	if milk == nil || milk.Qty == nil || *milk.Qty != 300 {
		t.Errorf("milk after pantry = %+v, want 300", milk)
	}
	if shoppingQty(t, list.Lines, "ing:"+f.ids["соль"]) == nil {
		t.Errorf("staple with out row is missing")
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
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Lines) != 0 {
		t.Errorf("lines = %+v, want none for cooked/skipped/leftover", list.Lines)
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
	milk := shoppingQty(t, list.Lines, "ing:"+f.ids["молоко"])
	if milk == nil || milk.Qty == nil || *milk.Qty != 700 {
		t.Fatalf("milk = %+v, want 700 merged", milk)
	}
	if len(milk.Manual) != 1 {
		t.Fatalf("manual parts = %+v, want 1", milk.Manual)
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

	// Delete removes the manual part; the plan part stays.
	if err := f.svc.DeleteShoppingManualLine(ctx, f.user, f.space, created[0].ID); err != nil {
		t.Fatal(err)
	}
	list, err = f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	milk = shoppingQty(t, list.Lines, "ing:"+f.ids["молоко"])
	if milk == nil || milk.Qty == nil || *milk.Qty != 500 || len(milk.Manual) != 0 {
		t.Errorf("after delete = %+v, want 500 without manual", milk)
	}
}

func TestShoppingOverrideEditHideRestore(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	rid := f.recipe(t, "Каша", 1, []any{"молоко", 500.0, "ml", 500.0})
	f.plan(t, "2026-12-14", "breakfast", rid, 1, "cook", "planned")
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

	// The edit survives a plan change (another dish with the same product).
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
	if milk == nil || milk.Hidden || milk.Qty == nil || *milk.Qty != 700 {
		t.Errorf("restored = %+v, want 700 visible", milk)
	}
}

func TestShoppingUnrecognisedPantrySubtractsNothing(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	rid := f.recipe(t, "Каша", 1, []any{"молоко", 500.0, "ml", 500.0})
	f.plan(t, "2026-12-14", "breakfast", rid, 1, "cook", "planned")
	f.exec(t, `INSERT INTO food_pantry_items (workspace_id, name, qty, unit, level) VALUES
		((SELECT id FROM workspaces WHERE id::text = $1), 'что-то неведомое', 500, 'ml', 'have')`, f.space)
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	milk := shoppingQty(t, list.Lines, "ing:"+f.ids["молоко"])
	if milk == nil || milk.Qty == nil || *milk.Qty != 500 {
		t.Errorf("milk = %+v, want 500 untouched", milk)
	}
}

func TestShoppingPurchasesAndAisleOrder(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	r1 := f.recipe(t, "Суп", 1, []any{"морковь", 100.0, "g", 100.0})
	r2 := f.recipe(t, "Каша", 1, []any{"молоко", 100.0, "ml", 100.0})
	f.plan(t, "2026-12-14", "dinner", r1, 1, "cook", "planned")
	f.plan(t, "2026-12-14", "breakfast", r2, 1, "cook", "planned")
	// Purchase rows of this week do not subtract the pantry, but mark bought.
	f.purchase(t, "ing:"+f.ids["молоко"], f64(100), "ml")
	f.exec(t, `INSERT INTO food_pantry_items (workspace_id, ingredient_id, name, qty, unit, level, purchase_id) VALUES
		((SELECT id FROM workspaces WHERE id::text = $1), $2::uuid, 'молоко', 100, 'ml', 'have',
		(SELECT id FROM food_purchases WHERE workspace_id = (SELECT id FROM workspaces WHERE id::text = $1) AND week = '2026-12-14' AND product_key = $3))`,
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
