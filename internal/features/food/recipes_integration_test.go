package food_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// ownFixture is a space with the reference rows the own-recipe pipeline needs:
// the manual source, every cuisine the classifier may return, the equipment
// the tests name, and a small ingredient dictionary with a milk allergen.
type ownFixture struct {
	*env
	owner  string
	friend string
	space  string
	milk   string
}

func newOwnFixture(t *testing.T) *ownFixture {
	t.Helper()
	e := newEnv(t)
	e.seedReference(t)
	ctx := context.Background()
	e.exec(t, `INSERT INTO food_sources (code, name) VALUES ('povarenok', 'Поварёнок')`)
	e.exec(t, `INSERT INTO food_cuisines (code, name, familiar) VALUES
		('russian', 'Русская', true), ('kazakh', 'Казахская', true), ('uzbek', 'Узбекская', true),
		('ukrainian', 'Украинская', false), ('belarusian', 'Белорусская', false),
		('georgian', 'Грузинская', false), ('caucasian', 'Кавказская', false),
		('european', 'Европейская', true), ('italian', 'Итальянская', false),
		('asian', 'Азиатская', false), ('other', 'Другая', false)
		ON CONFLICT (code) DO NOTHING`)
	e.exec(t, `INSERT INTO food_equipment (code, name, sort) VALUES
		('stove', 'Плита', 1), ('oven', 'Духовка', 2), ('blender', 'Блендер', 3),
		('mixer', 'Миксер', 4)`)
	e.exec(t, `INSERT INTO food_aisles (code, name, sort) VALUES ('grocery', 'Бакалея', 4)
		ON CONFLICT (code) DO NOTHING`)

	owner := e.user(t, "owner")
	friend := e.user(t, "friend")
	space, err := e.workspaces.Create(ctx, owner, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.workspaces.AddMember(ctx, owner, space.ID, friend); err != nil {
		t.Fatal(err)
	}
	f := &ownFixture{env: e, owner: owner, friend: friend, space: space.ID}
	f.ingredient(t, "свекла", "produce", []string{"свёкла", "буряк"}, nil, nil, 43, 1.6, 0.1, 9.6, 2.8)
	f.ingredient(t, "молоко", "dairy", []string{"молока", "молочный"}, []string{"milk"}, ptrFloat(1), 64, 3.3, 3.6, 4.8, 0)
	f.ingredient(t, "сливочное масло", "dairy", []string{"масла сливочного", "сливочного масла"}, []string{"milk"}, nil, 748, 0.5, 83, 0.8, 0)
	f.ingredient(t, "соль", "other", []string{"соли"}, nil, nil, 0, 0, 0, 0, 0)
	f.exec(t, `UPDATE food_ingredients SET staple = true WHERE name = 'соль'`)
	f.ingredient(t, "мука", "grocery", []string{"муки"}, nil, nil, 364, 10, 1, 76, 3)
	return f
}

func ptrFloat(n float64) *float64 { return &n }

func (f *ownFixture) ingredient(t *testing.T, name, aisle string, synonyms, allergens []string, mlGrams *float64, kcal, protein, fat, carbs, fiber float64) {
	t.Helper()
	syns := append([]string{name}, synonyms...)
	if allergens == nil {
		allergens = []string{}
	}
	var id string
	if err := f.st.Pool().QueryRow(context.Background(),
		`INSERT INTO food_ingredients (name, synonyms, aisle, allergens, ml_grams, kcal, protein, fat, carbs, fiber)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id::text`,
		name, syns, aisle, allergens, mlGrams, kcal, protein, fat, carbs, fiber).Scan(&id); err != nil {
		t.Fatalf("insert ingredient %s: %v", name, err)
	}
	if name == "молоко" {
		f.milk = id
	}
}

// createGrandma creates the space recipe the tests share: buckwheat-free
// бабушкин суп with a recognised line, a to-taste staple and a milk line.
func (f *ownFixture) createGrandma(t *testing.T, user string) food.RecipeCard {
	t.Helper()
	card, err := f.food.CreateOwnRecipe(context.Background(), user, f.space, food.OwnRecipeInput{
		Title:        "Бабушкин суп",
		Description:  "Как у бабушки",
		Servings:     ptrInt(4),
		TotalMin:     ptrInt(60),
		Ingredients:  []string{"свекла 300 г", "соль по вкусу", "молоко 500 мл"},
		Steps:        []string{"Сварить свеклу.", "Влить молоко и посолить."},
		Equipment:    []string{"stove"},
		HasEquipment: true,
	})
	if err != nil {
		t.Fatalf("CreateOwnRecipe: %v", err)
	}
	return card
}

func ptrInt(n int) *int { return &n }

func ptrInt64(n int64) *int64 { return &n }

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func findLine(card food.RecipeCard, raw string) *food.RecipeCardIngredient {
	for i, l := range card.Ingredients {
		if l.Raw == raw {
			return &card.Ingredients[i]
		}
	}
	return nil
}

func TestCreateOwnRecipeComputesLikeCatalogue(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()
	card := f.createGrandma(t, f.owner)

	// The create answers with the card scaled to the space servings (two
	// members); the base stays as written.
	if card.Title != "Бабушкин суп" || card.Servings != 2 || card.BaseServings != 4 {
		t.Errorf("card = %+v, want the written title, 2 space servings of 4", card)
	}
	full, err := f.food.RecipeCard(ctx, f.owner, f.space, card.ID, ptrInt(4))
	if err != nil {
		t.Fatalf("RecipeCard: %v", err)
	}
	card = full
	if card.TotalMin == nil || *card.TotalMin != 60 {
		t.Errorf("total = %v, want 60", card.TotalMin)
	}
	if card.SourceCode != "manual" || card.SourceURL != nil {
		t.Errorf("source = %q %v, want manual without a link", card.SourceCode, card.SourceURL)
	}
	if card.RatingBayes != 0 || card.RatingCount != 0 || len(card.Variants) != 0 || card.VariantsCount != 0 {
		t.Errorf("card = %+v, want no rating and no variants", card)
	}
	if len(card.Equipment) != 1 || card.Equipment[0] != "stove" {
		t.Errorf("equipment = %v, want the given stove", card.Equipment)
	}
	if len(card.Steps) != 2 || card.Steps[0].Pos != 0 || card.Steps[1].Text != "Влить молоко и посолить." {
		t.Errorf("steps = %+v, want the two texts in order", card.Steps)
	}
	// The lines are recognised like the catalogue: a synonym, grams from the
	// amount, a to-taste staple without grams.
	beet := findLine(card, "свекла — 300 г")
	if beet == nil || beet.IngredientName == nil || *beet.IngredientName != "свекла" {
		t.Fatalf("beet line = %+v, want it matched to свекла", beet)
	}
	if beet.Grams == nil || *beet.Grams != 300 || beet.Qty == nil || *beet.Qty != 300 {
		t.Errorf("beet = qty %v grams %v, want 300 and 300", beet.Qty, beet.Grams)
	}
	salt := findLine(card, "соль — по вкусу")
	if salt == nil || !salt.Optional || salt.Qty != nil || salt.Grams != nil {
		t.Errorf("salt line = %+v, want optional without quantities", salt)
	}
	if !card.AllMatched {
		t.Error("all_matched = false, want every line recognised")
	}
	// The milk line carries the allergen, so the recipe is unsafe for a
	// member with a milk allergy (F3-2 КП).
	if len(card.Allergens) != 1 || card.Allergens[0] != "milk" {
		t.Errorf("allergens = %v, want [milk]", card.Allergens)
	}
	if card.Kcal == nil || card.Fiber == nil {
		t.Errorf("nutrition = kcal %v fiber %v, want both computed", card.Kcal, card.Fiber)
	}

	f.exec(t, `INSERT INTO food_member_prefs (workspace_id, user_id, allergens) VALUES ($1, $2, '{milk}')`, f.space, f.friend)
	unsafe, err := f.food.RecipeCard(ctx, f.owner, f.space, card.ID, nil)
	if err != nil {
		t.Fatalf("RecipeCard: %v", err)
	}
	if len(unsafe.UnsafeFor) != 1 || unsafe.UnsafeFor[0].UserID != f.friend {
		t.Errorf("unsafe_for = %+v, want the allergic friend", unsafe.UnsafeFor)
	}
	if unsafe.Warning == nil {
		t.Error("warning is nil, want a screen warning")
	}
	// The story names butter: a butter-only recipe is unsafe for the milk
	// allergy through the matched ingredient.
	butter, err := f.food.CreateOwnRecipe(ctx, f.owner, f.space, food.OwnRecipeInput{
		Title: "Масляный", Servings: ptrInt(2), Ingredients: []string{"сливочное масло 20 г"},
	})
	if err != nil {
		t.Fatalf("butter recipe: %v", err)
	}
	butterCard, err := f.food.RecipeCard(ctx, f.owner, f.space, butter.ID, nil)
	if err != nil {
		t.Fatalf("butter card: %v", err)
	}
	if len(butterCard.Allergens) != 1 || butterCard.Allergens[0] != "milk" {
		t.Errorf("butter allergens = %v, want [milk]", butterCard.Allergens)
	}
	if len(butterCard.UnsafeFor) != 1 || butterCard.UnsafeFor[0].UserID != f.friend {
		t.Errorf("butter unsafe_for = %+v, want the allergic friend", butterCard.UnsafeFor)
	}
	// The dish never appears in the search of an allergic family, but opens
	// by id with the warning (like the catalogue).
	list, err := f.food.SearchRecipes(ctx, f.owner, f.space, food.SearchFilter{Q: "бабушкин"})
	if err != nil {
		t.Fatalf("SearchRecipes: %v", err)
	}
	for _, it := range list.Items {
		if it.ID == card.ID {
			t.Errorf("unsafe recipe %q is in the search", it.ID)
		}
	}
}

// TestOwnRecipeParityWithCatalogue runs the same raw lines through the
// catalogue import and through CreateOwnRecipe and compares the computed
// values: matching, grams, nutrition, features and allergens. Both paths
// share the in-memory normalization, so the stored values must agree.
func TestOwnRecipeParityWithCatalogue(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()
	// The twin carries the same lines in the stored catalogue form.

	twin := importer.PovarenokRecipe{
		Title:         ptrStr("Близнец"),
		PageURL:       ptrStr("https://www.povarenok.ru/recipes/show/999/"),
		Views:         ptrInt64(100),
		PortionsCount: ptrStr("4"),
		Ingredients: []importer.Ingredient{
			{Name: ptrStr("свекла"), Count: ptrStr("300 г")},
			{Name: ptrStr("соль"), Count: ptrStr("по вкусу")},
			{Name: ptrStr("молоко"), Count: ptrStr("500 мл")},
		},
		CookingSteps: []string{"Сварить свеклу.", "Влить молоко и посолить."},
	}
	dir := t.TempDir()
	parquetFile := filepath.Join(dir, "twin.parquet")
	if err := parquet.WriteFile(parquetFile, []importer.PovarenokRecipe{twin}); err != nil {
		t.Fatal(err)
	}
	r := &importer.Runner{Store: f.st, Log: quietLog(), LockClass: food.LockClassFood}
	if _, err := r.RunPovarenok(ctx, importer.PovarenokConfig{Recipes: []string{parquetFile}}); err != nil {
		t.Fatalf("import twin: %v", err)
	}
	var twinID string
	if err := f.st.Pool().QueryRow(ctx, `SELECT id FROM food_recipes WHERE source = 'povarenok' AND source_id = '999'`).Scan(&twinID); err != nil {
		t.Fatalf("twin id: %v", err)
	}

	own, err := f.food.CreateOwnRecipe(ctx, f.owner, f.space, food.OwnRecipeInput{
		Title: "Близнец", Servings: ptrInt(4),
		Ingredients: []string{"свекла 300 г", "соль по вкусу", "молоко 500 мл"},
		Steps:       []string{"Сварить свеклу.", "Влить молоко и посолить."},
	})
	if err != nil {
		t.Fatalf("CreateOwnRecipe: %v", err)
	}
	// Both cards at the written servings, so the scaled quantities compare.
	own, err = f.food.RecipeCard(ctx, f.owner, f.space, own.ID, ptrInt(4))
	if err != nil {
		t.Fatalf("own card: %v", err)
	}
	if err != nil {
		t.Fatalf("CreateOwnRecipe: %v", err)
	}
	twinCard, err := f.food.RecipeCard(ctx, f.owner, f.space, twinID, ptrInt(4))
	if err != nil {
		t.Fatalf("twin card: %v", err)
	}
	if len(own.Ingredients) != len(twinCard.Ingredients) {
		t.Fatalf("own lines = %d, twin lines = %d", len(own.Ingredients), len(twinCard.Ingredients))
	}
	for i, l := range own.Ingredients {
		w := twinCard.Ingredients[i]
		if l.Raw != w.Raw || strPtr(l.IngredientName) != strPtr(w.IngredientName) ||
			floatPtr(l.Qty) != floatPtr(w.Qty) || floatPtr(l.Grams) != floatPtr(w.Grams) ||
			l.Optional != w.Optional || l.IsMain != w.IsMain {
			t.Errorf("line %d: own %+v, twin %+v", i, l, w)
		}
	}
	if floatPtr(own.Kcal) != floatPtr(twinCard.Kcal) || floatPtr(own.Fiber) != floatPtr(twinCard.Fiber) ||
		own.FiberPartial != twinCard.FiberPartial || strings.Join(own.Labels, ",") != strings.Join(twinCard.Labels, ",") {
		t.Errorf("nutrition: own kcal %v fiber %v labels %v, twin kcal %v fiber %v labels %v",
			floatPtr(own.Kcal), floatPtr(own.Fiber), own.Labels, floatPtr(twinCard.Kcal), floatPtr(twinCard.Fiber), twinCard.Labels)
	}
	if own.DishType != twinCard.DishType || own.ProteinKind != twinCard.ProteinKind ||
		strPtr(own.Cuisine) != strPtr(twinCard.Cuisine) {
		t.Errorf("features: own %q %q %v, twin %q %q %v",
			own.DishType, own.ProteinKind, strPtr(own.Cuisine), twinCard.DishType, twinCard.ProteinKind, strPtr(twinCard.Cuisine))
	}
	if strings.Join(own.Allergens, ",") != strings.Join(twinCard.Allergens, ",") || own.AllMatched != twinCard.AllMatched {
		t.Errorf("allergens: own %v %v, twin %v %v", own.Allergens, own.AllMatched, twinCard.Allergens, twinCard.AllMatched)
	}
}

func strPtr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func floatPtr(f *float64) float64 {
	if f == nil {
		return -1
	}
	return *f
}

func TestOwnRecipeVisibility(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()
	card := f.createGrandma(t, f.owner)

	// Visible in the own space search, under its title.
	list, err := f.food.SearchRecipes(ctx, f.owner, f.space, food.SearchFilter{Q: "бабушкин"})
	if err != nil {
		t.Fatalf("SearchRecipes: %v", err)
	}
	found := false
	for _, it := range list.Items {
		if it.ID == card.ID {
			found = true
			if it.SourceCode != "manual" || it.VariantsCount != 0 {
				t.Errorf("summary = %+v, want a manual recipe without variants", it)
			}
		}
	}
	if !found {
		t.Error("own recipe is not in the own space search")
	}

	// Nowhere else: another space neither searches nor opens it.
	stranger := f.user(t, "stranger")
	other, err := f.workspaces.Create(ctx, stranger, workspace.AppFood, "Чужой")
	if err != nil {
		t.Fatal(err)
	}
	otherList, err := f.food.SearchRecipes(ctx, stranger, other.ID, food.SearchFilter{Q: "бабушкин"})
	if err != nil {
		t.Fatalf("foreign search: %v", err)
	}
	for _, it := range otherList.Items {
		if it.ID == card.ID {
			t.Errorf("foreign search shows %q", it.ID)
		}
	}
	if _, err := f.food.RecipeCard(ctx, stranger, other.ID, card.ID, nil); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("foreign card = %v, want ErrNotFound", err)
	}
}

func TestUpdateOwnRecipe(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()
	card := f.createGrandma(t, f.owner)

	// Any member may edit: the friend replaces the milk line with butter and
	// the recipe becomes safe again.
	updated, err := f.food.UpdateOwnRecipe(ctx, f.friend, f.space, card.ID, food.OwnRecipePatch{
		Title:       ptrStr("Бабушкин суп без молока"),
		Ingredients: &[]string{"свекла 300 г", "соль по вкусу", "сливочное масло 20 г"},
	})
	if err != nil {
		t.Fatalf("UpdateOwnRecipe: %v", err)
	}
	if updated.Title != "Бабушкин суп без молока" {
		t.Errorf("title = %q", updated.Title)
	}
	butter := findLine(updated, "сливочное масло — 20 г")
	if butter == nil || butter.IngredientName == nil || *butter.IngredientName != "сливочное масло" {
		t.Fatalf("butter line = %+v, want it matched", butter)
	}
	// Butter carries milk too (milk rule by text), so it stays unsafe — the
	// point is the recompute ran, not the verdict.
	if !updated.AllMatched {
		t.Error("all_matched = false after the edit")
	}
	// The given equipment survives an edit that does not name equipment.
	if len(updated.Equipment) != 1 || updated.Equipment[0] != "stove" {
		t.Errorf("equipment = %v, want the kept stove", updated.Equipment)
	}

	// Replacing the equipment works, and an empty list means none.
	noEquip, err := f.food.UpdateOwnRecipe(ctx, f.owner, f.space, card.ID, food.OwnRecipePatch{Equipment: &[]string{}})
	if err != nil {
		t.Fatalf("clear equipment: %v", err)
	}
	if len(noEquip.Equipment) != 0 {
		t.Errorf("equipment = %v, want none", noEquip.Equipment)
	}

	// A catalogue recipe is read-only for every writer.
	var catID string
	if err := f.st.Pool().QueryRow(ctx,
		`INSERT INTO food_recipes (source, source_id, title) VALUES ('povarenok', 'cat', 'Каталожный') RETURNING id::text`).Scan(&catID); err != nil {
		t.Fatalf("insert catalogue recipe: %v", err)
	}
	if _, err := f.food.UpdateOwnRecipe(ctx, f.owner, f.space, catID, food.OwnRecipePatch{Title: ptrStr("Чужой")}); !errors.Is(err, food.ErrCatalogueRecipe) {
		t.Errorf("update catalogue = %v, want ErrCatalogueRecipe", err)
	}
	if err := f.food.DeleteOwnRecipe(ctx, f.owner, f.space, catID); !errors.Is(err, food.ErrCatalogueRecipe) {
		t.Errorf("delete catalogue = %v, want ErrCatalogueRecipe", err)
	}
	// A foreign space looks unknown, a missing recipe is not found, an empty
	// patch and bad values are refused.
	stranger := f.user(t, "stranger2")
	other, err := f.workspaces.Create(ctx, stranger, workspace.AppFood, "Чужой")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.food.UpdateOwnRecipe(ctx, stranger, other.ID, card.ID, food.OwnRecipePatch{Title: ptrStr("X")}); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("foreign update = %v, want ErrNotFound", err)
	}
	if _, err := f.food.UpdateOwnRecipe(ctx, f.owner, f.space, card.ID, food.OwnRecipePatch{}); err == nil {
		t.Error("an empty patch was accepted")
	} else if _, ok := err.(*food.ValidationError); !ok {
		t.Errorf("empty patch: err = %T, want a ValidationError", err)
	}
	for _, patch := range []food.OwnRecipePatch{
		{Title: ptrStr("  ")},
		{Servings: ptrInt(0)},
		{TotalMin: ptrInt(-3)},
		{Ingredients: &[]string{}},
		{Equipment: &[]string{"microwave-unknown"}},
	} {
		if _, err := f.food.UpdateOwnRecipe(ctx, f.owner, f.space, card.ID, patch); err == nil {
			t.Errorf("patch %+v was accepted", patch)
		} else if _, ok := err.(*food.ValidationError); !ok {
			t.Errorf("patch %+v: err = %T, want a ValidationError", patch, err)
		}
	}
}

func ptrStr(s string) *string { return &s }

func TestDeleteOwnRecipeKeepsPlanEntry(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()
	card := f.createGrandma(t, f.owner)

	// The dish goes to the plan through the service (an unsafe dish needs
	// the explicit confirmation).
	if _, err := f.food.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", card.ID, ptrInt(2), nil, true, nil); err != nil {
		t.Fatalf("SetPlanSlot: %v", err)
	}
	if err := f.food.DeleteOwnRecipe(ctx, f.friend, f.space, card.ID); err != nil {
		t.Fatalf("DeleteOwnRecipe: %v", err)
	}
	// The entry stays under the title, without the recipe.
	var recipe *string
	var title string
	var servings int
	if err := f.st.Pool().QueryRow(ctx,
		`SELECT recipe_id::text, title_snapshot, servings FROM food_plan_entries WHERE workspace_id = $1::uuid`,
		f.space).Scan(&recipe, &title, &servings); err != nil {
		t.Fatalf("plan entry is gone: %v", err)
	}
	if recipe != nil || title != "Бабушкин суп" || servings != 2 {
		t.Errorf("entry = (%v, %q, %d), want (NULL, Бабушкин суп, 2)", recipe, title, servings)
	}
	if _, err := f.food.RecipeCard(ctx, f.owner, f.space, card.ID, nil); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("card of a deleted recipe = %v, want ErrNotFound", err)
	}
	// Deleting again is not found, not a silent success.
	if err := f.food.DeleteOwnRecipe(ctx, f.owner, f.space, card.ID); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("second delete = %v, want ErrNotFound", err)
	}
}

func TestOwnRecipeNotifies(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()
	rec := &recordingNotifier{}
	svc := food.New(f.st, f.workspaces, food.WithNotifier(rec))

	card, err := svc.CreateOwnRecipe(ctx, f.owner, f.space, food.OwnRecipeInput{
		Title: "Каша", Ingredients: []string{"молоко 200 мл"}, Steps: []string{"Сварить."},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.UpdateOwnRecipe(ctx, f.owner, f.space, card.ID, food.OwnRecipePatch{Title: ptrStr("Каша молочная")}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if err := svc.DeleteOwnRecipe(ctx, f.owner, f.space, card.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	want := []string{"recipes", "recipes", "recipes"}
	if len(rec.kinds) != len(want) {
		t.Fatalf("notifies = %v, want %v", rec.kinds, want)
	}
	for i, kind := range want {
		if rec.kinds[i] != kind || rec.spaces[i] != f.space {
			t.Errorf("notify %d = (%q, %q), want (recipes, space)", i, rec.kinds[i], rec.spaces[i])
		}
	}
}

type recordingNotifier struct {
	kinds  []string
	spaces []string
}

func (n *recordingNotifier) Notify(_ context.Context, workspaceID, kind string) error {
	n.kinds = append(n.kinds, kind)
	n.spaces = append(n.spaces, workspaceID)
	return nil
}

func TestCreateOwnRecipeValidation(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()
	good := food.OwnRecipeInput{Title: "Каша", Ingredients: []string{"молоко 200 мл"}}
	bad := []food.OwnRecipeInput{
		{Ingredients: []string{"молоко 200 мл"}},
		{Title: "   ", Ingredients: []string{"молоко 200 мл"}},
		{Title: strings.Repeat("я", 201), Ingredients: []string{"молоко 200 мл"}},
		{Title: "Каша"},
		{Title: "Каша", Ingredients: []string{"", "  "}},
		{Title: "Каша", Ingredients: []string{"молоко 200 мл"}, Servings: ptrInt(0)},
		{Title: "Каша", Ingredients: []string{"молоко 200 мл"}, TotalMin: ptrInt(2000)},
		{Title: "Каша", Ingredients: []string{"молоко 200 мл"}, Equipment: []string{"unknown"}, HasEquipment: true},
	}
	for i, in := range bad {
		if _, err := f.food.CreateOwnRecipe(ctx, f.owner, f.space, in); err == nil {
			t.Errorf("input %d was accepted", i)
		} else if _, ok := err.(*food.ValidationError); !ok {
			t.Errorf("input %d: err = %T, want a ValidationError", i, err)
		}
	}
	if _, err := f.food.CreateOwnRecipe(ctx, f.owner, f.space, good); err != nil {
		t.Errorf("good input: %v", err)
	}
	// A foreign space looks unknown.
	stranger := f.user(t, "stranger3")
	other, err := f.workspaces.Create(ctx, stranger, workspace.AppFood, "Чужой")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.food.CreateOwnRecipe(ctx, stranger, other.ID, good); err != nil {
		t.Errorf("create in a fresh space: %v", err)
	}
	if _, err := f.food.CreateOwnRecipe(ctx, stranger, f.space, good); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("create in a foreign space = %v, want ErrNotFound", err)
	}
}

// TestSearchTitleWithProductWord pins the fallback of a title search whose
// word names a product: "салат" is a synonym of lettuce, but the recipe
// "Салат Оливье" has no lettuce and must still be found by its title.
func TestSearchTitleWithProductWord(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()
	f.ingredient(t, "листья салата", "produce", []string{"салат"}, nil, nil, 15, 1.4, 0.2, 2.9, 1.3)
	card, err := f.food.CreateOwnRecipe(ctx, f.owner, f.space, food.OwnRecipeInput{
		Title: "Салат Оливье классический советский", Servings: ptrInt(4),
		Ingredients: []string{"свёкла 300 г", "соль"},
	})
	if err != nil {
		t.Fatalf("CreateOwnRecipe: %v", err)
	}
	for _, q := range []string{"Салат Оливье классический советский", "оливье салат", "салат"} {
		list, err := f.food.SearchRecipes(ctx, f.owner, f.space, food.SearchFilter{Q: q})
		if err != nil {
			t.Fatalf("SearchRecipes(%q): %v", q, err)
		}
		found := false
		for _, it := range list.Items {
			found = found || it.ID == card.ID
		}
		if !found {
			t.Errorf("search %q does not find the recipe (%d items)", q, len(list.Items))
		}
	}
}
