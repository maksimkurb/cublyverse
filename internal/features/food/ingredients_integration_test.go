package food_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// ingredientsFixture seeds three approved ingredients with synonyms.
func ingredientsFixture(t *testing.T) *prefsFixture {
	t.Helper()
	f := newPrefsFixture(t)
	f.exec(t, `INSERT INTO food_ingredients (name, synonyms, aisle, status) VALUES
		('Свёкла', '{буряк}', 'produce', 'approved'),
		('Молоко', '{молочко}', 'dairy', 'approved'),
		('Перец чёрный', '{черный перец}', 'other', 'approved')`)
	return f
}

func ingredientID(t *testing.T, f *prefsFixture, name string) string {
	t.Helper()
	var id string
	if err := f.st.Pool().QueryRow(context.Background(),
		`SELECT id::text FROM food_ingredients WHERE name = $1`, name).Scan(&id); err != nil {
		t.Fatalf("ingredient %q: %v", name, err)
	}
	return id
}

func names(refs []food.IngredientRef) []string {
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		out = append(out, ref.Name)
	}
	return out
}

func TestSearchIngredientsFindsByPrefixFoldAndSynonym(t *testing.T) {
	f := ingredientsFixture(t)
	ctx := context.Background()

	for name, queries := range map[string][]string{
		"Свёкла": {"свек", "СВЕК", "свёкла", "буряк", "БУРЯК"},
		"Молоко": {"молоко", "молоч"},
	} {
		for _, q := range queries {
			refs, err := f.svc.SearchIngredients(ctx, f.owner, f.space, q, 20)
			if err != nil {
				t.Fatalf("SearchIngredients(%q): %v", q, err)
			}
			if !slices.Contains(names(refs), name) {
				t.Errorf("SearchIngredients(%q) = %v, want %q inside", q, names(refs), name)
			}
			if len(refs) == 0 || refs[0].ID == "" || refs[0].Aisle == "" {
				t.Errorf("SearchIngredients(%q)[0] = %+v, want id, name and aisle", q, refs)
			}
		}
	}

	// Prefix of the second word also matches.
	if refs, err := f.svc.SearchIngredients(ctx, f.owner, f.space, "черный", 20); err != nil ||
		!slices.Contains(names(refs), "Перец чёрный") {
		t.Errorf("SearchIngredients(черный) = %v (%v), want Перец чёрный", names(refs), err)
	}

	// Unknown text and the empty query return nothing without failing.
	for _, q := range []string{"", "   ", "абракадабра"} {
		if refs, err := f.svc.SearchIngredients(ctx, f.owner, f.space, q, 20); err != nil || len(refs) != 0 {
			t.Errorf("SearchIngredients(%q) = %v (%v), want empty", q, names(refs), err)
		}
	}

	// The limit bounds the page.
	if refs, err := f.svc.SearchIngredients(ctx, f.owner, f.space, "с", 1); err != nil || len(refs) != 1 {
		t.Errorf("SearchIngredients(с, 1) = %d rows (%v), want 1", len(refs), err)
	}

	// Drafts are not searchable.
	f.exec(t, `INSERT INTO food_ingredients (name, aisle, status) VALUES ('Нечто', 'other', 'draft')`)
	if refs, err := f.svc.SearchIngredients(ctx, f.owner, f.space, "нечто", 20); err != nil || len(refs) != 0 {
		t.Errorf("SearchIngredients(нечто) = %v (%v), want empty for a draft", names(refs), err)
	}
}

func TestSearchIngredientsChecksSpace(t *testing.T) {
	f := ingredientsFixture(t)
	ctx := context.Background()
	stranger := f.user(t, "stranger")
	warehouse, err := f.workspaces.Create(ctx, f.owner, workspace.AppWarehouse, "Склад")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ user, space string }{
		{stranger, f.space},
		{f.owner, warehouse.ID},
		{f.owner, "5b1f9d9e-0000-4000-8000-000000000000"},
	} {
		if _, err := f.svc.SearchIngredients(ctx, tc.user, tc.space, "свек", 20); !errors.Is(err, workspace.ErrNotFound) {
			t.Errorf("SearchIngredients(%s, %s) = %v, want ErrNotFound", tc.user, tc.space, err)
		}
	}
}

func TestMemberPrefsReturnNamesWithIDs(t *testing.T) {
	f := ingredientsFixture(t)
	ctx := context.Background()
	beet := ingredientID(t, f, "Свёкла")
	milk := ingredientID(t, f, "Молоко")

	mine, err := f.svc.UpdateMemberPrefs(ctx, f.owner, f.space, food.MemberPrefsPatch{
		NeverIngredients:   strs(beet),
		DislikeIngredients: strs(milk),
	})
	if err != nil {
		t.Fatalf("UpdateMemberPrefs: %v", err)
	}
	// Ids stay for the writers; names ride along for display.
	if !slices.Equal(mine.NeverIngredients, []string{beet}) || !slices.Equal(mine.DislikeIngredients, []string{milk}) {
		t.Fatalf("ids = %v / %v, want %q / %q", mine.NeverIngredients, mine.DislikeIngredients, beet, milk)
	}
	if !slices.Equal(names(mine.Never), []string{"Свёкла"}) || !slices.Equal(names(mine.Dislike), []string{"Молоко"}) {
		t.Fatalf("names = %v / %v, want Свёкла / Молоко", names(mine.Never), names(mine.Dislike))
	}
	if mine.Never[0].ID != beet || mine.Never[0].Aisle != "produce" {
		t.Errorf("never[0] = %+v, want id %q and aisle produce", mine.Never[0], beet)
	}

	// The reader and the shared diets agree.
	if mine, err = f.svc.MemberPrefs(ctx, f.owner, f.space); err != nil || !slices.Equal(names(mine.Never), []string{"Свёкла"}) {
		t.Errorf("MemberPrefs = %v (%v), want Свёкла", names(mine.Never), err)
	}
	diets, err := f.svc.MemberDiets(ctx, f.friend, f.space)
	if err != nil {
		t.Fatal(err)
	}
	byUser := map[string]food.MemberDiet{}
	for _, d := range diets {
		byUser[d.UserID] = d
	}
	ownerDiet := byUser[f.owner]
	if !slices.Equal(ownerDiet.NeverIngredients, []string{beet}) || !slices.Equal(names(ownerDiet.Never), []string{"Свёкла"}) {
		t.Errorf("owner diet = %+v, want beet by id and name", ownerDiet)
	}

	// Clearing the ids clears the names too.
	if mine, err = f.svc.UpdateMemberPrefs(ctx, f.owner, f.space, food.MemberPrefsPatch{NeverIngredients: strs()}); err != nil ||
		len(mine.NeverIngredients) != 0 || len(mine.Never) != 0 {
		t.Errorf("after clearing: %+v (%v), want empty", mine, err)
	}
}

// TestSearchIngredientsToleratesTypos pins the trigram fallback (rework item
// 13): one-letter substitutions still find the product.
func TestSearchIngredientsToleratesTypos(t *testing.T) {
	f := ingredientsFixture(t)
	f.exec(t, `INSERT INTO food_ingredients (name, synonyms, aisle, status) VALUES
		('Помидор', '{помидоры|томат}', 'produce', 'approved')`)
	ctx := context.Background()
	for want, q := range map[string]string{"Молоко": "молко", "Помидор": "памидор"} {
		refs, err := f.svc.SearchIngredients(ctx, f.owner, f.space, q, 20)
		if err != nil {
			t.Fatalf("SearchIngredients(%q): %v", q, err)
		}
		if !slices.Contains(names(refs), want) {
			t.Errorf("SearchIngredients(%q) = %v, want %q inside", q, names(refs), want)
		}
	}
}

// TestSearchIngredientsSuggestDefaults pins the default unit and the quick
// amount of the add forms: a seed pin wins, otherwise both derive from the
// dictionary weights and the aisle; spices get a unit and no amount.
func TestSearchIngredientsSuggestDefaults(t *testing.T) {
	f := ingredientsFixture(t)
	f.exec(t, `INSERT INTO food_aisles (code, name, sort) VALUES ('grocery', 'Бакалея', 4), ('bread', 'Хлеб', 5)`)
	f.exec(t, `INSERT INTO food_ingredients (name, synonyms, aisle, piece_grams, ml_grams, unit_grams, spicy, suggest_qty, suggest_unit, status) VALUES
		('Молоко 3,2%', '{молоко}', 'dairy', NULL, 1.03, '{}', false, 1, 'l', 'approved'),
		('Яйцо', '{яйца}', 'dairy', 55, NULL, '{}', false, NULL, NULL, 'approved'),
		('Картофель', '{картошка}', 'produce', 100, NULL, '{}', false, NULL, NULL, 'approved'),
		('Масло', '{масло сливочное}', 'dairy', NULL, NULL, '{"box": 180}', false, NULL, NULL, 'approved'),
		('Мука', '{мука}', 'grocery', NULL, 0.55, '{}', false, NULL, NULL, 'approved'),
		('Сметана', '{сметана}', 'dairy', NULL, 1.02, '{}', false, NULL, NULL, 'approved'),
		('Перец чили', '{чили}', 'grocery', NULL, NULL, '{}', true, NULL, NULL, 'approved'),
		('Шафран', '{шафран}', 'grocery', NULL, 0.4, '{}', true, NULL, 'g', 'approved'),
		('Бурак', '{бурак}', 'produce', NULL, NULL, '{}', false, NULL, NULL, 'approved')`)
	ctx := context.Background()
	byName := map[string]food.IngredientRef{}
	for _, q := range []string{"молоко", "яйцо", "картофель", "масло", "мука", "сметана", "чили", "шафран", "бурак"} {
		refs, err := f.svc.SearchIngredients(ctx, f.owner, f.space, q, 20)
		if err != nil {
			t.Fatalf("SearchIngredients(%q): %v", q, err)
		}
		for _, ref := range refs {
			if _, ok := byName[ref.Name]; !ok {
				byName[ref.Name] = ref
			}
		}
	}
	qty := func(ref food.IngredientRef) float64 {
		if ref.DefaultQty == nil {
			return -1
		}
		return *ref.DefaultQty
	}
	unit := func(ref food.IngredientRef) string {
		if ref.DefaultUnit == nil {
			return "-"
		}
		return *ref.DefaultUnit
	}
	for name, want := range map[string]struct {
		qty  float64
		unit string
	}{
		"Молоко 3,2%": {1, "l"},
		"Яйцо":        {10, "pcs"},
		"Картофель":   {1, "kg"},
		"Масло":       {1, "pcs"},
		"Мука":        {1, "kg"},
		"Сметана":     {500, "g"},
	} {
		ref, ok := byName[name]
		if !ok {
			t.Errorf("%q not found", name)
			continue
		}
		if qty(ref) != want.qty || unit(ref) != want.unit {
			t.Errorf("%s default = %v %s, want %v %s", name, qty(ref), unit(ref), want.qty, want.unit)
		}
		if len(ref.Suggestions) == 0 || ref.Suggestions[0].Qty != qty(ref) || ref.Suggestions[0].Unit != unit(ref) {
			t.Errorf("%s suggestions = %+v, want the default first", name, ref.Suggestions)
		}
	}
	for name, wantUnit := range map[string]string{"Перец чили": "g", "Шафран": "g", "Бурак": "kg"} {
		if ref, ok := byName[name]; !ok {
			t.Errorf("%q not found", name)
		} else if ref.DefaultQty != nil || unit(ref) != wantUnit || len(ref.Suggestions) != 0 {
			t.Errorf("%s default = %v %s, want only the unit %s", name, qty(ref), unit(ref), wantUnit)
		}
	}
}

// TestSearchIngredientsRanksByRecipeCount pins the suggestion order: an exact
// name, then every word-prefix match by the number of recipes, then typos by
// similarity.
func TestSearchIngredientsRanksByRecipeCount(t *testing.T) {
	f := ingredientsFixture(t)
	f.exec(t, `INSERT INTO food_ingredients (name, synonyms, aisle, status, recipe_count) VALUES
		('Салака', '{}', 'other', 'approved', 23),
		('Листья салата', '{}', 'produce', 'approved', 3300),
		('Романо', '{салат романо}', 'produce', 'approved', 100),
		('Сало', '{}', 'other', 'approved', 500),
		('Соль', '{}', 'other', 'approved', 9000),
		('Сольва', '{}', 'other', 'approved', 9999),
		('Помидор', '{помидоры,томат}', 'produce', 'approved', 10),
		('Повидло', '{}', 'other', 'approved', 8000),
		('Молочай', '{}', 'other', 'approved', 700),
		('Черемша', '{молодая черемша}', 'produce', 'approved', 7000)`)
	ctx := context.Background()
	search := func(q string) []string {
		refs, err := f.svc.SearchIngredients(ctx, f.owner, f.space, q, 20)
		if err != nil {
			t.Fatalf("SearchIngredients(%q): %v", q, err)
		}
		return names(refs)
	}

	// Any word of the name counts; a longer synonym goes after the names.
	got := search("сала")
	if want := []string{"Листья салата", "Салака", "Романо"}; len(got) < 3 || !slices.Equal(got[:3], want) {
		t.Errorf("SearchIngredients(сала) = %v, want %v first", got, want)
	}
	if got := search("мол"); len(got) < 2 || slices.Index(got, "Черемша") < slices.Index(got, "Молочай") {
		t.Errorf("SearchIngredients(мол) = %v, want Молочай before Черемша", got)
	}
	// An exact name or phrase beats a more popular prefix match.
	if got := search("соль"); len(got) < 2 || got[0] != "Соль" || got[1] != "Сольва" {
		t.Errorf("SearchIngredients(соль) = %v, want Соль, Сольва", got)
	}
	if got := search("салат романо"); len(got) == 0 || got[0] != "Романо" {
		t.Errorf("SearchIngredients(салат романо) = %v, want Романо first", got)
	}
	// A popular but unrelated product never beats a close typo match.
	if got := search("памидор"); len(got) == 0 || got[0] != "Помидор" {
		t.Errorf("SearchIngredients(памидор) = %v, want Помидор first", got)
	}
}
