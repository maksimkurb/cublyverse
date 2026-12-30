package food_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/maksimkurb/cublyverse/internal/features/food"
)

// newGarlicFixture adds garlic, sold by the head, and sour cream, sold by the
// gram.
func newGarlicFixture(t *testing.T) *shoppingFixture {
	t.Helper()
	f := newUnitsFixture(t)
	f.ingredient(t, "чеснок", "produce", false, 5, 0)
	f.exec(t, `UPDATE food_ingredients SET suggest_qty = 1, suggest_unit = 'pcs', unit_grams = '{"shop": 50}' WHERE name = 'чеснок'`)
	f.ingredient(t, "сметана", "dairy", false, 0, 1.02)
	f.exec(t, `UPDATE food_ingredients SET suggest_qty = 300, suggest_unit = 'g' WHERE name = 'сметана'`)
	return f
}

func (f *shoppingFixture) fromRecipe(t *testing.T, name string, qty float64, unit string) {
	t.Helper()
	if _, err := f.svc.CreateShoppingManualLines(context.Background(), f.user, f.space,
		[]food.ShoppingManualInput{{Name: name, Qty: &qty, Unit: unit, Origin: "recipe"}}); err != nil {
		t.Fatalf("add %s from a recipe: %v", name, err)
	}
}

func (f *shoppingFixture) onlyLine(t *testing.T, name string) food.ShoppingLine {
	t.Helper()
	got := f.lines(t, name)
	if len(got) != 1 || got[0].Qty == nil || len(got[0].More) != 0 {
		t.Fatalf("%s = %+v, want one row with one amount", name, got)
	}
	return got[0]
}

func TestGarlicAtHomeCoversCloves(t *testing.T) {
	f := newGarlicFixture(t)
	ctx := context.Background()
	rid := f.recipe(t, "Соус", 2, []any{"чеснок", 3.0, "clove", 15.0})
	if _, err := f.svc.AddPantryItem(ctx, f.user, f.space, food.PantryInput{IngredientID: f.ids["чеснок"], Qty: f64(1)}); err != nil {
		t.Fatal(err)
	}
	have, err := f.svc.HaveAtHome(ctx, f.user, f.space, []food.HaveRequest{{RecipeID: rid}})
	if err != nil {
		t.Fatal(err)
	}
	if got := have[rid]; got.Have != 1 || got.Total != 1 {
		t.Errorf("have = %+v, want the cloves at home", got)
	}

	f.plan(t, "2026-12-14", "dinner", rid, 2, "cook", "planned")
	_, writeoff, err := f.svc.WriteoffPreview(ctx, f.user, f.space, "2026-12-14", "dinner")
	if err != nil {
		t.Fatal(err)
	}
	if len(writeoff) != 1 || writeoff[0].NeedQty == nil || *writeoff[0].NeedQty != 0.3 {
		t.Errorf("write-off = %+v, want 0.3 of a head", writeoff)
	}
}

func TestOneHeadOnTheListCoversCloves(t *testing.T) {
	f := newGarlicFixture(t)
	// «3 шт» of garlic in a recipe is three cloves.
	f.fromRecipe(t, "чеснок", 3, "")
	if got := f.onlyLine(t, "чеснок"); *got.Qty != 1 || got.Unit != "" {
		t.Errorf("cloves = %v %q, want 1 head", *got.Qty, got.Unit)
	}
	f.add(t, "чеснок", f64(1), "")
	if got := f.onlyLine(t, "чеснок"); *got.Qty != 1 || got.Unit != "" {
		t.Errorf("a head and cloves = %v %q, want 1 head", *got.Qty, got.Unit)
	}
}

func TestPlanButtonAsksForHeads(t *testing.T) {
	f := newGarlicFixture(t)
	ctx := context.Background()
	rid := f.recipe(t, "Соус", 2, []any{"чеснок", 3.0, "clove", 15.0})
	f.plan(t, "2026-12-14", "dinner", rid, 2, "cook", "planned")
	if _, err := f.svc.AddShoppingRecipes(ctx, f.user, f.space, "2026-12-14"); err != nil {
		t.Fatal(err)
	}
	if got := f.onlyLine(t, "чеснок"); *got.Qty != 1 || got.Unit != "" {
		t.Errorf("list = %v %q, want 1 head", *got.Qty, got.Unit)
	}
	if _, err := f.svc.SetShoppingBought(ctx, f.user, f.space, "ing:"+f.ids["чеснок"], "", true, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	items, err := f.svc.ListPantry(ctx, f.user, f.space)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Qty == nil || *items[0].Qty != 1 {
		t.Errorf("pantry = %+v, want 1 head", items)
	}
}

// «Дома» reads a number without a unit the way «Купить» does.
func TestPantryBareNumber(t *testing.T) {
	f := newGarlicFixture(t)
	ctx := context.Background()
	for _, tt := range []struct {
		name string
		qty  float64
		want string
	}{
		{"сметана", 2, "pcs"},
		{"масло сливочное", 200, "g"},
		{"картофель", 3, "kg"},
	} {
		item, err := f.svc.AddPantryItem(ctx, f.user, f.space, food.PantryInput{IngredientID: f.ids[tt.name], Qty: &tt.qty})
		if err != nil {
			t.Fatal(err)
		}
		if item.Unit == nil || *item.Unit != tt.want {
			t.Errorf("%s %g: unit = %v, want %s", tt.name, tt.qty, item.Unit, tt.want)
		}
	}
	res, err := f.svc.SyncPantry(ctx, f.user, f.space, food.PantrySyncInput{Mode: food.PantrySyncMerge,
		Items: []food.PantrySyncItem{{Name: "молоко", Qty: f64(2)}, {Name: "фарш мясной", Qty: f64(500)}, {Name: "яйцо куриное", Qty: f64(6)}}})
	if err != nil || res.AddedCount != 3 {
		t.Fatalf("sync = %+v, %v", res, err)
	}
	items, err := f.svc.ListPantry(ctx, f.user, f.space)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"молоко": "l", "фарш мясной": "g", "яйцо куриное": "pcs"}
	for _, it := range items {
		if unit, ok := want[it.Name]; ok && (it.Unit == nil || *it.Unit != unit) {
			t.Errorf("%s: unit = %v, want %s", it.Name, it.Unit, unit)
		}
	}
}
