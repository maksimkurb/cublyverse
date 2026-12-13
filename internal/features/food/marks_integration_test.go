package food_test

import (
	"context"
	"errors"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// marksFixture is a food space with weighed ingredients, one recipe with
// measured lines and a pantry to write off from.
type marksFixture struct {
	*env
	svc     *food.Service
	notify  *recorder
	owner   string
	strange string
	space   string
	ings    map[string]string
	recipe  string
	milky   string
}

func newMarksFixture(t *testing.T) *marksFixture {
	t.Helper()
	e := newEnv(t)
	e.seedReference(t)
	e.exec(t, `INSERT INTO food_aisles (code, name, sort) VALUES ('grocery', 'Бакалея', 4), ('meat_fish', 'Мясо', 5)`)
	rec := &recorder{}
	f := &marksFixture{env: e, notify: rec, ings: map[string]string{}}
	f.svc = food.New(e.st, e.workspaces, food.WithNotifier(rec))
	f.ingredient(t, "морковь", "produce", false, nil, nil, nil)
	f.ingredient(t, "молоко", "dairy", false, nil, fptr(1.03), nil)
	f.ingredient(t, "соль", "grocery", true, nil, nil, nil)
	ctx := context.Background()
	// Soup for four: 450 g of carrots, 200 ml of milk and salt to taste.
	var id string
	if err := e.st.Pool().QueryRow(ctx,
		`INSERT INTO food_recipes (source, source_id, title, servings, allergens, all_matched)
		 VALUES ('manual', 'soup', 'Морковный суп', 4, '{}', true) RETURNING id::text`).Scan(&id); err != nil {
		t.Fatalf("insert recipe: %v", err)
	}
	f.recipe = id
	f.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw, qty, unit, grams)
		VALUES ($1::uuid, 0, $2::uuid, 'морковь', 450, 'g', 450)`, id, f.ings["морковь"])
	f.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw, qty, unit, grams)
		VALUES ($1::uuid, 1, $2::uuid, 'молоко', 200, 'ml', 206)`, id, f.ings["молоко"])
	f.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw, optional)
		VALUES ($1::uuid, 2, $2::uuid, 'соль по вкусу', true)`, id, f.ings["соль"])
	// Milky porridge for the unsafe tests: 500 ml of milk, matched.
	var milky string
	if err := e.st.Pool().QueryRow(ctx,
		`INSERT INTO food_recipes (source, source_id, title, servings, allergens, all_matched)
		 VALUES ('manual', 'milky', 'Молочная каша', 2, '{milk}', true) RETURNING id::text`).Scan(&milky); err != nil {
		t.Fatalf("insert milky recipe: %v", err)
	}
	f.milky = milky
	f.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw, qty, unit, grams)
		VALUES ($1::uuid, 0, $2::uuid, 'молоко', 500, 'ml', 515)`, milky, f.ings["молоко"])
	f.owner = e.user(t, "owner-"+uniq(t))
	space, err := e.workspaces.Create(ctx, f.owner, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	f.space = space.ID
	f.strange = e.user(t, "stranger-"+uniq(t))
	return f
}

func fptr(v float64) *float64 { return &v }

func (f *marksFixture) ingredient(t *testing.T, name, aisle string, staple bool, piece, ml *float64, allergens []string) {
	t.Helper()
	if allergens == nil {
		allergens = []string{}
	}
	var id string
	if err := f.st.Pool().QueryRow(context.Background(),
		`INSERT INTO food_ingredients (name, aisle, staple, allergens, piece_grams, ml_grams) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id::text`,
		name, aisle, staple, allergens, piece, ml).Scan(&id); err != nil {
		t.Fatalf("insert ingredient %s: %v", name, err)
	}
	f.ings[name] = id
}

func (f *marksFixture) pantry(t *testing.T, space, name, ing string, qty *float64, unit, level string) string {
	t.Helper()
	var ingArg any
	if ing != "" {
		ingArg = f.ings[ing]
	}
	var id string
	if err := f.st.Pool().QueryRow(context.Background(),
		`INSERT INTO food_pantry_items (workspace_id, ingredient_id, name, qty, unit, level, location)
		 VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, 'pantry') RETURNING id::text`,
		space, ingArg, name, qty, unit, level).Scan(&id); err != nil {
		t.Fatalf("insert pantry %s: %v", name, err)
	}
	return id
}

func (f *marksFixture) pantryQty(t *testing.T, id string) (float64, string) {
	t.Helper()
	var qty *float64
	var level string
	if err := f.st.Pool().QueryRow(context.Background(),
		`SELECT qty, level FROM food_pantry_items WHERE id = $1::uuid`, id).Scan(&qty, &level); err != nil {
		t.Fatalf("read pantry %s: %v", id, err)
	}
	if qty == nil {
		return 0, level
	}
	return *qty, level
}

func (f *marksFixture) put(t *testing.T, day, slot string, servings int, leftoverDays *int) food.PlanEntry {
	t.Helper()
	e, err := f.svc.SetPlanSlot(context.Background(), f.owner, f.space, day, slot, f.recipe, &servings, nil, false, leftoverDays)
	if err != nil {
		t.Fatalf("put %s %s: %v", day, slot, err)
	}
	return e
}

func TestWriteoffPreview(t *testing.T) {
	f := newMarksFixture(t)
	ctx := context.Background()
	carrotFridge := f.pantry(t, f.space, "Морковь", "морковь", fptr(1000), "g", "have")
	carrotFreezer := f.pantry(t, f.space, "Морковь", "морковь", fptr(500), "g", "have")
	milk := f.pantry(t, f.space, "Молоко", "молоко", fptr(1), "l", "have")
	f.pantry(t, f.space, "Соль", "соль", fptr(100), "g", "have")
	f.pantry(t, f.space, "Морковь", "морковь", fptr(0), "g", "out")
	f.pantry(t, f.space, "Что-то", "", fptr(1), "pcs", "have")
	f.put(t, "2026-12-14", "dinner", 4, nil)

	entry, items, err := f.svc.WriteoffPreview(ctx, f.owner, f.space, "2026-12-14", "dinner")
	if err != nil {
		t.Fatalf("WriteoffPreview: %v", err)
	}
	if entry.Status != food.PlanPlanned || entry.Title != "Морковный суп" {
		t.Errorf("entry = %+v, want the planned soup", entry)
	}
	byID := map[string]food.WriteoffProposal{}
	for _, it := range items {
		byID[it.PantryID] = it
	}
	if len(items) != 3 {
		t.Fatalf("items = %+v, want the two carrot rows and milk", items)
	}
	for _, id := range []string{carrotFridge, carrotFreezer, milk} {
		it, ok := byID[id]
		if !ok {
			t.Errorf("missing proposal for pantry %s", id)
			continue
		}
		if it.Action != food.WriteoffSubtract {
			t.Errorf("action = %q, want subtract", it.Action)
		}
	}
	if got := byID[carrotFridge]; got.NeedQty == nil || *got.NeedQty != 450 || got.NeedUnit == nil || *got.NeedUnit != "g" {
		t.Errorf("carrot need = %v %v, want 450 g", got.NeedQty, got.NeedUnit)
	}
	if got := byID[milk]; got.NeedQty == nil || *got.NeedQty != 0.2 || got.NeedUnit == nil || *got.NeedUnit != "l" {
		t.Errorf("milk need = %v %v, want 0.2 l", got.NeedQty, got.NeedUnit)
	}
}

func TestWriteoffPreviewEmpty(t *testing.T) {
	f := newMarksFixture(t)
	ctx := context.Background()
	if _, _, err := f.svc.WriteoffPreview(ctx, f.owner, f.space, "2026-12-14", "dinner"); !errors.Is(err, food.ErrRowDeleted) {
		t.Errorf("empty slot err = %v, want ErrRowDeleted", err)
	}
	one := 1
	f.put(t, "2026-12-14", "dinner", 4, &one)
	if _, items, err := f.svc.WriteoffPreview(ctx, f.owner, f.space, "2026-12-15", "dinner"); err != nil {
		t.Fatalf("leftover preview: %v", err)
	} else if len(items) != 0 {
		t.Errorf("leftover items = %+v, want none", items)
	}
}

func TestCookSubtractsScaledNeed(t *testing.T) {
	f := newMarksFixture(t)
	ctx := context.Background()
	carrots := f.pantry(t, f.space, "Морковь", "морковь", fptr(1000), "g", "have")
	milk := f.pantry(t, f.space, "Молоко", "молоко", fptr(1), "l", "have")
	f.put(t, "2026-12-14", "dinner", 2, nil)
	before := f.notify.count()

	entry, items, err := f.svc.WriteoffPreview(ctx, f.owner, f.space, "2026-12-14", "dinner")
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	var lines []food.WriteoffLine
	for _, it := range items {
		lines = append(lines, food.WriteoffLine{PantryID: it.PantryID, Action: it.Action})
	}
	cooked, err := f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", food.CookInput{
		Lines: lines, Version: &entry.Version, OpID: "op-1",
	})
	if err != nil {
		t.Fatalf("cook: %v", err)
	}
	if cooked.Status != food.PlanCooked || cooked.Version != entry.Version+1 {
		t.Errorf("cooked = %+v, want cooked with version %d", cooked, entry.Version+1)
	}
	// Half portions: 225 g of carrots and 0.1 l of milk.
	if qty, level := f.pantryQty(t, carrots); qty != 775 || level != "have" {
		t.Errorf("carrots = %v %q, want 775 have", qty, level)
	}
	if qty, _ := f.pantryQty(t, milk); qty != 0.9 {
		t.Errorf("milk = %v, want 0.9", qty)
	}
	if n := f.notify.count() - before; n != 2 {
		t.Errorf("cook notifications = %d, want 2 (plan and pantry)", n)
	}
}

func TestCookActions(t *testing.T) {
	f := newMarksFixture(t)
	ctx := context.Background()
	carrots := f.pantry(t, f.space, "Морковь", "морковь", fptr(1000), "g", "have")
	lowRow := f.pantry(t, f.space, "Морковь", "морковь", fptr(100), "g", "have")
	milk := f.pantry(t, f.space, "Молоко", "молоко", fptr(1), "l", "have")
	gone := f.pantry(t, f.space, "Морковь", "морковь", fptr(50), "g", "have")
	e := f.put(t, "2026-12-14", "dinner", 4, nil)
	qty := 700.0
	cooked, err := f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", food.CookInput{
		Version: &e.Version,
		Lines: []food.WriteoffLine{
			{PantryID: carrots, Action: food.WriteoffSubtract, Qty: &qty},
			{PantryID: lowRow, Action: food.WriteoffLow},
			{PantryID: milk, Action: food.WriteoffOut},
			{PantryID: gone, Action: food.WriteoffRemove},
		},
		OpID: "op-actions",
	})
	if err != nil {
		t.Fatalf("cook: %v", err)
	}
	if cooked.Status != food.PlanCooked {
		t.Errorf("status = %q, want cooked", cooked.Status)
	}
	if got, _ := f.pantryQty(t, carrots); got != 300 {
		t.Errorf("carrots = %v, want 300", got)
	}
	if _, level := f.pantryQty(t, lowRow); level != "low" {
		t.Errorf("low row level = %q, want low", level)
	}
	if _, level := f.pantryQty(t, milk); level != "out" {
		t.Errorf("milk level = %q, want out", level)
	}
	var n int
	if err := f.st.Pool().QueryRow(ctx, `SELECT count(*) FROM food_pantry_items WHERE id = $1::uuid`, gone).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("removed row still present")
	}
}

func TestCookEmptyWriteoffAndUnconvertible(t *testing.T) {
	f := newMarksFixture(t)
	ctx := context.Background()
	milkPcs := f.pantry(t, f.space, "Молоко", "молоко", fptr(5), "pcs", "have")
	milkNoQty := f.pantry(t, f.space, "Молоко", "молоко", nil, "l", "have")
	e := f.put(t, "2026-12-14", "dinner", 4, nil)
	cooked, err := f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", food.CookInput{
		Version: &e.Version,
		Lines: []food.WriteoffLine{
			{PantryID: milkPcs, Action: food.WriteoffSubtract},
			{PantryID: milkNoQty, Action: food.WriteoffSubtract},
		},
		OpID: "op-unconvertible",
	})
	if err != nil {
		t.Fatalf("cook: %v", err)
	}
	if cooked.Status != food.PlanCooked {
		t.Errorf("status = %q, want cooked", cooked.Status)
	}
	// Milk pieces cannot take grams (no piece weight), and a row without a
	// quantity cannot be counted: both fall back to low.
	for _, id := range []string{milkPcs, milkNoQty} {
		if _, level := f.pantryQty(t, id); level != "low" {
			t.Errorf("row %s level = %q, want low", id, level)
		}
	}

	e2 := f.put(t, "2026-12-15", "dinner", 4, nil)
	cooked2, err := f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-15", "dinner", food.CookInput{Version: &e2.Version, OpID: "op-empty"})
	if err != nil {
		t.Fatalf("empty cook: %v", err)
	}
	if cooked2.Status != food.PlanCooked {
		t.Errorf("status = %q, want cooked", cooked2.Status)
	}
}

func TestCookRepeatAndStale(t *testing.T) {
	f := newMarksFixture(t)
	ctx := context.Background()
	carrots := f.pantry(t, f.space, "Морковь", "морковь", fptr(1000), "g", "have")
	e := f.put(t, "2026-12-14", "dinner", 4, nil)
	lines := []food.WriteoffLine{{PantryID: carrots, Action: food.WriteoffSubtract}}
	if _, err := f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner",
		food.CookInput{Lines: lines, Version: &e.Version, OpID: "op-dup"}); err != nil {
		t.Fatalf("cook: %v", err)
	}
	again, err := f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner",
		food.CookInput{Lines: lines, Version: &e.Version, OpID: "op-dup"})
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if again.Status != food.PlanCooked {
		t.Errorf("replay status = %q, want cooked", again.Status)
	}
	if qty, _ := f.pantryQty(t, carrots); qty != 550 {
		t.Errorf("carrots after replay = %v, want 550 (no second write-off)", qty)
	}
	// Another operation id on a cooked entry is a conflict with the fresh entry.
	_, err = f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner",
		food.CookInput{Lines: lines, OpID: "op-other"})
	var conflict *food.PlanConflictError
	if !errors.As(err, &conflict) || conflict.Code != food.CodePlanChanged {
		t.Fatalf("repeat err = %v, want a plan_changed conflict", err)
	}
	if conflict.Entry == nil || conflict.Entry.Status != food.PlanCooked {
		t.Errorf("conflict entry = %+v, want the cooked one", conflict.Entry)
	}
	if qty, _ := f.pantryQty(t, carrots); qty != 550 {
		t.Errorf("carrots after conflict = %v, want 550", qty)
	}
	// A stale version on a planned entry is a conflict too.
	e2 := f.put(t, "2026-12-15", "dinner", 4, nil)
	stale := e2.Version - 1
	_, err = f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-15", "dinner",
		food.CookInput{OpID: "op-stale", Version: &stale})
	if conflict = nil; !errors.As(err, &conflict) || conflict.Code != food.CodePlanChanged {
		t.Fatalf("stale err = %v, want a plan_changed conflict", err)
	}
}

func TestCookForeignPantryRow(t *testing.T) {
	f := newMarksFixture(t)
	ctx := context.Background()
	e := f.put(t, "2026-12-14", "dinner", 4, nil)
	carrots := f.pantry(t, f.space, "Морковь", "морковь", fptr(1000), "g", "have")
	foreignSpace, err := f.workspaces.Create(ctx, f.strange, workspace.AppFood, "Чужая")
	if err != nil {
		t.Fatal(err)
	}
	foreign := f.pantry(t, foreignSpace.ID, "Морковь", "морковь", fptr(100), "g", "have")
	_, err = f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", food.CookInput{
		Version: &e.Version,
		Lines: []food.WriteoffLine{
			{PantryID: carrots, Action: food.WriteoffSubtract},
			{PantryID: foreign, Action: food.WriteoffSubtract},
		},
		OpID: "op-foreign",
	})
	var conflict *food.ConflictError
	if !errors.As(err, &conflict) || conflict.Code != food.CodePantryChanged {
		t.Fatalf("err = %v, want a pantry_changed conflict", err)
	}
	// Nothing changed: the entry is still planned, the home row untouched.
	entry, _, err := f.svc.WriteoffPreview(ctx, f.owner, f.space, "2026-12-14", "dinner")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Status != food.PlanPlanned {
		t.Errorf("status = %q, want planned", entry.Status)
	}
	if qty, _ := f.pantryQty(t, carrots); qty != 1000 {
		t.Errorf("carrots = %v, want 1000", qty)
	}
}

func TestCookMissingEntry(t *testing.T) {
	f := newMarksFixture(t)
	ctx := context.Background()
	if _, err := f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner",
		food.CookInput{OpID: "op-gone"}); !errors.Is(err, food.ErrRowDeleted) {
		t.Errorf("err = %v, want ErrRowDeleted", err)
	}
	if _, _, err := f.svc.WriteoffPreview(ctx, f.strange, f.space, "2026-12-14", "dinner"); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("foreign preview err = %v, want ErrNotFound", err)
	}
}

func TestCookLeftoverHasNoWriteoff(t *testing.T) {
	f := newMarksFixture(t)
	ctx := context.Background()
	carrots := f.pantry(t, f.space, "Морковь", "морковь", fptr(1000), "g", "have")
	one := 1
	f.put(t, "2026-12-14", "dinner", 4, &one)
	leftover, _, err := f.svc.WriteoffPreview(ctx, f.owner, f.space, "2026-12-15", "dinner")
	if err != nil {
		t.Fatal(err)
	}
	if leftover.CookMode != food.CookModeLeftover {
		t.Fatalf("15th = %+v, want a leftover", leftover)
	}
	cooked, err := f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-15", "dinner", food.CookInput{
		Version: &leftover.Version, OpID: "op-leftover",
		Lines:   []food.WriteoffLine{{PantryID: carrots, Action: food.WriteoffSubtract}},
	})
	if err != nil {
		t.Fatalf("cook leftover: %v", err)
	}
	if cooked.Status != food.PlanCooked {
		t.Errorf("status = %q, want cooked", cooked.Status)
	}
	if qty, _ := f.pantryQty(t, carrots); qty != 1000 {
		t.Errorf("carrots = %v, want 1000 (no write-off for leftovers)", qty)
	}
}

func TestCookUnsafe(t *testing.T) {
	f := newMarksFixture(t)
	ctx := context.Background()
	anna := f.user(t, "anna-"+uniq(t))
	if err := f.workspaces.AddMember(ctx, f.owner, f.space, anna); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.UpdateMemberPrefs(ctx, anna, f.space,
		food.MemberPrefsPatch{Allergens: &[]string{"milk"}}); err != nil {
		t.Fatalf("set allergy: %v", err)
	}
	two := 2
	served, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.milky, &two, nil, true, nil)
	if err != nil {
		t.Fatalf("put milky: %v", err)
	}
	if _, err := f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner",
		food.CookInput{Version: &served.Version, OpID: "op-unsafe"}); err == nil {
		t.Fatalf("cook without confirm = nil, want unsafe_recipe")
	} else {
		var unsafe *food.UnsafeRecipeError
		if !errors.As(err, &unsafe) {
			t.Fatalf("err = %v, want UnsafeRecipeError", err)
		}
	}
	cooked, err := f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner",
		food.CookInput{Version: &served.Version, OpID: "op-unsafe", ConfirmUnsafe: true})
	if err != nil {
		t.Fatalf("confirmed cook: %v", err)
	}
	if cooked.Status != food.PlanCooked {
		t.Errorf("status = %q, want cooked", cooked.Status)
	}
}

func TestSkipPromotesLeftovers(t *testing.T) {
	f := newMarksFixture(t)
	ctx := context.Background()
	one := 1
	cook := f.put(t, "2026-12-14", "dinner", 4, &one)
	skipped, err := f.svc.SkipPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", &cook.Version)
	if err != nil {
		t.Fatalf("skip: %v", err)
	}
	if skipped.Status != food.PlanSkipped {
		t.Errorf("status = %q, want skipped", skipped.Status)
	}
	// The leftover became an ordinary dish: still planned, no link.
	promoted, _, err := f.svc.WriteoffPreview(ctx, f.owner, f.space, "2026-12-15", "dinner")
	if err != nil {
		t.Fatal(err)
	}
	if promoted.Status != food.PlanPlanned || promoted.CookMode != food.CookModeCook || promoted.LeftoverOf != nil {
		t.Errorf("promoted = %+v, want planned cook without a link", promoted)
	}
	// Skipping again is a no-op.
	again, err := f.svc.SkipPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", &skipped.Version)
	if err != nil {
		t.Fatalf("second skip: %v", err)
	}
	if again.Status != food.PlanSkipped || again.Version != skipped.Version {
		t.Errorf("second skip = %+v, want unchanged", again)
	}
	// A stale version is a conflict with the fresh entry.
	stale := cook.Version
	if _, err := f.svc.SkipPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", &stale); err == nil {
		t.Fatalf("stale skip = nil, want a conflict")
	} else {
		var conflict *food.PlanConflictError
		if !errors.As(err, &conflict) || conflict.Code != food.CodePlanChanged || conflict.Entry == nil {
			t.Errorf("stale skip err = %v, want plan_changed with entry", err)
		}
	}
}

func TestReopenKeepsWriteoff(t *testing.T) {
	f := newMarksFixture(t)
	ctx := context.Background()
	carrots := f.pantry(t, f.space, "Морковь", "морковь", fptr(1000), "g", "have")
	e := f.put(t, "2026-12-14", "dinner", 4, nil)
	cooked, err := f.svc.CookPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", food.CookInput{
		Version: &e.Version, OpID: "op-reopen",
		Lines:   []food.WriteoffLine{{PantryID: carrots, Action: food.WriteoffSubtract}},
	})
	if err != nil {
		t.Fatalf("cook: %v", err)
	}
	reopened, err := f.svc.ReopenPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", &cooked.Version)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if reopened.Status != food.PlanPlanned {
		t.Errorf("status = %q, want planned", reopened.Status)
	}
	// The write-off is not returned.
	if qty, _ := f.pantryQty(t, carrots); qty != 550 {
		t.Errorf("carrots = %v, want 550", qty)
	}
	again, err := f.svc.ReopenPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", &reopened.Version)
	if err != nil {
		t.Fatalf("second reopen: %v", err)
	}
	if again.Status != food.PlanPlanned || again.Version != reopened.Version {
		t.Errorf("second reopen = %+v, want unchanged", again)
	}
}

func TestMoveSkipped(t *testing.T) {
	f := newMarksFixture(t)
	ctx := context.Background()
	e := f.put(t, "2026-12-14", "dinner", 4, nil)
	skipped, err := f.svc.SkipPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", &e.Version)
	if err != nil {
		t.Fatal(err)
	}
	moved, err := f.svc.MovePlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner",
		"2026-12-16", "lunch", &skipped.Version, false)
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	if moved.Day != "2026-12-16" || moved.Slot != "lunch" || moved.Status != food.PlanPlanned {
		t.Errorf("moved = %+v, want planned lunch on the 16th", moved)
	}
	if _, _, err := f.svc.WriteoffPreview(ctx, f.owner, f.space, "2026-12-14", "dinner"); !errors.Is(err, food.ErrRowDeleted) {
		t.Errorf("source slot err = %v, want ErrRowDeleted", err)
	}
}

func TestMoveConflicts(t *testing.T) {
	f := newMarksFixture(t)
	ctx := context.Background()
	e := f.put(t, "2026-12-14", "dinner", 4, nil)
	skipped, err := f.svc.SkipPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", &e.Version)
	if err != nil {
		t.Fatal(err)
	}
	occupant := f.put(t, "2026-12-16", "lunch", 4, nil)
	// An occupied target is a conflict with the target entry in current.
	_, err = f.svc.MovePlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner",
		"2026-12-16", "lunch", &skipped.Version, false)
	var conflict *food.PlanConflictError
	if !errors.As(err, &conflict) || conflict.Code != food.CodePlanChanged {
		t.Fatalf("occupied err = %v, want a plan_changed conflict", err)
	}
	if conflict.Entry == nil || conflict.Entry.ID != occupant.ID {
		t.Errorf("conflict entry = %+v, want the occupant", conflict.Entry)
	}
	// Past the end of the next week is a conflict with the source entry.
	_, err = f.svc.MovePlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner",
		"2026-12-28", "lunch", &skipped.Version, false)
	if conflict = nil; !errors.As(err, &conflict) || conflict.Code != food.CodePlanChanged {
		t.Fatalf("far err = %v, want a plan_changed conflict", err)
	}
	// A planned entry cannot move.
	_, err = f.svc.MovePlanSlot(ctx, f.owner, f.space, "2026-12-16", "lunch",
		"2026-12-17", "lunch", &occupant.Version, false)
	if conflict = nil; !errors.As(err, &conflict) || conflict.Code != food.CodePlanChanged {
		t.Fatalf("planned err = %v, want a plan_changed conflict", err)
	}
	// The source is still skipped where it was.
	entry, _, err := f.svc.WriteoffPreview(ctx, f.owner, f.space, "2026-12-14", "dinner")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Status != food.PlanSkipped {
		t.Errorf("source status = %q, want skipped", entry.Status)
	}
}

func TestMoveUnsafe(t *testing.T) {
	f := newMarksFixture(t)
	ctx := context.Background()
	anna := f.user(t, "anna-"+uniq(t))
	if err := f.workspaces.AddMember(ctx, f.owner, f.space, anna); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.UpdateMemberPrefs(ctx, anna, f.space,
		food.MemberPrefsPatch{Allergens: &[]string{"milk"}}); err != nil {
		t.Fatalf("set allergy: %v", err)
	}
	two := 2
	served, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.milky, &two, nil, true, nil)
	if err != nil {
		t.Fatalf("put milky: %v", err)
	}
	skipped, err := f.svc.SkipPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", &served.Version)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.MovePlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner",
		"2026-12-16", "lunch", &skipped.Version, false); err == nil {
		t.Fatalf("move without confirm = nil, want unsafe_recipe")
	} else {
		var unsafe *food.UnsafeRecipeError
		if !errors.As(err, &unsafe) {
			t.Fatalf("err = %v, want UnsafeRecipeError", err)
		}
	}
	moved, err := f.svc.MovePlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner",
		"2026-12-16", "lunch", &skipped.Version, true)
	if err != nil {
		t.Fatalf("confirmed move: %v", err)
	}
	if moved.Status != food.PlanPlanned || moved.Day != "2026-12-16" {
		t.Errorf("moved = %+v, want planned on the 16th", moved)
	}
}
