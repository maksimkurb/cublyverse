package importer

import (
	"errors"
	"reflect"
	"testing"
)

func f64p(v float64) *float64 { return &v }

func baseRecipe() PovarenokRecipe {
	return PovarenokRecipe{
		Title:         ptr("  Борщ   с фасолью "),
		PageURL:       ptr("https://www.povarenok.ru/recipes/show/12345/"),
		Description:   ptr(" Вкусный. "),
		Views:         ptr[int64](900),
		Kroshki:       []string{"Бульоны и супы", " Борщи "},
		Ingredients:   []Ingredient{{Name: ptr("Свекла"), Count: ptr("2  шт")}, {Name: ptr("Соль")}, {Name: ptr("  "), Count: ptr("1 г")}},
		CookingTime:   ptr("90 минут"),
		PortionsCount: ptr("4"),
		CookingSteps:  []string{"Сварить бульон.", " ", "Приятного аппетита!"},
		Purposes:      []string{"На обед", "На обед"},
		Tags:          []string{"Обед"},
		NAEValue: &NAEValue{
			PerPortion: &Nutrition{Kcal: f64p(300), Protein: f64p(10), Fats: f64p(12), Carb: f64p(35)},
		},
	}
}

func TestMapPovarenokFull(t *testing.T) {
	got, err := MapPovarenok(baseRecipe(), map[string]int64{"https://www.povarenok.ru/recipes/show/12345/": 77})
	if err != nil {
		t.Fatal(err)
	}
	if got.SourceID != "12345" || got.Title != "Борщ с фасолью" || got.Description != "Вкусный." || got.Views != 900 {
		t.Errorf("identity fields: %+v", got)
	}
	if got.Likes == nil || *got.Likes != 77 {
		t.Errorf("likes = %v, want 77", got.Likes)
	}
	if want := []string{"Свекла" + AmountSeparator + "2 шт", "Соль"}; !reflect.DeepEqual(got.Ingredients, want) {
		t.Errorf("ingredients = %q, want %q", got.Ingredients, want)
	}
	if want := []string{"Сварить бульон."}; !reflect.DeepEqual(got.Steps, want) {
		t.Errorf("steps = %q, want %q", got.Steps, want)
	}
	if want := []string{"на обед", "обед"}; !reflect.DeepEqual(got.Course, want) {
		t.Errorf("course = %q, want %q", got.Course, want)
	}
	if want := []string{"Бульоны и супы", "Борщи"}; !reflect.DeepEqual(got.Rubrics, want) {
		t.Errorf("rubrics = %q, want %q", got.Rubrics, want)
	}
	if got.TotalMin == nil || *got.TotalMin != 90 || got.Servings == nil || *got.Servings != 4 {
		t.Errorf("time %v servings %v", got.TotalMin, got.Servings)
	}
	if got.Kcal == nil || *got.Kcal != 300 || *got.Carbs != 35 {
		t.Errorf("nutrition = %v %v", got.Kcal, got.Carbs)
	}
	if got.Hash == "" {
		t.Error("no hash")
	}
	again, _ := MapPovarenok(baseRecipe(), map[string]int64{"https://www.povarenok.ru/recipes/show/12345/": 77})
	if again.Hash != got.Hash {
		t.Error("the hash is not stable")
	}
	other, _ := MapPovarenok(baseRecipe(), nil)
	if other.Hash == got.Hash || other.Likes != nil {
		t.Errorf("likes must change the hash and be nil without a match: %v", other.Likes)
	}
}

func TestMapPovarenokUnparsed(t *testing.T) {
	tests := []struct {
		name   string
		edit   func(*PovarenokRecipe)
		reason string
	}{
		{"no url", func(r *PovarenokRecipe) { r.PageURL = nil }, ReasonNoID},
		{"url without an id", func(r *PovarenokRecipe) { r.PageURL = ptr("https://www.povarenok.ru/") }, ReasonNoID},
		{"blank title", func(r *PovarenokRecipe) { r.Title = ptr("   ") }, ReasonNoTitle},
		{"no ingredients", func(r *PovarenokRecipe) { r.Ingredients = nil }, ReasonNoIngredients},
		{"only nameless ingredients", func(r *PovarenokRecipe) { r.Ingredients = []Ingredient{{Count: ptr("1 г")}} }, ReasonNoIngredients},
		{"no steps", func(r *PovarenokRecipe) { r.CookingSteps = nil }, ReasonNoSteps},
		{"only a farewell", func(r *PovarenokRecipe) { r.CookingSteps = []string{"Приятного аппетита!"} }, ReasonNoSteps},
		{"only chatter", func(r *PovarenokRecipe) {
			r.CookingSteps = []string{"Они не текут, не плывут. Очень стабильные."}
		}, ReasonNoSteps},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := baseRecipe()
			tc.edit(&r)
			_, err := MapPovarenok(r, nil)
			var un *Unparsed
			if !errors.As(err, &un) || un.Reason != tc.reason {
				t.Fatalf("err = %v, want unparsed %s", err, tc.reason)
			}
		})
	}
}

func TestMapPovarenokMissingTimeAndServings(t *testing.T) {
	r := baseRecipe()
	r.CookingTime, r.PortionsCount, r.NAEValue = nil, nil, nil
	got, err := MapPovarenok(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalMin != nil || got.Servings != nil || got.Kcal != nil {
		t.Errorf("want nothing guessed, got %v %v %v", got.TotalMin, got.Servings, got.Kcal)
	}
}

func TestMapPovarenokPhotos(t *testing.T) {
	main := "https://www.povarenok.ru/images/recipes/0/1/153.jpg"
	step1 := "https://www.povarenok.ru/data/cache/2013jun/25/41/184370_57528-300x0.jpg"
	step2 := "https://www.povarenok.ru/data/cache/2013jan/24/41/184371_13167-300x0.jpg"

	r := baseRecipe() // two cleaned steps: "Сварить бульон." is one; add a second.
	r.CookingSteps = []string{"Сварить бульон.", "Подать.", "Приятного аппетита!"}
	r.MainImageURL = &main
	r.CookingStepsImagesURLs = []string{step1, step2}
	got, err := MapPovarenok(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.ImageURL == nil || *got.ImageURL != main {
		t.Errorf("image = %v, want %q", got.ImageURL, main)
	}
	if len(got.StepImages) != 2 || got.StepImages[0] != step1 || got.StepImages[1] != step2 {
		t.Errorf("step images = %q, want the two addresses in order", got.StepImages)
	}

	// Fewer photos than steps: the photos pair by raw index, the rest of
	// the steps simply have none (no all-or-nothing drop).
	r.CookingStepsImagesURLs = []string{step1}
	got, err = MapPovarenok(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{step1, ""}; !reflect.DeepEqual(got.StepImages, want) {
		t.Errorf("mismatched step images = %q, want %q", got.StepImages, want)
	}
	if got.ImageURL == nil || *got.ImageURL != main {
		t.Errorf("image = %v, want the main photo kept on a step mismatch", got.ImageURL)
	}
}

func TestMapPovarenokStepPhotoAlignment(t *testing.T) {
	p := func(n string) string { return "https://www.povarenok.ru/data/cache/x/" + n + ".jpg" }
	bad := "https://example.com/not-povarenok.jpg"
	tests := []struct {
		name       string
		steps      []string
		photos     []string
		wantSteps  []string
		wantImages []string
		wantExtras []string
	}{
		{
			name:       "farewell photo becomes an extra",
			steps:      []string{"Сварите бульон.", "Нарежьте лук.", "Приятного аппетита!"},
			photos:     []string{p("1"), p("2"), p("3")},
			wantSteps:  []string{"Сварите бульон.", "Нарежьте лук."},
			wantImages: []string{p("1"), p("2")},
			wantExtras: []string{p("3")},
		},
		{
			name:       "photo-only step is kept in order",
			steps:      []string{"Сварите бульон.", "  ", "Нарежьте лук."},
			photos:     []string{p("1"), p("2"), p("3")},
			wantSteps:  []string{"Сварите бульон.", "", "Нарежьте лук."},
			wantImages: []string{p("1"), p("2"), p("3")},
		},
		{
			name:       "empty step without a valid photo is dropped",
			steps:      []string{"Сварите бульон.", "", "Нарежьте лук."},
			photos:     []string{p("1"), bad, p("3")},
			wantSteps:  []string{"Сварите бульон.", "Нарежьте лук."},
			wantImages: []string{p("1"), p("3")},
		},
		{
			name:       "trailing photos become extras, deduped and validated",
			steps:      []string{"Сварите бульон."},
			photos:     []string{p("1"), p("2"), p("2"), bad, "", p("3")},
			wantSteps:  []string{"Сварите бульон."},
			wantImages: []string{p("1")},
			wantExtras: []string{p("2"), p("3")},
		},
		{
			name:       "fewer photos than steps pairs by index",
			steps:      []string{"Сварите бульон.", "Нарежьте лук.", "Пожарьте лук."},
			photos:     []string{p("1")},
			wantSteps:  []string{"Сварите бульон.", "Нарежьте лук.", "Пожарьте лук."},
			wantImages: []string{p("1"), "", ""},
		},
		{
			name:       "invalid step photo becomes an empty slot",
			steps:      []string{"Сварите бульон.", "Нарежьте лук."},
			photos:     []string{bad, p("2")},
			wantSteps:  []string{"Сварите бульон.", "Нарежьте лук."},
			wantImages: []string{"", p("2")},
		},
		{
			name:      "no valid photos stores no step images",
			steps:     []string{"Сварите бульон.", "Нарежьте лук."},
			photos:    []string{bad, ""},
			wantSteps: []string{"Сварите бульон.", "Нарежьте лук."},
		},
		{
			name:       "repeated extra keeps the first occurrence only",
			steps:      []string{"Сварите бульон.", "Приятного аппетита!"},
			photos:     []string{p("1"), p("2"), p("2")},
			wantSteps:  []string{"Сварите бульон."},
			wantImages: []string{p("1")},
			wantExtras: []string{p("2")},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := baseRecipe()
			r.CookingSteps = tc.steps
			r.CookingStepsImagesURLs = tc.photos
			got, err := MapPovarenok(r, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Steps, tc.wantSteps) {
				t.Errorf("steps = %q, want %q", got.Steps, tc.wantSteps)
			}
			if !reflect.DeepEqual(got.StepImages, tc.wantImages) {
				t.Errorf("step images = %q, want %q", got.StepImages, tc.wantImages)
			}
			if !reflect.DeepEqual(got.ExtraImages, tc.wantExtras) {
				t.Errorf("extra images = %q, want %q", got.ExtraImages, tc.wantExtras)
			}
		})
	}
}

func TestMapPovarenokPhotoOnlyStepsAreNotARecipe(t *testing.T) {
	r := baseRecipe()
	r.CookingSteps = []string{"", "Приятного аппетита!"}
	r.CookingStepsImagesURLs = []string{
		"https://www.povarenok.ru/data/cache/x/1.jpg",
		"https://www.povarenok.ru/data/cache/x/2.jpg",
	}
	_, err := MapPovarenok(r, nil)
	var un *Unparsed
	if !errors.As(err, &un) || un.Reason != ReasonNoSteps {
		t.Fatalf("err = %v, want unparsed %s", err, ReasonNoSteps)
	}
}

func TestMapPovarenokHashChangesWithPhotos(t *testing.T) {
	p1 := "https://www.povarenok.ru/data/cache/x/1.jpg"
	p2 := "https://www.povarenok.ru/data/cache/x/2.jpg"
	base := baseRecipe()
	base.CookingSteps = []string{"Сварите бульон."}

	withStep := base
	withStep.CookingStepsImagesURLs = []string{p1}
	gotStep, err := MapPovarenok(withStep, nil)
	if err != nil {
		t.Fatal(err)
	}

	withExtra := base
	withExtra.CookingStepsImagesURLs = []string{p1, p2}
	gotExtra, err := MapPovarenok(withExtra, nil)
	if err != nil {
		t.Fatal(err)
	}
	if gotExtra.Hash == gotStep.Hash {
		t.Error("hash must change when only the extra photos change")
	}

	without := base
	gotNone, err := MapPovarenok(without, nil)
	if err != nil {
		t.Fatal(err)
	}
	if gotNone.Hash == gotStep.Hash {
		t.Error("hash must change when only a step photo appears")
	}
}

func TestMapPovarenokPhotoRejected(t *testing.T) {
	for _, raw := range []string{
		"", "http://www.povarenok.ru/images/1.jpg", // wrong scheme
		"https://example.com/borsch.jpg", // foreign host
		"/i/sp/indilight/336.png",        // relative path from the dataset
		"https://evil-povarenok.ru/x.jpg",
		"::::",
	} {
		r := baseRecipe()
		r.MainImageURL = &raw
		got, err := MapPovarenok(r, nil)
		if err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		if got.ImageURL != nil {
			t.Errorf("%q: image = %q, want nil", raw, *got.ImageURL)
		}
	}

	// A rejected step address becomes an empty slot, keeping the positions.
	r := baseRecipe()
	r.CookingSteps = []string{"Сварить бульон.", "Подать."}
	ok := "https://www.povarenok.ru/data/cache/2013jun/25/41/184370_57528-300x0.jpg"
	bad := "https://example.com/step.jpg"
	r.CookingStepsImagesURLs = []string{ok, bad}
	got, err := MapPovarenok(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.StepImages) != 2 || got.StepImages[0] != ok || got.StepImages[1] != "" {
		t.Errorf("step images = %q, want the good address and an empty slot", got.StepImages)
	}
}

func TestIsMeaningfulStep(t *testing.T) {
	tests := []struct {
		step string
		want bool
	}{
		// Chatter and praise without an action, a number or a marker drop.
		{"Они не текут, не плывут. Очень стабильные.", false},
		{"А какой запах на кухне...", false},
		{"А это с двойным сыром", false},
		{"Получилось очень вкусно и красиво!", false},
		{"Обязательно приготовьте, не пожалеете!", false},
		{"Смотрите, какие румяные!", false},
		// Real instructions keep: listed stems.
		{"Тесто должно настояться 10 минут", true},
		{"Накройте крышкой", true},
		{"Подавайте со сметаной", true},
		{"Сварите бульон.", true},
		{"Обжарьте лук до золотистости.", true},
		{"Хорошо перемешайте и оставьте на столе.", true},
		// Numeric fragments keep even with unlisted verbs.
		{"180 градусов, 25 минут", true},
		{"Дайте постоять 5 минут", true},
		{"Выпекайте при 200°C", true},
		// Spelled time/temperature markers keep without a digit.
		{"Оставьте через час в покое", true},
	}
	for _, tc := range tests {
		if got := isMeaningfulStep(tc.step); got != tc.want {
			t.Errorf("isMeaningfulStep(%q) = %v, want %v", tc.step, got, tc.want)
		}
	}
}

func TestIsCloserStep(t *testing.T) {
	for _, s := range []string{
		"Приятного аппетита!",
		"Приятной готовки!",
		"Надеюсь, вам понравился рецепт",
		"Объедение!",
		"Готовьте с удовольствием!",
		"Bon appetit",
	} {
		if !isCloserStep(s) {
			t.Errorf("isCloserStep(%q) = false, want true", s)
		}
	}
	// A closer drops even with a verb and a number (checked before meaning).
	steps, _, _, _ := alignSteps([]string{"Варите 15 минут. Готовьте с удовольствием!"}, nil)
	if len(steps) != 0 {
		t.Errorf("closer with verb/number kept: %q", steps)
	}
}

func TestAlignStepsDropsChatterAndKeepsPhotos(t *testing.T) {
	p1 := "https://www.povarenok.ru/data/cache/1.jpg"
	p2 := "https://www.povarenok.ru/data/cache/2.jpg"
	p3 := "https://www.povarenok.ru/data/cache/3.jpg"
	raw := []string{
		"Сварите бульон.",
		"Они не текут, не плывут. Очень стабильные.",
		"Подавайте со сметаной.",
		"Приятного аппетита!",
	}
	steps, images, extras, _ := alignSteps(raw, []string{p1, p2, p3})
	if want := []string{"Сварите бульон.", "Подавайте со сметаной."}; !reflect.DeepEqual(steps, want) {
		t.Errorf("steps = %q, want %q", steps, want)
	}
	// Photos pair to the raw steps by index; the chatter step's photo
	// moves to extras, kept steps keep theirs.
	if want := []string{p1, p3}; !reflect.DeepEqual(images, want) {
		t.Errorf("step images = %q, want %q", images, want)
	}
	if want := []string{p2}; !reflect.DeepEqual(extras, want) {
		t.Errorf("extra images = %q, want %q", extras, want)
	}

	// Fewer photos than steps: kept steps simply have no photo slot filled
	// beyond the first (raw-index pairing, no all-or-nothing drop).
	steps, images, extras, _ = alignSteps(raw, []string{p1})
	if len(steps) != 2 || !reflect.DeepEqual(images, []string{p1, ""}) || extras != nil {
		t.Errorf("short photos = (%q, %q, %q), want kept steps with the first photo only", steps, images, extras)
	}

	// A recipe of pure chatter has no steps left.
	steps, _, _, _ = alignSteps([]string{"Как же аппетитно выглядит!", "Приятного аппетита!"}, nil)
	if len(steps) != 0 {
		t.Errorf("chatter-only steps = %q, want none", steps)
	}
}

func TestParseMinutes(t *testing.T) {
	tests := []struct {
		in   string
		want int32 // 0 = nil
	}{
		{"45 минут", 45}, {"1 минута", 1}, {"1 час 30 минут", 90}, {"2 ч", 120}, {"2 дня", 2880},
		{"30", 30}, {"", 0}, {"0 минут", 0}, {"минут", 0}, {"999999 минут", 0}, {"50 дней", 0},
	}
	for _, tc := range tests {
		got := parseMinutes(tc.in)
		switch {
		case tc.want == 0 && got != nil:
			t.Errorf("%q = %d, want nil", tc.in, *got)
		case tc.want != 0 && (got == nil || *got != tc.want):
			t.Errorf("%q = %v, want %d", tc.in, got, tc.want)
		}
	}
}

func TestPortionNutrition(t *testing.T) {
	n := func(k, p, f, c float64) *Nutrition { return &Nutrition{Kcal: &k, Protein: &p, Fats: &f, Carb: &c} }
	four := int32(4)
	tests := []struct {
		name     string
		in       *NAEValue
		servings *int32
		want     *float64 // kcal, nil = none
	}{
		{"none", nil, &four, nil},
		{"portion block", &NAEValue{PerPortion: n(300, 10, 12, 35)}, nil, f64p(300)},
		{"absurd portion falls back to the whole dish", &NAEValue{PerPortion: n(7340, 10, 12, 35), WholeDish: n(2000, 80, 60, 200)}, &four, f64p(500)},
		{"absurd portion, no servings", &NAEValue{PerPortion: n(7340, 10, 12, 35), WholeDish: n(2000, 80, 60, 200)}, nil, nil},
		{"whole dish only", &NAEValue{WholeDish: n(2000, 80, 60, 200)}, &four, f64p(500)},
		{"whole dish without servings", &NAEValue{WholeDish: n(2000, 80, 60, 200)}, nil, nil},
		{"whole dish still absurd per serving", &NAEValue{WholeDish: n(20000, 80, 60, 200)}, &four, nil},
		{"zero kcal", &NAEValue{PerPortion: n(0, 0, 0, 0)}, nil, nil},
		{"negative macro", &NAEValue{PerPortion: n(300, -1, 12, 35)}, nil, nil},
		{"macro over 500 g", &NAEValue{PerPortion: n(300, 10, 12, 900)}, nil, nil},
		{"incomplete block", &NAEValue{PerPortion: &Nutrition{Kcal: f64p(300)}}, nil, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			kcal, _, _, _ := portionNutrition(tc.in, tc.servings)
			switch {
			case tc.want == nil && kcal != nil:
				t.Errorf("kcal = %v, want none", *kcal)
			case tc.want != nil && (kcal == nil || *kcal != *tc.want):
				t.Errorf("kcal = %v, want %v", kcal, *tc.want)
			}
		})
	}
}
