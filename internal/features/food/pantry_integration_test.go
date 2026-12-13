package food_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// pantryFixture is a food space with reference ingredients and a pinned clock
// (2026-12-14, Moscow).
type pantryFixture struct {
	*env
	svc      *food.Service
	notifier *recorder
	user     string
	space    string
	ids      map[string]string
}

func newPantryFixture(t *testing.T) *pantryFixture {
	t.Helper()
	e := newEnv(t)
	e.seedReference(t)
	e.exec(t, `INSERT INTO food_aisles (code, name, sort) VALUES ('frozen', 'Заморозка', 3), ('bread', 'Хлеб', 4), ('grocery', 'Бакалея', 5), ('meat_fish', 'Мясо', 6)`)
	rec := &recorder{}
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	f := &pantryFixture{env: e, notifier: rec, ids: map[string]string{}}
	f.svc = food.New(e.st, e.workspaces, food.WithNotifier(rec), food.WithClock(func() time.Time { return now }))
	f.user = e.user(t, "owner")
	space, err := e.workspaces.Create(context.Background(), f.user, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	f.space = space.ID
	f.ingredient(t, "молоко", "dairy", false, 5)
	f.ingredient(t, "горошек замороженный", "frozen", false, 0)
	f.ingredient(t, "хлеб", "bread", false, 3)
	f.ingredient(t, "мука", "grocery", false, 0)
	f.ingredient(t, "соль", "grocery", true, 0)
	f.ingredient(t, "яйцо", "dairy", false, 0)
	return f
}

func (f *pantryFixture) ingredient(t *testing.T, name, aisle string, staple bool, shelfDays int) {
	t.Helper()
	var shelf *int
	if shelfDays > 0 {
		shelf = &shelfDays
	}
	var id string
	if err := f.st.Pool().QueryRow(context.Background(),
		`INSERT INTO food_ingredients (name, aisle, staple, default_shelf_days, piece_grams) VALUES ($1, $2, $3, $4, CASE WHEN $1 = 'яйцо' THEN 60 END) RETURNING id::text`,
		name, aisle, staple, shelf).Scan(&id); err != nil {
		t.Fatalf("insert ingredient: %v", err)
	}
	f.ids[name] = id
}

func (f *pantryFixture) add(t *testing.T, in food.PantryInput) food.PantryItem {
	t.Helper()
	it, err := f.svc.AddPantryItem(context.Background(), f.user, f.space, in)
	if err != nil {
		t.Fatalf("add %q: %v", in.Name, err)
	}
	return it
}

func (f *pantryFixture) recipe(t *testing.T, servings int, lines ...[]any) string {
	t.Helper()
	var id string
	if err := f.st.Pool().QueryRow(context.Background(),
		`INSERT INTO food_recipes (source, source_id, title, servings) VALUES ('manual', gen_random_uuid()::text, 'Блюдо', $1) RETURNING id::text`, servings).Scan(&id); err != nil {
		t.Fatalf("insert recipe: %v", err)
	}
	for i, l := range lines {
		// l: ingredient name ("" = unrecognised), qty, unit, grams
		var ing any
		if name := l[0].(string); name != "" {
			ing = f.ids[name]
		}
		f.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw, qty, unit, grams) VALUES ($1, $2, $3::uuid, 'x', $4, $5, $6)`,
			id, i, ing, l[1], l[2], l[3])
	}
	return id
}

func TestAddPantryRecognisesAndDefaultsPlace(t *testing.T) {
	f := newPantryFixture(t)
	tests := []struct {
		name         string
		in           food.PantryInput
		recognised   bool
		wantLocation string
		wantExpires  string
	}{
		{"dairy goes to the fridge with a shelf date", food.PantryInput{Name: "Молоко"}, true, "fridge", "2026-12-19"},
		{"frozen goes to the freezer", food.PantryInput{Name: "горошек замороженный"}, true, "freezer", ""},
		{"bread goes to the pantry", food.PantryInput{Name: "хлеб"}, true, "pantry", "2026-12-17"},
		{"grocery goes to the pantry", food.PantryInput{Name: "мука"}, true, "pantry", ""},
		{"unrecognised goes to the pantry", food.PantryInput{Name: "что-то неведомое"}, false, "pantry", ""},
		{"place can be chosen", food.PantryInput{Name: "молоко", Location: "freezer"}, true, "freezer", "2026-12-19"},
		{"date can be chosen", food.PantryInput{Name: "молоко", ExpiresOn: pgtype.Date{Time: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC), Valid: true}}, true, "fridge", "2026-12-20"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			it := f.add(t, tc.in)
			if it.IngredientID.Valid != tc.recognised {
				t.Errorf("recognised = %v, want %v", it.IngredientID.Valid, tc.recognised)
			}
			if (it.IngredientName != nil) != tc.recognised {
				t.Errorf("IngredientName = %v, want set=%v", it.IngredientName, tc.recognised)
			}
			if it.Location != tc.wantLocation {
				t.Errorf("location = %s, want %s", it.Location, tc.wantLocation)
			}
			got := ""
			if it.ExpiresOn.Valid {
				got = it.ExpiresOn.Time.Format("2006-01-02")
			}
			if got != tc.wantExpires {
				t.Errorf("expires_on = %q, want %q", got, tc.wantExpires)
			}
			if it.Level != "have" {
				t.Errorf("level = %s, want have", it.Level)
			}
		})
	}
}

func TestAddPantryItemValidationAndQuantityZero(t *testing.T) {
	f := newPantryFixture(t)
	ctx := context.Background()
	for name, in := range map[string]food.PantryInput{
		"empty name":       {Name: "  "},
		"negative qty":     {Name: "мука", Qty: f64(-1)},
		"bad unit":         {Name: "мука", Qty: f64(1), Unit: "бочка"},
		"bad level":        {Name: "мука", Level: "plenty"},
		"bad place":        {Name: "мука", Location: "attic"},
		"unknown pinned":   {Name: "x", IngredientID: uuid.NewString()},
		"malformed pinned": {Name: "x", IngredientID: "nope"},
	} {
		if _, err := f.svc.AddPantryItem(ctx, f.user, f.space, in); !isValidation(err) {
			t.Errorf("%s: err = %v, want validation error", name, err)
		}
	}
	it := f.add(t, food.PantryInput{Name: "мука", Qty: f64(0), Unit: "кг"})
	if it.Level != "out" || it.Unit == nil || *it.Unit != "kg" {
		t.Errorf("zero quantity: level %s unit %v, want out kg", it.Level, it.Unit)
	}
	// A pinned ingredient overrides the text and fills an empty name.
	pinned := f.add(t, food.PantryInput{IngredientID: f.ids["мука"]})
	if pinned.Name != "мука" || !pinned.IngredientID.Valid {
		t.Errorf("pinned = %q %v", pinned.Name, pinned.IngredientID)
	}
	// A draft ingredient is not accepted.
	f.exec(t, `INSERT INTO food_ingredients (name, status) VALUES ('черновик', 'draft')`)
	var draft string
	if err := f.st.Pool().QueryRow(ctx, `SELECT id::text FROM food_ingredients WHERE name = 'черновик'`).Scan(&draft); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.AddPantryItem(ctx, f.user, f.space, food.PantryInput{Name: "x", IngredientID: draft}); !isValidation(err) {
		t.Errorf("draft pinned: err = %v, want validation error", err)
	}
}

func TestAddPantryItemRetryAndIDTaken(t *testing.T) {
	f := newPantryFixture(t)
	ctx := context.Background()
	id := uuid.NewString()
	a := f.add(t, food.PantryInput{ID: id, Name: "мука"})
	b := f.add(t, food.PantryInput{ID: id, Name: "мука"})
	if workspace.FormatID(a.ID) != id || a.ID != b.ID {
		t.Fatalf("retry returned another row: %v %v", a.ID, b.ID)
	}
	if n := f.count(t, "food_pantry_items"); n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
	stranger := f.env.user(t, "stranger")
	sp2, err := f.workspaces.Create(ctx, stranger, workspace.AppFood, "Чужое")
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.AddPantryItem(ctx, stranger, sp2.ID, food.PantryInput{ID: id, Name: "мука"})
	wantConflict(t, err, food.CodeIDTaken)
}

func TestPantryExpiryFlagsInList(t *testing.T) {
	f := newPantryFixture(t)
	d := func(day int) pgtype.Date {
		return pgtype.Date{Time: time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC), Valid: true}
	}
	f.add(t, food.PantryInput{Name: "а-просрочено", ExpiresOn: d(13)})
	f.add(t, food.PantryInput{Name: "б-сегодня", ExpiresOn: d(14)})
	f.add(t, food.PantryInput{Name: "в-три-дня", ExpiresOn: d(17)})
	f.add(t, food.PantryInput{Name: "г-четыре", ExpiresOn: d(18)})
	f.add(t, food.PantryInput{Name: "д-без-срока"})
	items, err := f.svc.ListPantry(context.Background(), f.user, f.space)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]bool{
		"а-просрочено": {false, true}, "б-сегодня": {true, false}, "в-три-дня": {true, false},
		"г-четыре": {false, false}, "д-без-срока": {false, false},
	}
	if len(items) != len(want) {
		t.Fatalf("items = %d, want %d", len(items), len(want))
	}
	for _, it := range items {
		if w := want[it.Name]; it.ExpiringSoon != w[0] || it.Expired != w[1] {
			t.Errorf("%s: soon=%v expired=%v, want %v", it.Name, it.ExpiringSoon, it.Expired, w)
		}
	}
}

func TestPantryTwoConcurrentPlusOnesAddUp(t *testing.T) {
	f := newPantryFixture(t)
	ctx := context.Background()
	it := f.add(t, food.PantryInput{Name: "яйцо", Qty: f64(0), Unit: "pcs"})
	id := workspace.FormatID(it.ID)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := f.svc.AdjustPantry(ctx, f.user, f.space, id, uuid.NewString(), 1); err != nil {
				t.Errorf("adjust: %v", err)
			}
		}()
	}
	wg.Wait()
	items, _ := f.svc.ListPantry(ctx, f.user, f.space)
	if items[0].Qty == nil || *items[0].Qty != 2 || items[0].Level != "have" {
		t.Fatalf("after two +1: qty %v level %s, want 2 have", items[0].Qty, items[0].Level)
	}
	// Taking everything away marks the row out; a repeated op changes nothing.
	got, err := f.svc.AdjustPantry(ctx, f.user, f.space, id, "take", -5)
	if err != nil || *got.Qty != 0 || got.Level != "out" {
		t.Fatalf("take away: %v %v %v", got.Qty, got.Level, err)
	}
	if again, err := f.svc.AdjustPantry(ctx, f.user, f.space, id, "take", -5); err != nil || *again.Qty != 0 {
		t.Fatalf("replay: %v %v", again.Qty, err)
	}
}

func TestUpdatePantryItem(t *testing.T) {
	f := newPantryFixture(t)
	ctx := context.Background()
	it := f.add(t, food.PantryInput{Name: "непонятное", Qty: f64(2), Unit: "kg", ExpiresOn: pgtype.Date{Time: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC), Valid: true}})
	id := workspace.FormatID(it.ID)
	if it.IngredientID.Valid {
		t.Fatal("text should not be recognised")
	}
	// Renaming matches the new text again.
	got, err := f.svc.UpdatePantryItem(ctx, f.user, f.space, id, food.PantryUpdate{Name: ptr("Мука")})
	if err != nil || !got.IngredientID.Valid || got.Name != "Мука" {
		t.Fatalf("rename: %+v %v", got, err)
	}
	// Quantity 0 makes it out; a positive one brings it back.
	got, err = f.svc.UpdatePantryItem(ctx, f.user, f.space, id, food.PantryUpdate{Qty: f64(0)})
	if err != nil || got.Level != "out" {
		t.Fatalf("qty 0: %v %v", got.Level, err)
	}
	got, err = f.svc.UpdatePantryItem(ctx, f.user, f.space, id, food.PantryUpdate{Qty: f64(3)})
	if err != nil || got.Level != "have" || *got.Qty != 3 {
		t.Fatalf("qty 3: %v %v %v", got.Level, got.Qty, err)
	}
	// Level low is a mark, quantity stays.
	got, err = f.svc.UpdatePantryItem(ctx, f.user, f.space, id, food.PantryUpdate{Level: ptr("low"), Location: ptr("fridge")})
	if err != nil || got.Level != "low" || got.Location != "fridge" || *got.Qty != 3 {
		t.Fatalf("level: %+v %v", got, err)
	}
	// Clearing resets nullable fields.
	got, err = f.svc.UpdatePantryItem(ctx, f.user, f.space, id, food.PantryUpdate{ClearQty: true, ClearUnit: true, ClearExpires: true})
	if err != nil || got.Qty != nil || got.Unit != nil || got.ExpiresOn.Valid {
		t.Fatalf("clear: %+v %v", got, err)
	}
	// Invalid values.
	for name, up := range map[string]food.PantryUpdate{
		"empty name": {Name: ptr(" ")}, "negative": {Qty: f64(-1)}, "level": {Level: ptr("x")}, "place": {Location: ptr("x")}, "unit": {Unit: ptr("бочка")},
	} {
		if _, err := f.svc.UpdatePantryItem(ctx, f.user, f.space, id, up); !isValidation(err) {
			t.Errorf("%s: err = %v, want validation error", name, err)
		}
	}
	// A replayed op_id changes nothing.
	if _, err := f.svc.UpdatePantryItem(ctx, f.user, f.space, id, food.PantryUpdate{OpID: "p1", Qty: f64(10)}); err != nil {
		t.Fatal(err)
	}
	got, err = f.svc.UpdatePantryItem(ctx, f.user, f.space, id, food.PantryUpdate{OpID: "p1", Qty: f64(99)})
	if err != nil || *got.Qty != 10 {
		t.Fatalf("replay: %v %v", got.Qty, err)
	}
}

func TestEditingADeletedRowIsRowDeleted(t *testing.T) {
	f := newPantryFixture(t)
	ctx := context.Background()
	it := f.add(t, food.PantryInput{Name: "мука"})
	id := workspace.FormatID(it.ID)
	if err := f.svc.DeletePantryItem(ctx, f.user, f.space, id); err != nil {
		t.Fatal(err)
	}
	// Deleting again is fine.
	if err := f.svc.DeletePantryItem(ctx, f.user, f.space, id); err != nil {
		t.Fatalf("second delete: %v", err)
	}
	if err := f.svc.DeletePantryItem(ctx, f.user, f.space, "not-a-uuid"); err != nil {
		t.Fatalf("delete malformed: %v", err)
	}
	if _, err := f.svc.UpdatePantryItem(ctx, f.user, f.space, id, food.PantryUpdate{Name: ptr("x")}); !errors.Is(err, food.ErrRowDeleted) {
		t.Errorf("update: err = %v, want ErrRowDeleted", err)
	}
	if _, err := f.svc.AdjustPantry(ctx, f.user, f.space, id, "o1", 1); !errors.Is(err, food.ErrRowDeleted) {
		t.Errorf("adjust: err = %v, want ErrRowDeleted", err)
	}
	if n := f.count(t, "food_pantry_items"); n != 0 {
		t.Errorf("rows = %d, want 0 (nothing is created)", n)
	}
}

func TestPantryMethodsGuardTheSpaceAndNotify(t *testing.T) {
	f := newPantryFixture(t)
	ctx := context.Background()
	stranger := f.env.user(t, "stranger")
	stock, err := f.workspaces.Create(ctx, f.user, workspace.AppWarehouse, "Склад")
	if err != nil {
		t.Fatal(err)
	}
	it := f.add(t, food.PantryInput{Name: "мука"})
	id := workspace.FormatID(it.ID)
	for _, sp := range []struct{ user, space string }{{stranger, f.space}, {f.user, stock.ID}, {f.user, "garbage"}} {
		if _, err := f.svc.ListPantry(ctx, sp.user, sp.space); !errors.Is(err, workspace.ErrNotFound) {
			t.Errorf("list(%s): %v", sp.space, err)
		}
		if _, err := f.svc.AddPantryItem(ctx, sp.user, sp.space, food.PantryInput{Name: "x"}); !errors.Is(err, workspace.ErrNotFound) {
			t.Errorf("add(%s): %v", sp.space, err)
		}
		if _, err := f.svc.UpdatePantryItem(ctx, sp.user, sp.space, id, food.PantryUpdate{Name: ptr("x")}); !errors.Is(err, workspace.ErrNotFound) {
			t.Errorf("update(%s): %v", sp.space, err)
		}
		if _, err := f.svc.AdjustPantry(ctx, sp.user, sp.space, id, "o", 1); !errors.Is(err, workspace.ErrNotFound) {
			t.Errorf("adjust(%s): %v", sp.space, err)
		}
		if err := f.svc.DeletePantryItem(ctx, sp.user, sp.space, id); !errors.Is(err, workspace.ErrNotFound) {
			t.Errorf("delete(%s): %v", sp.space, err)
		}
		if _, err := f.svc.HaveAtHome(ctx, sp.user, sp.space, nil); !errors.Is(err, workspace.ErrNotFound) {
			t.Errorf("have(%s): %v", sp.space, err)
		}
	}
	before := f.notifier.count()
	if _, err := f.svc.UpdatePantryItem(ctx, f.user, f.space, id, food.PantryUpdate{Level: ptr("low")}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.AdjustPantry(ctx, f.user, f.space, id, "n1", 1); err != nil {
		t.Fatal(err)
	}
	f.add(t, food.PantryInput{Name: "соль"})
	if err := f.svc.DeletePantryItem(ctx, f.user, f.space, id); err != nil {
		t.Fatal(err)
	}
	if got := f.notifier.count() - before; got != 4 {
		t.Errorf("notifications = %d, want 4", got)
	}
}

func TestHaveAtHome(t *testing.T) {
	f := newPantryFixture(t)
	ctx := context.Background()
	// 4 portions: flour 500 g, 2 eggs, milk 200 ml, salt (staple, to taste), an unrecognised line.
	r := f.recipe(t, 4,
		[]any{"мука", 500.0, "g", 500.0},
		[]any{"яйцо", 2.0, "pcs", 120.0},
		[]any{"молоко", 200.0, "ml", nil},
		[]any{"соль", nil, nil, nil},
		[]any{"", 1.0, "pcs", nil},
	)
	empty := f.recipe(t, 1)
	check := func(label string, want food.RecipeHave) {
		t.Helper()
		got, err := f.svc.HaveAtHome(ctx, f.user, f.space, []food.HaveRequest{{RecipeID: r}, {RecipeID: empty}})
		if err != nil {
			t.Fatal(err)
		}
		if g := got[r]; g.Have != want.Have || g.Low != want.Low || g.None != want.None || g.Total != 5 || g.Share != float64(want.Have)/5 {
			t.Errorf("%s: %+v, want %+v of 5", label, g, want)
		}
		if g, ok := got[empty]; !ok || g.Total != 0 || g.Share != 0 {
			t.Errorf("%s: empty recipe = %+v, %v", label, g, ok)
		}
	}
	// Nothing at home: only the staple counts.
	check("empty pantry", food.RecipeHave{Have: 1, None: 4})

	// An unrecognised row never counts, whatever its name says.
	f.add(t, food.PantryInput{Name: "мука!!! особая", Qty: f64(5), Unit: "kg"})
	check("unrecognised row", food.RecipeHave{Have: 1, None: 4})

	flour := f.add(t, food.PantryInput{Name: "мука", Qty: f64(300), Unit: "g"})
	check("not enough flour", food.RecipeHave{Have: 1, Low: 1, None: 3})

	// Sum over places.
	f.add(t, food.PantryInput{Name: "мука", Qty: f64(0.3), Unit: "kg", Location: "freezer"})
	check("flour over two places", food.RecipeHave{Have: 2, None: 3})

	// Eggs by pieces against grams; litres of milk cannot be compared with the millilitres asked (no weights): low.
	f.add(t, food.PantryInput{Name: "яйцо", Qty: f64(10), Unit: "pcs"})
	f.add(t, food.PantryInput{Name: "молоко", Qty: f64(1), Unit: "l"})
	check("eggs and milk", food.RecipeHave{Have: 3, Low: 1, None: 1})

	// Expired flour does not count.
	if _, err := f.svc.UpdatePantryItem(ctx, f.user, f.space, workspace.FormatID(flour.ID), food.PantryUpdate{
		ExpiresOn: pgtype.Date{Time: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Valid: true},
	}); err != nil {
		t.Fatal(err)
	}
	// The second place still holds 300 g: low, not none.
	check("expired flour", food.RecipeHave{Have: 2, Low: 2, None: 1})

	// A staple marked out is not at home.
	salt := f.add(t, food.PantryInput{Name: "соль", Level: "out"})
	check("salt out", food.RecipeHave{Have: 1, Low: 2, None: 2})
	if err := f.svc.DeletePantryItem(ctx, f.user, f.space, workspace.FormatID(salt.ID)); err != nil {
		t.Fatal(err)
	}

	// Servings scale the need.
	if _, err := f.svc.UpdatePantryItem(ctx, f.user, f.space, workspace.FormatID(flour.ID), food.PantryUpdate{ClearExpires: true}); err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.HaveAtHome(ctx, f.user, f.space, []food.HaveRequest{{RecipeID: r, Servings: 20}})
	if err != nil {
		t.Fatal(err)
	}
	// 5x portions: 2500 g flour needed, 600 g at home -> low.
	if g := got[r]; g.Have != 2 || g.Low != 2 {
		t.Errorf("scaled up: %+v, want have 2 low 2", g)
	}

	// Unknown, malformed and foreign recipes are left out.
	got, err = f.svc.HaveAtHome(ctx, f.user, f.space, []food.HaveRequest{{RecipeID: uuid.NewString()}, {RecipeID: "bad"}})
	if err != nil || len(got) != 0 {
		t.Errorf("unknown recipes: %v %v", got, err)
	}
}

func TestHaveAtHomeOnlySeesVisibleRecipes(t *testing.T) {
	f := newPantryFixture(t)
	ctx := context.Background()
	stranger := f.env.user(t, "stranger")
	sp2, err := f.workspaces.Create(ctx, stranger, workspace.AppFood, "Чужое")
	if err != nil {
		t.Fatal(err)
	}
	var foreign string
	if err := f.st.Pool().QueryRow(ctx,
		`INSERT INTO food_recipes (workspace_id, source, source_id, title) VALUES ($1, 'manual', 'x', 'Чужой') RETURNING id::text`, sp2.ID).Scan(&foreign); err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.HaveAtHome(ctx, f.user, f.space, []food.HaveRequest{{RecipeID: foreign}})
	if err != nil || len(got) != 0 {
		t.Fatalf("foreign recipe: %v %v", got, err)
	}
}
