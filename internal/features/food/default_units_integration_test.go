package food_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// newUnitsFixture is the shopping fixture with products that carry the default
// units and weights of the seed.
func newUnitsFixture(t *testing.T) *shoppingFixture {
	t.Helper()
	f := newShoppingFixture(t)
	f.exec(t, `UPDATE food_ingredients SET suggest_qty = 1, suggest_unit = 'l' WHERE name = 'молоко'`)
	for _, p := range []struct {
		name, aisle string
		piece, ml   float64
		qty         float64
		unit        string
	}{
		{"картофель", "produce", 100, 0, 1, "kg"},
		{"яйцо куриное", "dairy", 55, 0, 10, "pcs"},
		{"масло сливочное", "dairy", 0, 0.91, 200, "g"},
		{"фарш мясной", "meat_fish", 0, 0, 1, "kg"},
	} {
		f.ingredient(t, p.name, p.aisle, false, p.piece, p.ml)
		f.exec(t, `UPDATE food_ingredients SET suggest_qty = $2, suggest_unit = $3 WHERE name = $1`, p.name, p.qty, p.unit)
	}
	return f
}

func (f *shoppingFixture) add(t *testing.T, name string, qty *float64, unit string) food.ShoppingManualLine {
	t.Helper()
	lines, err := f.svc.CreateShoppingManualLines(context.Background(), f.user, f.space,
		[]food.ShoppingManualInput{{Name: name, Qty: qty, Unit: unit}})
	if err != nil {
		t.Fatalf("add %s: %v", name, err)
	}
	return lines[0]
}

func (f *shoppingFixture) lines(t *testing.T, name string) []food.ShoppingLine {
	t.Helper()
	list, err := f.svc.ShoppingList(context.Background(), f.user, f.space, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var out []food.ShoppingLine
	for _, l := range list.Lines {
		if l.ProductKey == "ing:"+f.ids[name] {
			out = append(out, l)
		}
	}
	return out
}

// defaultOf is the quick amount and unit the add forms get for a product.
func (f *shoppingFixture) defaultOf(t *testing.T, space, name string) (qty float64, unit string) {
	t.Helper()
	refs, err := f.svc.SearchIngredients(context.Background(), f.user, space, name, 1)
	if err != nil || len(refs) != 1 || refs[0].Name != name {
		t.Fatalf("search %s: %+v, %v", name, refs, err)
	}
	if refs[0].DefaultQty != nil {
		qty = *refs[0].DefaultQty
	}
	if refs[0].DefaultUnit != nil {
		unit = *refs[0].DefaultUnit
	}
	return qty, unit
}

func TestShoppingBareNumberTakesProductUnit(t *testing.T) {
	f := newUnitsFixture(t)
	tests := []struct {
		name, typed string
		qty         *float64
		unit, want  string
	}{
		{"milk in litres", "молоко", f64(2), "", "l"},
		{"potatoes in kilograms", "картофель", f64(3), "", "kg"},
		{"eggs in pieces", "яйцо куриное", f64(10), "", "pcs"},
		{"butter in grams", "масло сливочное", f64(200), "", "g"},
		{"a big number of a kg product", "фарш мясной", f64(500), "", "g"},
		{"an explicit unit wins", "картофель", f64(500), "kg", "kg"},
		{"no quantity, no unit", "молоко", nil, "", ""},
		{"free text stays a bare count", "батарейки", f64(2), "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := f.add(t, tt.typed, tt.qty, tt.unit); got.Unit != tt.want {
				t.Errorf("unit of %s = %q, want %q", tt.typed, got.Unit, tt.want)
			}
		})
	}
}

// One product is one row whatever units its lines are written in, and eggs,
// which the dictionary counts in pieces, stay in pieces.
func TestShoppingUnitChangeKeepsOneLine(t *testing.T) {
	f := newUnitsFixture(t)
	f.add(t, "яйцо куриное", f64(10), "")
	got := f.lines(t, "яйцо куриное")
	if len(got) != 1 || got[0].Qty == nil || *got[0].Qty != 10 || got[0].Unit != "" || got[0].DefaultUnit != "pcs" {
		t.Fatalf("eggs = %+v, want one row of 10 pieces", got)
	}
	f.add(t, "яйцо куриное", f64(110), "g")
	got = f.lines(t, "яйцо куриное")
	if len(got) != 1 || got[0].Qty == nil || *got[0].Qty != 660 || got[0].Unit != "g" || len(got[0].More) != 0 {
		t.Fatalf("eggs with grams = %+v, want one row of 660 g", got)
	}

	// Pieces of a weighed product still sum by weight.
	f.add(t, "картофель", f64(3), "pcs")
	got = f.lines(t, "картофель")
	if len(got) != 1 || got[0].Qty == nil || *got[0].Qty != 300 || got[0].Unit != "g" {
		t.Fatalf("potatoes = %+v, want one row of 300 g", got)
	}

	f.add(t, "молоко", f64(1), "l")
	f.add(t, "молоко", f64(1), "kg")
	f.add(t, "молоко", f64(2), "pcs")
	got = f.lines(t, "молоко")
	// 1 l and 1 kg merge through the density; pieces of milk have no weight and
	// stay beside them in the same row.
	if len(got) != 1 || got[0].Qty == nil || *got[0].Qty != 2000 || got[0].Unit != "g" || len(got[0].More) != 1 {
		t.Fatalf("milk = %+v, want one row: 2000 g + 2", got)
	}
}

func TestHouseholdUnitWins(t *testing.T) {
	f := newUnitsFixture(t)
	ctx := context.Background()
	other, err := f.workspaces.Create(ctx, f.user, workspace.AppFood, "Дача")
	if err != nil {
		t.Fatal(err)
	}

	if qty, unit := f.defaultOf(t, f.space, "молоко"); qty != 1 || unit != "l" {
		t.Fatalf("milk before any habit = %v %s, want 1 l", qty, unit)
	}
	f.add(t, "молоко", f64(900), "ml")
	if qty, unit := f.defaultOf(t, f.space, "молоко"); qty != 1000 || unit != "ml" {
		t.Errorf("milk = %v %s, want 1000 ml", qty, unit)
	}
	f.add(t, "молоко", f64(2), "pcs")
	if qty, unit := f.defaultOf(t, f.space, "молоко"); qty != 0 || unit != "pcs" {
		t.Errorf("milk = %v %s, want pcs without an amount", qty, unit)
	}
	if got := f.add(t, "молоко", f64(3), ""); got.Unit != "pcs" {
		t.Errorf("a bare number = %q, want the household's pcs", got.Unit)
	}
	if _, unit := f.defaultOf(t, other.ID, "молоко"); unit != "l" {
		t.Errorf("another space got the habit: %s", unit)
	}

	// Grams typed for a kilogram product do not turn «фарш 2» into two grams.
	f.add(t, "фарш мясной", f64(500), "")
	if _, unit := f.defaultOf(t, f.space, "фарш мясной"); unit != "g" {
		t.Errorf("mince = %s, want the household's g", unit)
	}
	if got := f.add(t, "фарш мясной", f64(2), ""); got.Unit != "kg" {
		t.Errorf("«фарш 2» = %q, want kg", got.Unit)
	}
}

func TestHouseholdUnitFromPantry(t *testing.T) {
	f := newUnitsFixture(t)
	ctx := context.Background()
	ing := f.ids["картофель"]
	// A receipt is not the household's choice.
	if _, err := f.svc.AddPantryItem(ctx, f.user, f.space, food.PantryInput{IngredientID: ing, Qty: f64(4), Unit: "pcs", AutoUnit: true}); err != nil {
		t.Fatal(err)
	}
	if _, unit := f.defaultOf(t, f.space, "картофель"); unit != "kg" {
		t.Errorf("after a receipt = %s, want kg", unit)
	}
	item, err := f.svc.AddPantryItem(ctx, f.user, f.space, food.PantryInput{IngredientID: ing, Qty: f64(5), Unit: "pcs", Location: "fridge"})
	if err != nil {
		t.Fatal(err)
	}
	if item.DefaultUnit == nil || *item.DefaultUnit != "pcs" {
		t.Errorf("row default unit = %v, want pcs", item.DefaultUnit)
	}
	// A new quantity alone is not a new choice; a new unit is.
	unit := "g"
	if _, err := f.svc.UpdatePantryItem(ctx, f.user, f.space, workspace.FormatID(item.ID), food.PantryUpdate{Unit: &unit, Qty: f64(800)}); err != nil {
		t.Fatal(err)
	}
	if _, got := f.defaultOf(t, f.space, "картофель"); got != "g" {
		t.Errorf("after the unit edit = %s, want g", got)
	}
}

// Grams the server computed for a recipe never become a habit, not even after
// the row was bought and put into "Дома".
func TestRecipeGramsAreNoHabit(t *testing.T) {
	f := newUnitsFixture(t)
	ctx := context.Background()
	rid := f.recipe(t, "Пюре", 2, []any{"картофель", 600.0, "g", 600.0}, []any{"молоко", 200.0, "ml", 206.0})
	f.plan(t, "2026-12-14", "dinner", rid, 2, "cook", "planned")
	if _, err := f.svc.AddShoppingRecipes(ctx, f.user, f.space, "2026-12-14"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"картофель", "молоко"} {
		if _, err := f.svc.SetShoppingBought(ctx, f.user, f.space, "ing:"+f.ids[name], "", true, uuid.NewString()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.svc.ClearShoppingList(ctx, f.user, f.space, ""); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"картофель": "kg", "молоко": "l"} {
		if _, unit := f.defaultOf(t, f.space, name); unit != want {
			t.Errorf("%s = %s, want %s", name, unit, want)
		}
	}
}

// A unit typed on the list survives buying and clearing through "Дома".
func TestTypedPurchaseKeepsTheHabit(t *testing.T) {
	f := newUnitsFixture(t)
	ctx := context.Background()
	f.add(t, "молоко", f64(500), "ml")
	if _, err := f.svc.SetShoppingBought(ctx, f.user, f.space, "ing:"+f.ids["молоко"], "", true, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.ClearShoppingList(ctx, f.user, f.space, ""); err != nil {
		t.Fatal(err)
	}
	if _, unit := f.defaultOf(t, f.space, "молоко"); unit != "ml" {
		t.Errorf("milk = %s, want ml", unit)
	}
}

func TestProposalBareNumber(t *testing.T) {
	f := newUnitsFixture(t)
	ctx := context.Background()
	week := "2026-12-14"
	p, err := f.svc.CreateProposal(ctx, f.user, f.space, food.ProposalInput{Source: "voice", Ops: []food.ProposalOp{
		{Op: food.OpShopAdd, Week: &week, Name: pStr("молоко"), Qty: f64(2)},
		{Op: food.OpPantryUpsert, Name: pStr("фарш мясной 500")},
		{Op: food.OpShopSetQty, Week: &week, ProductKey: pStr("ing:" + f.ids["яйцо куриное"]), Name: pStr("яйца"), Qty: f64(6)},
		{Op: food.OpShopAdd, Week: &week, Name: pStr("молоко")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"l", "g", "pcs", ""}
	for i, op := range p.Ops {
		got := ""
		if op.Unit != nil {
			got = *op.Unit
		}
		if got != want[i] {
			t.Errorf("op %d unit = %q, want %q", i, got, want[i])
		}
	}
}
