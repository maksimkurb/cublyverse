package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// The own-recipe writes map a catalogue id to 403, a foreign or missing one
// to 404, and bad values to 400.
func TestRecipeFailureStatus(t *testing.T) {
	if status, code, _ := recipeFailure(food.ErrCatalogueRecipe); status != http.StatusForbidden || code != codeForbidden {
		t.Errorf("catalogue = (%d, %q), want (403, forbidden)", status, code)
	}
	if status, _, _ := recipeFailure(workspace.ErrNotFound); status != http.StatusNotFound {
		t.Errorf("unknown = %d, want 404", status)
	}
	if status, _, _ := recipeFailure(&food.ValidationError{Message: "плохо"}); status != http.StatusBadRequest {
		t.Errorf("invalid = %d, want 400", status)
	}
	if status, _, _ := recipeFailure(errors.New("boom")); status != 0 {
		t.Errorf("foreign = %d, want 0", status)
	}
}

// stubImages signs every non-empty address and counts the calls.
type stubImages struct{ calls *int }

func (s stubImages) ServeHTTP(http.ResponseWriter, *http.Request) {}
func (s stubImages) SignedPath(path string) string                { return path + "?s=ok" }
func (s stubImages) ValidPath(path, sig string) bool              { return sig == "ok" }
func (s stubImages) URL(raw string) string {
	*s.calls++
	if raw == "" {
		return ""
	}
	return "/api/v1/images?s=signed"
}

func TestRecipeListToAPIKeepsNulls(t *testing.T) {
	share := 0.5
	list := food.RecipeList{
		Items: []food.RecipeSummary{{
			ID: "id", Title: "Борщ", Servings: 4, DishType: "soup", ProteinKind: "none",
			RatingCount: 10, Views: 100, RatingBayes: 4.5, Have: 1, HaveTotal: 2, HaveShare: &share,
			SourceCode: "povarenok", SourceName: "Поварёнок", VariantsCount: 2,
		}},
		HiddenByEquipment: 3,
		NextCursor:        "cursor",
	}
	got := (&handlers{}).recipeListToAPI(list)
	if len(got.Items) != 1 || got.HiddenByEquipment != 3 {
		t.Fatalf("list = %+v", got)
	}
	it := got.Items[0]
	if it.ImageUrl != nil || it.TotalMin != nil || it.Cuisine != nil || it.RatingValue != nil ||
		it.Likes != nil || it.Kcal != nil || it.SourceUrl != nil || it.HaveShare == nil {
		t.Fatalf("nulls = %+v", it)
	}
	// A povarenok recipe without a photo still carries the placeholder marker.
	if it.ImageProxyUrl == nil || *it.ImageProxyUrl != food.PhotoPlaceholder {
		t.Fatalf("proxy = %+v, want the placeholder", it)
	}
	if got.NextCursor == nil || *got.NextCursor != "cursor" {
		t.Fatalf("cursor = %+v", got.NextCursor)
	}
	if it.Course == nil || it.Labels == nil || it.Equipment == nil || it.MissingEquipment == nil {
		t.Fatalf("lists must be empty, not null: %+v", it)
	}
}

func TestRecipeCardToAPIHaveEnum(t *testing.T) {
	warning := "Небезопасно."
	stars := 5
	reason := "жирно"
	note := "too salty"
	card := food.RecipeCard{
		ID: "id", Title: "Борщ", Servings: 6, BaseServings: 4,
		DishType: "soup", ProteinKind: "none", RatingCount: 10, Views: 1, RatingBayes: 4,
		SourceCode: "manual", SourceName: "Свои рецепты",
		Ingredients: []food.RecipeCardIngredient{
			{Pos: 0, Raw: "свекла 450 г", Display: "450 г", Have: food.HaveYes},
			{Pos: 1, Raw: "что-то", Display: "что-то", Have: food.HaveNone},
		},
		Warning:   &warning,
		UnsafeFor: []food.UnsafeMember{{UserID: "u", DisplayName: "Аня"}},
		MyStars:   &stars, MyNeverSuggest: true, MyReason: &reason, MyNote: &note,
		Feedback: []food.MemberFeedback{{UserID: "u2", DisplayName: "Максим", Stars: &stars}},
		Favorite: true,
	}
	got := (&handlers{}).recipeCardToAPI(card)
	if len(got.Ingredients) != 2 {
		t.Fatalf("ingredients = %+v", got.Ingredients)
	}
	if got.Ingredients[0].Have != "have" || got.Ingredients[1].Have != "none" {
		t.Fatalf("have = %v %v", got.Ingredients[0].Have, got.Ingredients[1].Have)
	}
	if got.Warning == nil || len(got.UnsafeFor) != 1 {
		t.Fatalf("warning = %+v", got)
	}
	if got.MyStars == nil || *got.MyStars != 5 || !got.MyNeverSuggest ||
		got.MyReason == nil || *got.MyReason != "жирно" || got.MyNote == nil || !got.Favorite {
		t.Fatalf("own feedback = %+v", got)
	}
	if len(got.Feedback) != 1 || got.Feedback[0].UserId != "u2" ||
		got.Feedback[0].Stars == nil || *got.Feedback[0].Stars != 5 {
		t.Fatalf("member feedback = %+v", got.Feedback)
	}
}

func TestMyFeedbackToAPIKeepsNulls(t *testing.T) {
	got := myFeedbackToAPI(food.MyFeedback{})
	if got.Stars != nil || got.Reason != nil || got.Note != nil || got.NeverSuggest {
		t.Fatalf("feedback = %+v, want empty", got)
	}
	if out := foodInputOf(&gen.FoodFeedbackPut{}); out != (food.FeedbackInput{}) {
		t.Fatalf("empty body = %+v, want cleared", out)
	}
	never := true
	if out := foodInputOf(&gen.FoodFeedbackPut{NeverSuggest: &never}); !out.NeverSuggest {
		t.Fatalf("never_suggest = %+v, want kept", out)
	}
}

func TestRecipePhotosToAPI(t *testing.T) {
	photo := "https://example.com/borsch.jpg"
	stepPhoto := "https://example.com/step1.jpg"

	var calls int
	h := &handlers{deps: Deps{Images: stubImages{calls: &calls}}}

	summary := food.RecipeSummary{
		ID: "id", Title: "Борщ", Servings: 4, DishType: "soup",
		SourceCode: "manual", SourceName: "Свои рецепты", ImageURL: &photo,
	}
	got := h.recipeSummaryToAPI(summary)
	if got.ImageUrl == nil || *got.ImageUrl != photo {
		t.Fatalf("raw = %v, want the stored address", got.ImageUrl)
	}
	if got.ImageProxyUrl == nil || !strings.HasPrefix(*got.ImageProxyUrl, "/api/v1/images?") {
		t.Fatalf("proxy = %v, want a signed imageproxy address", got.ImageProxyUrl)
	}

	// Povarenok photos are signed like any other stored photo; only a
	// missing photo falls back to the placeholder without a request.
	calls = 0
	povarenok := food.RecipeSummary{
		ID: "pid", Title: "Щи", Servings: 4, DishType: "soup",
		SourceCode: "povarenok", SourceName: "Поварёнок", ImageURL: &photo,
	}
	gotPov := h.recipeSummaryToAPI(povarenok)
	if gotPov.ImageProxyUrl == nil || !strings.HasPrefix(*gotPov.ImageProxyUrl, "/api/v1/images?") {
		t.Fatalf("povarenok proxy = %v, want a signed imageproxy address", gotPov.ImageProxyUrl)
	}
	if calls != 1 {
		t.Fatalf("povarenok signed %d addresses, want 1", calls)
	}
	calls = 0
	photoLess := food.RecipeSummary{
		ID: "pid2", Title: "Щи без фото", Servings: 4, DishType: "soup",
		SourceCode: "povarenok", SourceName: "Поварёнок",
	}
	gotLess := h.recipeSummaryToAPI(photoLess)
	if gotLess.ImageProxyUrl == nil || *gotLess.ImageProxyUrl != food.PhotoPlaceholder {
		t.Fatalf("photo-less proxy = %v, want the placeholder", gotLess.ImageProxyUrl)
	}
	if calls != 0 {
		t.Fatalf("photo-less signed %d addresses, want none", calls)
	}

	// Without a proxy the client gets no address to fetch.
	naked := (&handlers{}).recipeSummaryToAPI(summary)
	if naked.ImageProxyUrl != nil {
		t.Fatalf("proxy without Images = %q, want nil", *naked.ImageProxyUrl)
	}

	extraPhoto := "https://example.com/extra1.jpg"
	card := food.RecipeCard{
		ID: "id", Title: "Борщ", Servings: 4, BaseServings: 4,
		DishType: "soup", SourceCode: "manual", SourceName: "Свои рецепты",
		ImageURL:       &photo,
		ExtraImageURLs: []string{extraPhoto, ""},
		Steps: []food.RecipeCardStep{
			{Pos: 0, Text: "Сварить.", ImageURL: &stepPhoto},
			{Pos: 1, Text: "Подать."},
		},
	}
	gotCard := h.recipeCardToAPI(card)
	if gotCard.ImageProxyUrl == nil || !strings.HasPrefix(*gotCard.ImageProxyUrl, "/api/v1/images?") {
		t.Fatalf("card proxy = %v, want a signed imageproxy address", gotCard.ImageProxyUrl)
	}
	if len(gotCard.Steps) != 2 {
		t.Fatalf("steps = %+v", gotCard.Steps)
	}
	if gotCard.Steps[0].ImageProxyUrl == nil || !strings.HasPrefix(*gotCard.Steps[0].ImageProxyUrl, "/api/v1/images?") {
		t.Fatalf("step proxy = %v, want a signed imageproxy address", gotCard.Steps[0].ImageProxyUrl)
	}
	if gotCard.Steps[1].ImageUrl != nil || gotCard.Steps[1].ImageProxyUrl != nil {
		t.Fatalf("photo-less step = %+v, want nils", gotCard.Steps[1])
	}
	// Extra article photos are signed like step photos; an unusable stored
	// address is omitted rather than served raw.
	if len(gotCard.ExtraPhotos) != 1 || !strings.HasPrefix(gotCard.ExtraPhotos[0], "/api/v1/images?") {
		t.Fatalf("extra photos = %q, want one signed address", gotCard.ExtraPhotos)
	}
	// Without a proxy no extra photo is served at all.
	if nakedCard := (&handlers{}).recipeCardToAPI(card); len(nakedCard.ExtraPhotos) != 0 {
		t.Fatalf("extra photos without Images = %q, want none", nakedCard.ExtraPhotos)
	}
}

func TestRecipeStepMarkupToAPI(t *testing.T) {
	annotated := "Всыпьте 200 г муки (всю)."
	card := food.RecipeCard{
		ID: "id", Title: "Каша", Servings: 2, BaseServings: 2,
		DishType: "main", SourceCode: "manual", SourceName: "Свои рецепты",
		Steps: []food.RecipeCardStep{
			{Pos: 0, Text: "Всыпьте 200 г муки.", Annotated: &annotated,
				Refs:   []food.StepRef{{IngredientPos: 0, Share: 1, Span: [2]int{8, 13}}},
				Timers: []food.StepTimer{{Seconds: 900, Span: [2]int{0, 5}}}},
			{Pos: 1, Text: "Подать."},
		},
	}
	got := (&handlers{}).recipeCardToAPI(card)
	if len(got.Steps) != 2 {
		t.Fatalf("steps = %+v", got.Steps)
	}
	marked, plain := got.Steps[0], got.Steps[1]
	if marked.TextAnnotated == nil || *marked.TextAnnotated != annotated {
		t.Fatalf("annotated = %+v", marked.TextAnnotated)
	}
	if len(marked.Refs) != 1 || marked.Refs[0].IngredientPos != 0 || marked.Refs[0].Share != 1 ||
		len(marked.Refs[0].Span) != 2 || marked.Refs[0].Span[0] != 8 || marked.Refs[0].Span[1] != 13 {
		t.Fatalf("refs = %+v", marked.Refs)
	}
	if len(marked.Timers) != 1 || marked.Timers[0].Seconds != 900 ||
		len(marked.Timers[0].Span) != 2 || marked.Timers[0].Span[0] != 0 || marked.Timers[0].Span[1] != 5 {
		t.Fatalf("timers = %+v", marked.Timers)
	}
	// A step without markup carries nils and empty lists.
	if plain.TextAnnotated != nil || len(plain.Refs) != 0 || len(plain.Timers) != 0 {
		t.Fatalf("plain step = %+v, want no markup", plain)
	}
}
