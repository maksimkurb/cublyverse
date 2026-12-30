package food_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// boughtFixture is the shopping fixture: recipes give морковь 300 г + 2 шт
// (75 г каждая) and молоко 500 мл, so a mark stores 450 г and 500 мл.
func boughtMarkedCarrot(t *testing.T, f *shoppingFixture) food.ShoppingPurchase {
	t.Helper()
	f.exec(t, `UPDATE food_ingredients SET default_shelf_days = 5 WHERE id::text = $1`, f.ids["морковь"])
	rid := f.recipe(t, "Суп", 2, []any{"морковь", 300.0, "g", 300.0}, []any{"морковь", 2.0, "pcs", nil})
	f.plan(t, "2026-12-14", "dinner", rid, 2, "cook", "planned")
	if _, err := f.svc.AddShoppingRecipes(context.Background(), f.user, f.space, "2026-12-14"); err != nil {
		t.Fatal(err)
	}
	p, err := f.svc.SetShoppingBought(context.Background(), f.user, f.space, "ing:"+f.ids["морковь"], "2026-12-14", true, "op1")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func boughtPantryRow(t *testing.T, f *shoppingFixture, purchaseID pgtype.UUID) db.FoodPantryItem {
	t.Helper()
	ws, err := workspace.ParseID(f.space)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := f.st.Queries().ListFoodPantryByPurchase(context.Background(), db.ListFoodPantryByPurchaseParams{
		WorkspaceID: ws, PurchaseID: purchaseID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("pantry rows by purchase = %d, want 1", len(rows))
	}
	return rows[0]
}

func boughtPurchaseID(t *testing.T, f *shoppingFixture, key string) pgtype.UUID {
	t.Helper()
	ws, err := workspace.ParseID(f.space)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.st.Queries().GetFoodPurchase(context.Background(), db.GetFoodPurchaseParams{
		WorkspaceID: ws, ProductKey: key,
	})
	if err != nil {
		t.Fatal(err)
	}
	return p.ID
}

func TestShoppingBoughtMarksPantry(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	p := boughtMarkedCarrot(t, f)
	if !p.Bought || p.Qty == nil || *p.Qty != 450 || p.Unit != "g" {
		t.Fatalf("purchase = %+v, want bought 450 g", p)
	}

	row := boughtPantryRow(t, f, boughtPurchaseID(t, f, "ing:"+f.ids["морковь"]))
	if row.Name != "морковь" || row.Level != "have" {
		t.Errorf("row = %+v, want морковь have", row)
	}
	if row.Qty == nil || *row.Qty != 450 || row.Unit == nil || *row.Unit != "g" {
		t.Errorf("qty = %v %v, want 450 g", row.Qty, row.Unit)
	}
	if row.Location != "fridge" {
		t.Errorf("location = %q, want fridge for produce", row.Location)
	}
	if !row.ExpiresOn.Valid || row.ExpiresOn.Time.Format("2006-01-02") != "2026-12-19" {
		t.Errorf("expires = %v, want 2026-12-19 (today + shelf days)", row.ExpiresOn)
	}
	if !row.IngredientID.Valid {
		t.Errorf("ingredient is not linked")
	}

	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	l := shoppingQty(t, list.Lines, "ing:"+f.ids["морковь"])
	if l == nil || !l.Bought || l.BoughtQty == nil || *l.BoughtQty != 450 {
		t.Fatalf("line = %+v, want bought 450", l)
	}
	if f.notifier.count() == 0 {
		t.Errorf("notifier was not called")
	}
}

func TestShoppingBoughtPlaceByAisle(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	f.exec(t, `INSERT INTO food_aisles (code, name, sort) VALUES ('frozen', 'Заморозка', 3), ('meat_fish', 'Мясо и рыба', 4), ('bread', 'Хлеб', 6)
		ON CONFLICT (code) DO UPDATE SET name = excluded.name, sort = excluded.sort`)
	cases := []struct {
		ingredient string
		aisle      string
		want       string
	}{
		{"рыба", "meat_fish", "fridge"},
		{"ягоды", "frozen", "freezer"},
		{"батон", "bread", "pantry"},
		{"крупа", "grocery", "pantry"},
	}
	for i, tc := range cases {
		var id string
		if err := f.st.Pool().QueryRow(ctx,
			`INSERT INTO food_ingredients (name, aisle) VALUES ($1, $2) RETURNING id::text`,
			tc.ingredient, tc.aisle).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.CreateShoppingManualLines(ctx, f.user, f.space, []food.ShoppingManualInput{{
			Week: "2026-12-14", IngredientID: id, Name: tc.ingredient, Qty: f64(float64(i + 1)), Unit: "g",
		}}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.SetShoppingBought(ctx, f.user, f.space, "ing:"+id, "2026-12-14", true, fmt.Sprintf("op-place-%d", i)); err != nil {
			t.Fatal(err)
		}
		items, err := f.svc.ListPantry(ctx, f.user, f.space)
		if err != nil {
			t.Fatal(err)
		}
		var got *food.PantryItem
		for j := range items {
			if items[j].Name == tc.ingredient {
				got = &items[j]
			}
		}
		if got == nil {
			t.Fatalf("%s: no pantry row", tc.ingredient)
		}
		if string(got.Location) != tc.want {
			t.Errorf("%s (%s): location = %q, want %q", tc.ingredient, tc.aisle, got.Location, tc.want)
		}
	}

	// No shelf life means no date; an unrecognised line goes to the pantry.
	f.exec(t, `UPDATE food_ingredients SET default_shelf_days = NULL WHERE name = 'крупа'`)
	if _, err := f.svc.SetShoppingBought(ctx, f.user, f.space, "name:что-то неведомое", "2026-12-14", true, "op-name"); err != nil {
		t.Fatal(err)
	}
	items, err := f.svc.ListPantry(ctx, f.user, f.space)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		switch it.Name {
		case "крупа":
			if it.ExpiresOn.Valid {
				t.Errorf("крупа expires = %v, want none", it.ExpiresOn)
			}
		case "что-то неведомое":
			if string(it.Location) != "pantry" || it.IngredientID.Valid {
				t.Errorf("unrecognised row = %+v, want pantry without ingredient", it)
			}
		}
	}
}

func TestShoppingBoughtConcurrentDoubleMark(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	rid := f.recipe(t, "Суп", 1, []any{"морковь", 100.0, "g", 100.0})
	f.plan(t, "2026-12-14", "dinner", rid, 1, "cook", "planned")

	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, errs[i] = f.svc.SetShoppingBought(ctx, f.user, f.space,
				"ing:"+f.ids["морковь"], "2026-12-14", true, "op-conc")
		}(i)
	}
	close(start)
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("concurrent mark: %v", err)
		}
	}
	// The same op_id replays; quantities stay, rows stay single.
	if _, err := f.svc.SetShoppingBought(ctx, f.user, f.space,
		"ing:"+f.ids["морковь"], "2026-12-14", true, "op-conc"); err != nil {
		t.Fatal(err)
	}
	ws, _ := workspace.ParseID(f.space)
	n := 0
	if err := f.st.Pool().QueryRow(ctx,
		`SELECT count(*) FROM food_pantry_items WHERE workspace_id = $1`, ws).Scan(&n); err != nil || n != 1 {
		t.Fatalf("pantry rows = %d, %v, want 1", n, err)
	}
	if err := f.st.Pool().QueryRow(ctx,
		`SELECT count(*) FROM food_purchases WHERE workspace_id = $1`, ws).Scan(&n); err != nil || n != 1 {
		t.Fatalf("purchases = %d, %v, want 1", n, err)
	}
}

func TestShoppingUnboughtRemovesUntouched(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	boughtMarkedCarrot(t, f)
	key := "ing:" + f.ids["морковь"]
	if _, err := f.svc.SetShoppingBought(ctx, f.user, f.space, key, "2026-12-14", false, "op2"); err != nil {
		t.Fatal(err)
	}
	ws, _ := workspace.ParseID(f.space)
	for table, want := range map[string]int{"food_purchases": 0, "food_pantry_items": 0} {
		n := -1
		if err := f.st.Pool().QueryRow(ctx,
			`SELECT count(*) FROM `+table+` WHERE workspace_id = $1`, ws).Scan(&n); err != nil || n != want {
			t.Fatalf("%s = %d, %v, want %d", table, n, err, want)
		}
	}
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	if l := shoppingQty(t, list.Lines, key); l == nil || l.Bought {
		t.Fatalf("line = %+v, want not bought", l)
	}
}

func TestShoppingUnboughtKeepsEdited(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	boughtMarkedCarrot(t, f)
	key := "ing:" + f.ids["морковь"]
	pid := boughtPurchaseID(t, f, key)
	row := boughtPantryRow(t, f, pid)

	if _, err := f.svc.AdjustPantry(ctx, f.user, f.space, workspace.FormatID(row.ID), "op-edit", 50); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetShoppingBought(ctx, f.user, f.space, key, "2026-12-14", false, "op2"); err != nil {
		t.Fatal(err)
	}
	items, err := f.svc.ListPantry(ctx, f.user, f.space)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("pantry = %+v, want the edited row kept", items)
	}
	if items[0].Qty == nil || *items[0].Qty != 500 {
		t.Errorf("qty = %v, want edited 500", items[0].Qty)
	}
	if items[0].PurchaseID.Valid {
		t.Errorf("purchase link was not cleared")
	}
	ws, _ := workspace.ParseID(f.space)
	n := -1
	if err := f.st.Pool().QueryRow(ctx,
		`SELECT count(*) FROM food_purchases WHERE workspace_id = $1`, ws).Scan(&n); err != nil || n != 0 {
		t.Fatalf("purchases = %d, %v, want 0", n, err)
	}
}

func TestShoppingBoughtOpID(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	rid := f.recipe(t, "Суп", 1, []any{"морковь", 100.0, "g", 100.0})
	f.plan(t, "2026-12-14", "dinner", rid, 1, "cook", "planned")
	if _, err := f.svc.AddShoppingRecipes(ctx, f.user, f.space, "2026-12-14"); err != nil {
		t.Fatal(err)
	}
	key := "ing:" + f.ids["морковь"]

	if _, err := f.svc.SetShoppingBought(ctx, f.user, f.space, key, "2026-12-14", true, "op1"); err != nil {
		t.Fatal(err)
	}
	before := f.notifier.count()
	if _, err := f.svc.SetShoppingBought(ctx, f.user, f.space, key, "2026-12-14", true, "op1"); err != nil {
		t.Fatalf("replay: %v", err)
	}
	if got := f.notifier.count(); got != before {
		t.Errorf("replay notified %d times, want no new notification", got-before)
	}

	created, err := f.svc.CreateShoppingManualLines(ctx, f.user, f.space, []food.ShoppingManualInput{{
		Week: "2026-12-14", Name: "хлеб",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.AdjustShoppingManualLine(ctx, f.user, f.space, created[0].ID, "op1", 1); err == nil {
		t.Errorf("same op_id with another operation succeeded, want 409")
	} else {
		var conflict *food.ConflictError
		if !errors.As(err, &conflict) || conflict.Code != food.CodeOpConflict {
			t.Errorf("error = %v, want op_conflict", err)
		}
	}
}

func TestShoppingBoughtGuards(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	if _, err := f.svc.SetShoppingBought(ctx, f.user, f.space, "??", "2026-12-14", true, "op1"); err == nil {
		t.Errorf("bad key succeeded")
	}
	if _, err := f.svc.SetShoppingBought(ctx, f.user, f.space, "name:хлеб", "2026-12-15", true, "op1"); err == nil {
		t.Errorf("non-Monday succeeded")
	}
	if _, err := f.svc.SetShoppingBought(ctx, f.user, f.space, "name:хлеб", "2026-12-14", true, ""); err == nil {
		t.Errorf("empty op_id succeeded")
	}
	if _, err := f.svc.ExportShoppingList(ctx, f.user, f.space, "2026-12-15"); err == nil {
		t.Errorf("export non-Monday succeeded")
	}
	other := f.env.user(t, "stranger")
	if _, err := f.svc.SetShoppingBought(ctx, other, f.space, "name:хлеб", "2026-12-14", true, "op1"); err == nil {
		t.Errorf("foreign bought succeeded")
	}
	if _, err := f.svc.ExportShoppingList(ctx, other, f.space, "2026-12-14"); err == nil {
		t.Errorf("foreign export succeeded")
	}
}

func TestShoppingExportGolden(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	r1 := f.recipe(t, "Суп", 1, []any{"морковь", 300.0, "g", 300.0}, []any{"морковь", 2.0, "pcs", nil})
	r2 := f.recipe(t, "Каша", 1, []any{"молоко", 500.0, "ml", 500.0}, []any{"приправа", nil, nil, nil})
	r3 := f.recipe(t, "Омлет", 1, []any{"молоко", 200.0, "ml", 200.0}, []any{"укроп", 10.0, "g", 10.0})
	f.plan(t, "2026-12-14", "dinner", r1, 1, "cook", "planned")
	f.plan(t, "2026-12-14", "breakfast", r2, 1, "cook", "planned")
	f.plan(t, "2026-12-15", "breakfast", r3, 1, "cook", "planned")
	if _, err := f.svc.AddShoppingRecipes(ctx, f.user, f.space, "2026-12-14"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CreateShoppingManualLines(ctx, f.user, f.space, []food.ShoppingManualInput{
		{Week: "2026-12-14", Name: "хлеб", Qty: f64(1)},
		{Week: "2026-12-14", Name: "перец"},
	}); err != nil {
		t.Fatal(err)
	}
	// Bought and hidden rows never reach the text.
	if _, err := f.svc.SetShoppingBought(ctx, f.user, f.space, "ing:"+f.ids["морковь"], "2026-12-14", true, "op1"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetShoppingOverride(ctx, f.user, f.space, "name:укроп", "2026-12-14", nil, nil, true); err != nil {
		t.Fatal(err)
	}
	text, err := f.svc.ExportShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	want := "Купить\n" +
		"Молочка\n" +
		"— молоко 700 г\n" +
		"Прочее\n" +
		"— перец\n" +
		"— приправа\n" +
		"— хлеб 1"
	if text != want {
		t.Fatalf("export = %q, want %q", text, want)
	}
}

func TestShoppingAddAfterBoughtStartsOver(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	boughtMarkedCarrot(t, f)
	key := "ing:" + f.ids["морковь"]
	qty := 100.0
	if _, err := f.svc.CreateShoppingManualLines(ctx, f.user, f.space, []food.ShoppingManualInput{
		{Name: "морковь", Qty: &qty, Unit: "g"},
	}); err != nil {
		t.Fatal(err)
	}
	list, err := f.svc.ShoppingList(ctx, f.user, f.space, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	l := shoppingQty(t, list.Lines, key)
	if l == nil || l.Bought || l.Qty == nil || *l.Qty != 100 || len(l.Manual) != 1 {
		t.Fatalf("line = %+v, want 100 g to buy", l)
	}
}
