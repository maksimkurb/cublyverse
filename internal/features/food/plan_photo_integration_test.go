package food_test

import (
	"context"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
)

// photoFixture is a plan space where the service signs dish photos, so the
// entries and the alternatives carry what the tiles show.
type photoFixture struct {
	*planFixture
	signed *food.Service
}

func newPhotoFixture(t *testing.T) *photoFixture {
	t.Helper()
	f := newPlanFixture(t)
	signed := food.New(f.st, f.workspaces, food.WithNotifier(f.notify),
		food.WithPhotoSign(func(raw string) string { return "signed:" + raw }))
	return &photoFixture{planFixture: f, signed: signed}
}

func strptr(s string) *string { return &s }

func (f *photoFixture) recipeWithPhoto(t *testing.T, key, source string, imageURL *string, protein string, rating float64, views int64) {
	t.Helper()
	f.exec(t, `INSERT INTO food_sources (code, name) VALUES ($1, $2) ON CONFLICT (code) DO NOTHING`, source, source)
	var id string
	if err := f.st.Pool().QueryRow(context.Background(),
		`INSERT INTO food_recipes (source, source_id, title, servings, dish_type, protein_kind, labels, rating_bayes, rating_count, views, image_url, allergens, all_matched)
		 VALUES ($1, $2, $3, 4, 'main', $4, '{}', $5, 10, $6, $7, '{}', true) RETURNING id::text`,
		source, key, "Блюдо "+key, protein, rating, views, imageURL).Scan(&id); err != nil {
		t.Fatalf("insert recipe %s: %v", key, err)
	}
	f.recipes[key] = id
	f.exec(t, `INSERT INTO food_recipe_steps (recipe_id, pos, text) VALUES ($1::uuid, 0, 'Шаг один.')`, id)
}

func TestPlanEntryPhotoSigned(t *testing.T) {
	f := newPhotoFixture(t)
	ctx := context.Background()
	f.recipeWithPhoto(t, "r1", "manual", strptr("http://img/1.jpg"), "none", 4.0, 100)

	entry, err := f.signed.SetPlanSlot(ctx, f.owner, f.space, "2026-12-14", "dinner", f.recipes["r1"], nil, nil, false, nil)
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if entry.Photo == nil || *entry.Photo != "signed:http://img/1.jpg" {
		t.Errorf("entry.Photo = %v, want the signed address", entry.Photo)
	}
	week, err := f.signed.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("week: %v", err)
	}
	if len(week.Entries) != 1 || week.Entries[0].Photo == nil || *week.Entries[0].Photo != "signed:http://img/1.jpg" {
		t.Errorf("week entries = %+v, want the signed photo", week.Entries)
	}
}

func TestPlanEntryPhotoPlaceholder(t *testing.T) {
	f := newPhotoFixture(t)
	ctx := context.Background()
	// A catalogue recipe without a stored photo carries the placeholder even
	// when the service signs nothing; with a stored photo and a signer the
	// entry carries the signed address.
	f.recipeWithPhoto(t, "r2", "povarenok", nil, "none", 4.0, 100)
	f.recipeWithPhoto(t, "r3", "povarenok", strptr("http://img/3.jpg"), "none", 4.0, 100)

	entry, err := f.svc.SetPlanSlot(ctx, f.owner, f.space, "2026-12-15", "dinner", f.recipes["r2"], nil, nil, false, nil)
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if entry.Photo == nil || *entry.Photo != food.PhotoPlaceholder {
		t.Errorf("entry.Photo = %v, want the placeholder", entry.Photo)
	}
	signed, err := f.signed.SetPlanSlot(ctx, f.owner, f.space, "2026-12-16", "dinner", f.recipes["r3"], nil, nil, false, nil)
	if err != nil {
		t.Fatalf("put signed: %v", err)
	}
	if signed.Photo == nil || *signed.Photo != "signed:http://img/3.jpg" {
		t.Errorf("signed.Photo = %v, want the signed address", signed.Photo)
	}
}

func TestSlotAlternativesPhotos(t *testing.T) {
	f := newPhotoFixture(t)
	ctx := context.Background()
	// Hide the seeded recipes: with the seed jitter drawn from random recipe
	// ids they could take an alternatives slot from alt1/alt2 at random.
	// The two test recipes pass the hard filters (no equipment rows, matched).
	f.recipeWithPhoto(t, "alt1", "manual", strptr("http://img/alt1.jpg"), "chicken", 5.0, 500)
	f.recipeWithPhoto(t, "alt2", "povarenok", nil, "turkey", 4.9, 400)
	f.exec(t, `UPDATE food_recipes SET hidden_at = CURRENT_TIMESTAMP WHERE source = 'manual' AND source_id NOT IN ('alt1', 'alt2')`)
	dinnerDays := [][]string{{"dinner"}, {"dinner"}, {"dinner"}, {"dinner"}, {"dinner"}, {"dinner"}, {"dinner"}}
	if _, err := f.signed.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{
		Meals: &food.MealsPatch{Days: &dinnerDays},
	}); err != nil {
		t.Fatalf("set meals: %v", err)
	}

	alts, err := f.signed.SlotAlternatives(ctx, f.owner, f.space, "2026-12-14", "dinner", nil)
	if err != nil {
		t.Fatalf("alternatives: %v", err)
	}
	byID := map[string]*string{}
	for i := range alts.Items {
		byID[alts.Items[i].RecipeID] = alts.Items[i].Photo
	}
	if got := byID[f.recipes["alt1"]]; got == nil || *got != "signed:http://img/alt1.jpg" {
		t.Errorf("alt1 photo = %v, want the signed address", got)
	}
	if got := byID[f.recipes["alt2"]]; got == nil || *got != food.PhotoPlaceholder {
		t.Errorf("alt2 photo = %v, want the placeholder", got)
	}
}
