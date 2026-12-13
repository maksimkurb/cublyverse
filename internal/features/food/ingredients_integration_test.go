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
