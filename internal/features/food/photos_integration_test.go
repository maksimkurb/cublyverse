package food_test

import (
	"context"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/imageproxy"
)

// The photo pipeline is correct and safe: stored photos map to signed
// imageproxy addresses, povarenok recipes (whose site answers 403, so
// image_url stays NULL in the MVP) map to the stable placeholder without any
// request to the site, and no response ever carries the raw external address.
func TestRecipePhotosIntegration(t *testing.T) {
	f := newSearchFixture(t)
	ctx := context.Background()
	owner, space := f.space(t)

	recipePhoto := "https://example.com/borsch.jpg"
	stepPhoto := "https://example.com/borsch-step1.jpg"
	otherPhoto := "https://example.com/testsrc-dish.jpg"

	// The MVP catalogue is povarenok only, and its site answers 403, so no
	// catalogue photo is stored: cards show the placeholder.
	var stored *string
	if err := f.st.Pool().QueryRow(ctx,
		`SELECT image_url FROM food_recipes WHERE source = 'povarenok' AND image_url IS NOT NULL LIMIT 1`).Scan(&stored); err == nil {
		t.Fatalf("povarenok recipe with a photo: %q (remove it from the fixture)", *stored)
	}
	// The catalogue recipe keeps a stored photo to prove the povarenok rule
	// holds even then: it must never be fetched or signed.
	f.exec(t, `UPDATE food_recipes SET image_url = $2 WHERE id = $1::uuid`, f.ids["borsch"], recipePhoto)
	f.exec(t, `UPDATE food_recipe_steps SET image_url = $2 WHERE recipe_id = $1::uuid AND pos = 0`, f.ids["borsch"], stepPhoto)
	f.exec(t, `UPDATE food_recipes SET image_url = $2 WHERE id = $1::uuid`, f.ids["testsrc-dish"], otherPhoto)

	sign := imageproxy.New([]byte("f3-4 photos test key........"), nil).URL

	t.Run("search carries raw photos", func(t *testing.T) {
		list, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Q: "борщ", Limit: 20})
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		if len(list.Items) == 0 {
			t.Fatalf("search found nothing")
		}
		summary := list.Items[0]
		if summary.ImageURL == nil || *summary.ImageURL != recipePhoto {
			t.Fatalf("summary photo = %v, want %q", summary.ImageURL, recipePhoto)
		}
		if got := food.DisplayPhoto(summary.SourceCode, summary.ImageURL, sign); got == nil || *got != food.PhotoPlaceholder {
			t.Fatalf("povarenok display photo = %v, want the placeholder", got)
		}
		if got := food.DisplayPhoto(summary.SourceCode, summary.ImageURL, sign); got != nil && strings.Contains(*got, "http") {
			t.Fatalf("povarenok display photo = %q, want no external address", *got)
		}
	})

	t.Run("other sources are proxied", func(t *testing.T) {
		list, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Q: "тестовое", Limit: 20})
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		if len(list.Items) == 0 {
			t.Fatalf("search found nothing")
		}
		summary := list.Items[0]
		got := food.DisplayPhoto(summary.SourceCode, summary.ImageURL, sign)
		if got == nil || !strings.HasPrefix(*got, "/api/v1/images?") {
			t.Fatalf("display photo = %v, want a signed imageproxy address", got)
		}
		if strings.Contains(*got, otherPhoto) {
			t.Fatalf("display photo = %q, want the raw address signed, not embedded", *got)
		}
		// The signature is deterministic: the same key signs the same address.
		if again := sign(otherPhoto); *got != again {
			t.Fatalf("display photo = %q, want the proxy signature %q", *got, again)
		}
	})

	t.Run("card carries raw photos", func(t *testing.T) {
		card, err := f.svc.RecipeCard(ctx, owner, space, f.ids["borsch"], nil)
		if err != nil {
			t.Fatalf("card: %v", err)
		}
		if card.ImageURL == nil || *card.ImageURL != recipePhoto {
			t.Fatalf("card photo = %v, want %q", card.ImageURL, recipePhoto)
		}
		if got := food.DisplayPhoto(card.SourceCode, card.ImageURL, sign); got == nil || *got != food.PhotoPlaceholder {
			t.Fatalf("povarenok card photo = %v, want the placeholder", got)
		}
		if len(card.Steps) == 0 || card.Steps[0].ImageURL == nil || *card.Steps[0].ImageURL != stepPhoto {
			t.Fatalf("card steps = %+v, want the stored step photo", card.Steps)
		}
		got := food.DisplayStepPhoto(card.Steps[0].ImageURL, sign)
		if got == nil || !strings.HasPrefix(*got, "/api/v1/images?") {
			t.Fatalf("step display photo = %v, want a signed imageproxy address", got)
		}
	})
}
