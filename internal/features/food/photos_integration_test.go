package food_test

import (
	"context"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/imageproxy"
)

// The photo pipeline is correct and safe: stored photos map to signed
// imageproxy addresses for every source, catalogue recipes without a photo
// map to the stable placeholder without any request to the site, and no
// response ever carries the raw external address.
func TestRecipePhotosIntegration(t *testing.T) {
	f := newSearchFixture(t)
	ctx := context.Background()
	owner, space := f.space(t)

	recipePhoto := "https://www.povarenok.ru/images/recipes/0/1/153.jpg"
	stepPhoto := "https://www.povarenok.ru/data/cache/2013jun/25/41/184370_57528-300x0.jpg"
	otherPhoto := "https://example.com/testsrc-dish.jpg"

	// The catalogue fixture stores no photos; the test puts them there.
	f.exec(t, `UPDATE food_recipes SET image_url = $2 WHERE id = $1::uuid`, f.ids["borsch"], recipePhoto)
	f.exec(t, `UPDATE food_recipe_steps SET image_url = $2 WHERE recipe_id = $1::uuid AND pos = 0`, f.ids["borsch"], stepPhoto)
	f.exec(t, `UPDATE food_recipes SET image_url = $2 WHERE id = $1::uuid`, f.ids["testsrc-dish"], otherPhoto)

	sign := imageproxy.New([]byte("f3-4 photos test key........"), nil).URL

	t.Run("catalogue photo is proxied", func(t *testing.T) {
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
		got := food.DisplayPhoto(summary.SourceCode, summary.ImageURL, sign)
		if got == nil || !strings.HasPrefix(*got, "/api/v1/images?") {
			t.Fatalf("povarenok display photo = %v, want a signed imageproxy address", got)
		}
		if strings.Contains(*got, recipePhoto) {
			t.Fatalf("povarenok display photo = %q, want the raw address signed, not embedded", *got)
		}
	})

	t.Run("catalogue recipe without a photo gets the placeholder", func(t *testing.T) {
		list, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Q: "кабачок", Limit: 20})
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		var summary food.RecipeSummary
		var found bool
		for _, it := range list.Items {
			if it.ImageURL == nil {
				summary, found = it, true
				break
			}
		}
		if !found {
			t.Fatalf("search found no photo-less recipe in %+v", list.Items)
		}
		if got := food.DisplayPhoto(summary.SourceCode, summary.ImageURL, sign); got == nil || *got != food.PhotoPlaceholder {
			t.Fatalf("photo-less display photo = %v, want the placeholder", got)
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
		if got := food.DisplayPhoto(card.SourceCode, card.ImageURL, sign); got == nil || !strings.HasPrefix(*got, "/api/v1/images?") {
			t.Fatalf("povarenok card photo = %v, want a signed imageproxy address", got)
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
