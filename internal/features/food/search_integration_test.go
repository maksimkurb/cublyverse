package food_test

import (
	"context"
	"slices"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// searchFixture is a catalogue of 9 recipes plus reference rows. Every test
// makes its own space, so member settings never leak between tests.
type searchFixture struct {
	*env
	svc *food.Service
	ids map[string]string
	ing map[string]string
}

func newSearchFixture(t *testing.T) *searchFixture {
	t.Helper()
	e := newEnv(t)
	e.seedReference(t)
	e.exec(t, `INSERT INTO food_sources (code, name) VALUES ('povarenok', 'Поварёнок'), ('testsrc', 'Тестовый источник')`)
	e.exec(t, `INSERT INTO food_aisles (code, name, sort) VALUES ('meat_fish', 'Мясо', 3), ('grocery', 'Бакалея', 4)`)
	e.exec(t, `INSERT INTO food_equipment (code, name, sort) VALUES
		('stove', 'Плита', 1), ('oven', 'Духовка', 2), ('blender', 'Блендер', 3),
		('mixer', 'Миксер', 4), ('multicooker', 'Мультиварка', 5)`)
	f := &searchFixture{env: e, svc: e.food, ids: map[string]string{}, ing: map[string]string{}}
	f.ingredient(t, "свекла", "produce", []string{"свёкла", "буряк"}, nil)
	f.ingredient(t, "курица", "meat_fish", []string{"курицы", "куриное филе"}, nil)
	f.ingredient(t, "кабачок", "produce", []string{"кабачка", "кабачки"}, nil)
	f.ingredient(t, "молоко", "dairy", []string{"молочный"}, []string{"milk"})
	f.ingredient(t, "соль", "grocery", []string{"соли"}, nil)
	f.ingredient(t, "мука", "grocery", []string{"муки"}, nil)
	f.ingredient(t, "яйцо", "dairy", []string{"яйца"}, []string{"eggs"})
	f.staple(t, "соль")
	// R1 Борщ: the best visible recipe, with a duplicate.
	f.recipe(t, "borsch", recipeOpts{
		Title: "Борщ", Rating: 4.8, Cuisine: str("russian"), Dish: "soup", TotalMin: pint(60),
		Labels: []string{"fiber_high"}, Fiber: pfloat(6), Equipment: []string{"stove"},
		SourceURL: str("https://example.com/borsch"),
		Lines: []recipeLine{
			{Ing: "свекла", Raw: "свекла 300 г", Qty: pfloat(300), Unit: str("g"), Grams: pfloat(300)},
			{Ing: "курица", Raw: "курица 200 г", Qty: pfloat(200), Unit: str("g"), Grams: pfloat(200)},
		},
	})
	f.recipe(t, "borsch-classic", recipeOpts{
		Title: "Борщ классический", Rating: 4.0, Cuisine: str("russian"), Dish: "soup", TotalMin: pint(70),
		Equipment: []string{"stove"}, Canonical: "borsch", SourceURL: str("https://example.com/borsch-classic"),
		Lines: []recipeLine{
			{Ing: "свекла", Raw: "свекла 350 г", Qty: pfloat(350), Unit: str("g"), Grams: pfloat(350)},
		},
	})
	// R3: кабачок + курица, the only answer to "кабачок курица".
	f.recipe(t, "zucchini-chicken", recipeOpts{
		Title: "Кабачки с курицей", Rating: 4.5, Cuisine: str("asian"), Dish: "main", TotalMin: pint(30),
		Equipment: []string{"oven"},
		Lines: []recipeLine{
			{Ing: "кабачок", Raw: "кабачок 400 г", Qty: pfloat(400), Unit: str("g"), Grams: pfloat(400)},
			{Ing: "курица", Raw: "курица 300 г", Qty: pfloat(300), Unit: str("g"), Grams: pfloat(300)},
		},
	})
	// R4: the best rating, but needs a multicooker the space has not got.
	f.recipe(t, "plov-multi", recipeOpts{
		Title: "Плов в мультиварке", Rating: 4.9, Cuisine: str("asian"), Dish: "main", TotalMin: pint(50),
		Equipment: []string{"multicooker"},
		Lines: []recipeLine{
			{Ing: "курица", Raw: "курица 500 г", Qty: pfloat(500), Unit: str("g"), Grams: pfloat(500)},
		},
	})
	// R5: milk allergen.
	f.recipe(t, "milk-porridge", recipeOpts{
		Title: "Молочная каша", Rating: 4.0, Cuisine: str("russian"), Dish: "porridge", TotalMin: pint(15),
		Equipment: []string{"stove"}, Allergens: []string{"milk"},
		Lines: []recipeLine{
			{Ing: "молоко", Raw: "молоко 500 мл", Qty: pfloat(500), Unit: str("ml"), Grams: pfloat(500)},
		},
	})
	// R6: an unrecognised ingredient.
	f.recipe(t, "mystery-soup", recipeOpts{
		Title: "Загадочный суп", Rating: 3.9, Cuisine: str("russian"), Dish: "soup",
		Equipment: []string{"stove"}, AllMatched: pbool(false),
		Lines: []recipeLine{
			{Ing: "", Raw: "что-то загадочное 100 г", Qty: pfloat(100), Unit: str("g")},
		},
	})
	// R7: кабачок without курица.
	f.recipe(t, "zucchini-spread", recipeOpts{
		Title: "Кабачковая икра", Rating: 4.2, Dish: "snack", TotalMin: pint(20),
		Equipment: []string{"stove"},
		Lines: []recipeLine{
			{Ing: "кабачок", Raw: "кабачок 500 г", Qty: pfloat(500), Unit: str("g"), Grams: pfloat(500)},
		},
	})
	// R8: unsafe main version with a safe duplicate.
	f.recipe(t, "pancakes", recipeOpts{
		Title: "Оладьи", Rating: 3.8, Cuisine: str("asian"), Dish: "breakfast", TotalMin: pint(25),
		Equipment: []string{"stove"}, Allergens: []string{"milk"},
		Lines: []recipeLine{
			{Ing: "молоко", Raw: "молоко 200 мл", Qty: pfloat(200), Unit: str("ml"), Grams: pfloat(200)},
			{Ing: "мука", Raw: "мука 300 г", Qty: pfloat(300), Unit: str("g"), Grams: pfloat(300)},
			{Ing: "яйцо", Raw: "яйцо 2 шт", Qty: pfloat(2), Unit: str("pcs"), Grams: pfloat(120)},
		},
	})
	f.recipe(t, "pancakes-water", recipeOpts{
		Title: "Оладьи на воде", Rating: 3.5, Cuisine: str("asian"), Dish: "breakfast", TotalMin: pint(25),
		Equipment: []string{"stove"}, Canonical: "pancakes",
		Lines: []recipeLine{
			{Ing: "мука", Raw: "мука 300 г", Qty: pfloat(300), Unit: str("g"), Grams: pfloat(300)},
			{Ing: "яйцо", Raw: "яйцо 2 шт", Qty: pfloat(2), Unit: str("pcs"), Grams: pfloat(120)},
		},
	})
	// R10: a recipe of a source the card test switches off.
	f.recipe(t, "testsrc-dish", recipeOpts{
		Title: "Тестовое блюдо", Rating: 3.0, Dish: "main", Source: "testsrc",
		Equipment: []string{"stove"},
		Lines: []recipeLine{
			{Ing: "мука", Raw: "мука 100 г", Qty: pfloat(100), Unit: str("g"), Grams: pfloat(100)},
		},
	})
	return f
}

type recipeLine struct {
	Ing    string
	Raw    string
	Qty    *float64
	Unit   *string
	Grams  *float64
	IsMain bool
}

type recipeOpts struct {
	Title      string
	Rating     float64
	Views      int64
	Cuisine    *string
	Dish       string
	TotalMin   *int
	Labels     []string
	Fiber      *float64
	Equipment  []string
	Source     string
	SourceURL  *string
	Allergens  []string
	AllMatched *bool
	Canonical  string
	Lines      []recipeLine
}

func str(s string) *string      { return &s }
func pint(n int) *int           { return &n }
func pfloat(n float64) *float64 { return &n }
func pbool(b bool) *bool        { return &b }

func (f *searchFixture) ingredient(t *testing.T, name, aisle string, synonyms, allergens []string) {
	t.Helper()
	var id string
	syns := append([]string{name}, synonyms...)
	if allergens == nil {
		allergens = []string{}
	}
	if err := f.st.Pool().QueryRow(context.Background(),
		`INSERT INTO food_ingredients (name, synonyms, aisle, allergens, ml_grams) VALUES ($1, $2, $3, $4, 1) RETURNING id::text`,
		name, syns, aisle, allergens).Scan(&id); err != nil {
		t.Fatalf("insert ingredient %s: %v", name, err)
	}
	f.ing[name] = id
}

func (f *searchFixture) staple(t *testing.T, name string) {
	t.Helper()
	f.exec(t, `UPDATE food_ingredients SET staple = true WHERE id = $1::uuid`, f.ing[name])
}

func (f *searchFixture) recipe(t *testing.T, key string, o recipeOpts) {
	t.Helper()
	ctx := context.Background()
	source := o.Source
	if source == "" {
		source = "povarenok"
	}
	matched := true
	if o.AllMatched != nil {
		matched = *o.AllMatched
	}
	var cuisine any
	if o.Cuisine != nil {
		cuisine = *o.Cuisine
	}
	var totalMin any
	if o.TotalMin != nil {
		totalMin = *o.TotalMin
	}
	var fiber any
	if o.Fiber != nil {
		fiber = *o.Fiber
	}
	var id string
	if err := f.st.Pool().QueryRow(ctx,
		`INSERT INTO food_recipes (source, source_id, title, servings, cuisine, dish_type, total_min, labels, fiber, rating_bayes, rating_count, views, allergens, all_matched, source_url)
		 VALUES ($1, $2, $3, 4, $4, $5, $6, $7, $8, $9, 10, $10, $11, $12, $13) RETURNING id::text`,
		source, key, o.Title, cuisine, o.Dish, totalMin, orEmptyStr(o.Labels), fiber, o.Rating, o.Views, orEmptyStr(o.Allergens), matched, o.SourceURL).Scan(&id); err != nil {
		t.Fatalf("insert recipe %s: %v", key, err)
	}
	f.ids[key] = id
	for i, l := range o.Lines {
		var ing any
		if l.Ing != "" {
			ing = f.ing[l.Ing]
		}
		f.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw, qty, unit, grams)
			VALUES ($1::uuid, $2, $3::uuid, $4, $5, $6, $7)`, id, i, ing, l.Raw, l.Qty, l.Unit, l.Grams)
	}
	f.exec(t, `INSERT INTO food_recipe_steps (recipe_id, pos, text) VALUES ($1::uuid, 0, 'Шаг один.')`, id)
	for _, code := range o.Equipment {
		f.exec(t, `INSERT INTO food_recipe_equipment (recipe_id, equipment_code) VALUES ($1::uuid, $2)`, id, code)
	}
	if o.Canonical != "" {
		f.exec(t, `UPDATE food_recipes SET canonical_id = $1::uuid, dedupe_key = 'k-' || $2 WHERE id = $3::uuid`, f.ids[o.Canonical], key, id)
	} else {
		f.exec(t, `UPDATE food_recipes SET dedupe_key = 'k-' || $1 WHERE id = $2::uuid`, key, id)
	}
}

func orEmptyStr(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func (f *searchFixture) space(t *testing.T, members ...string) (owner, space string) {
	t.Helper()
	ctx := context.Background()
	owner = f.user(t, "owner-"+uniq(t))
	spaceID, err := f.workspaces.Create(ctx, owner, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	for i, m := range members {
		u := f.user(t, m+"-"+uniq(t))
		if err := f.workspaces.AddMember(ctx, owner, spaceID.ID, u); err != nil {
			t.Fatal(err)
		}
		_ = i
	}
	return owner, spaceID.ID
}

var uniqN int

func uniq(t testing.TB) string {
	t.Helper()
	uniqN++
	return string(rune('a'+uniqN%26)) + string(rune('0'+uniqN/26%10)) + string(rune('0'+uniqN/100%10))
}

func searchIDs(list food.RecipeList) []string {
	out := make([]string, 0, len(list.Items))
	for _, it := range list.Items {
		out = append(out, it.ID)
	}
	return out
}

func titles(list food.RecipeList) []string {
	out := make([]string, 0, len(list.Items))
	for _, it := range list.Items {
		out = append(out, it.Title)
	}
	return out
}

func TestSearchSynonymsAndMultiIngredient(t *testing.T) {
	f := newSearchFixture(t)
	ctx := context.Background()
	owner, space := f.space(t)
	queries := []string{"свекла", "свёкла", "буряк", "СВЕКЛА"}
	var first []string
	for _, q := range queries {
		list, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Q: q, Limit: 20})
		if err != nil {
			t.Fatalf("search %q: %v", q, err)
		}
		got := titles(list)
		if first == nil {
			first = got
		} else if !slices.Equal(got, first) {
			t.Fatalf("search %q = %v, want %v (as for свекла)", q, got, first)
		}
	}
	if !slices.Contains(first, "Борщ") {
		t.Fatalf("synonym search = %v, want Борщ inside", first)
	}
	// Several products: only recipes with all of them.
	list, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Q: "кабачок курица", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(list); !slices.Equal(got, []string{"Кабачки с курицей"}) {
		t.Fatalf("multi-ingredient = %v, want only Кабачки с курицей", got)
	}
}

func TestSearchFiltersOrderingAndCursor(t *testing.T) {
	f := newSearchFixture(t)
	ctx := context.Background()
	owner, space := f.space(t)

	full, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	// Default order is rating_bayes; the multicooker recipe is hidden.
	wantOrder := []string{"Борщ", "Кабачки с курицей", "Кабачковая икра", "Молочная каша", "Загадочный суп", "Оладьи", "Тестовое блюдо"}
	if got := titles(full); !slices.Equal(got, wantOrder) {
		t.Fatalf("order = %v, want %v", got, wantOrder)
	}
	if full.HiddenByEquipment != 1 || !full.HasHiddenEquipment {
		t.Fatalf("hidden = %d, want 1 (the multicooker recipe)", full.HiddenByEquipment)
	}

	// Cursor pages agree with the full fetch and do not overlap.
	var paged []string
	var cursor string
	for {
		page, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		paged = append(paged, titles(page)...)
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if !slices.Equal(paged, wantOrder) {
		t.Fatalf("paged = %v, want %v", paged, wantOrder)
	}

	// Filters.
	cases := []struct {
		name   string
		filter food.SearchFilter
		want   []string
	}{
		{"cuisine", food.SearchFilter{Cuisine: "russian", Limit: 20}, []string{"Борщ", "Молочная каша", "Загадочный суп"}},
		{"max min", food.SearchFilter{MaxMin: pint(30), Limit: 20}, []string{"Кабачки с курицей", "Кабачковая икра", "Молочная каша", "Оладьи"}},
		{"labels", food.SearchFilter{Labels: []string{"fiber_high"}, Limit: 20}, []string{"Борщ"}},
		{"meal lunch", food.SearchFilter{Meal: "lunch", Limit: 20}, []string{"Борщ", "Кабачки с курицей", "Загадочный суп", "Тестовое блюдо"}},
		// Breakfast: no выпечка and no non-sandwich закуски (Кабачковая икра
		// is a snack dish, not a sandwich, so it drops out).
		{"meal breakfast", food.SearchFilter{Meal: "breakfast", Limit: 20}, []string{"Молочная каша", "Оладьи"}},
		{"query and meal", food.SearchFilter{Q: "кабачок", Meal: "lunch", Limit: 20}, []string{"Кабачки с курицей"}},
	}
	for _, tc := range cases {
		list, err := f.svc.SearchRecipes(ctx, owner, space, tc.filter)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := titles(list); !slices.Equal(got, tc.want) {
			t.Errorf("%s = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestSearchViewTieBreak(t *testing.T) {
	f := newSearchFixture(t)
	ctx := context.Background()
	owner, space := f.space(t)
	f.recipe(t, "views-high", recipeOpts{
		Title: "Вью популярный", Rating: 4.6, Views: 5000, Dish: "main",
		Equipment: []string{"stove"},
		Lines:     []recipeLine{{Ing: "мука", Raw: "мука 100 г", Qty: pfloat(100), Unit: str("g"), Grams: pfloat(100)}},
	})
	f.recipe(t, "views-low", recipeOpts{
		Title: "Вью тихий", Rating: 4.6, Views: 500, Dish: "main",
		Equipment: []string{"stove"},
		Lines:     []recipeLine{{Ing: "мука", Raw: "мука 100 г", Qty: pfloat(100), Unit: str("g"), Grams: pfloat(100)}},
	})
	// Without q the order is (rating_bayes, views, id): more views first.
	full, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	got := titles(full)
	hi, lo := slices.Index(got, "Вью популярный"), slices.Index(got, "Вью тихий")
	if hi < 0 || lo < 0 || hi > lo {
		t.Fatalf("rating order = %v, want popular before quiet", got)
	}
	// With q the equal scores break by views too, and the one-per-page cursor
	// visits both exactly once.
	first, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Q: "вью", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Q: "вью", Limit: 1, Cursor: first.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if got := append(titles(first), titles(second)...); !slices.Equal(got, []string{"Вью популярный", "Вью тихий"}) {
		t.Fatalf("text pages = %v, want popular then quiet", got)
	}
	if second.NextCursor != "" {
		third, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Q: "вью", Limit: 1, Cursor: second.NextCursor})
		if err != nil {
			t.Fatal(err)
		}
		if len(third.Items) != 0 {
			t.Fatalf("third page = %v, want empty", titles(third))
		}
	}
}

func TestSearchHaveMin(t *testing.T) {
	f := newSearchFixture(t)
	ctx := context.Background()
	owner, space := f.space(t)
	if _, err := f.svc.AddPantryItem(ctx, owner, space, food.PantryInput{Name: "свекла", Qty: pfloat(500), Unit: "g"}); err != nil {
		t.Fatal(err)
	}
	half := 0.5
	list, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{HaveMin: &half, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(list); !slices.Equal(got, []string{"Борщ"}) {
		t.Fatalf("have_min = %v, want only Борщ (half at home)", got)
	}
}

func TestSearchEquipmentHiding(t *testing.T) {
	f := newSearchFixture(t)
	ctx := context.Background()
	owner, space := f.space(t)
	list, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(titles(list), "Плов в мультиварке") {
		t.Fatalf("multicooker recipe is shown: %v", titles(list))
	}
	// "Show all": the recipe is back with its missing equipment marked.
	all, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Limit: 50, ShowAllEquipment: true})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(titles(all), "Плов в мультиварке") {
		t.Fatalf("show-all = %v, want the multicooker recipe inside", titles(all))
	}
	for _, it := range all.Items {
		if it.Title == "Плов в мультиварке" && !slices.Equal(it.MissingEquipment, []string{"multicooker"}) {
			t.Fatalf("missing = %v, want [multicooker]", it.MissingEquipment)
		}
	}
	if all.HiddenByEquipment != 0 {
		t.Fatalf("show-all hidden = %d, want 0", all.HiddenByEquipment)
	}
}

func TestSearchSafetyHiding(t *testing.T) {
	f := newSearchFixture(t)
	ctx := context.Background()
	owner, space := f.space(t)
	patch := food.MemberPrefsPatch{Allergens: &[]string{"milk"}}
	if _, err := f.svc.UpdateMemberPrefs(ctx, owner, space, patch); err != nil {
		t.Fatal(err)
	}
	list, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	got := titles(list)
	for _, hidden := range []string{"Молочная каша", "Оладьи", "Загадочный суп"} {
		if slices.Contains(got, hidden) {
			t.Fatalf("allergic search shows %q: %v", hidden, got)
		}
	}
	// "Never eat" hides by id too.
	f2owner, f2space := f.space(t)
	never := food.MemberPrefsPatch{NeverIngredients: &[]string{f.ing["курица"]}}
	if _, err := f.svc.UpdateMemberPrefs(ctx, f2owner, f2space, never); err != nil {
		t.Fatal(err)
	}
	list2, err := f.svc.SearchRecipes(ctx, f2owner, f2space, food.SearchFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{"Борщ", "Кабачки с курицей", "Плов в мультиварке"} {
		if slices.Contains(titles(list2), hidden) {
			t.Fatalf("never-eat search shows %q: %v", hidden, titles(list2))
		}
	}
	// But the unsafe recipe opens by id with a warning.
	card, err := f.svc.RecipeCard(ctx, owner, space, f.ids["milk-porridge"], nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(card.UnsafeFor) != 1 || card.Warning == nil {
		t.Fatalf("card unsafe = %+v warning %v, want one member and a warning", card.UnsafeFor, card.Warning)
	}
}

func TestRecipeCard(t *testing.T) {
	f := newSearchFixture(t)
	ctx := context.Background()
	owner, space := f.space(t)
	if _, err := f.svc.AddPantryItem(ctx, owner, space, food.PantryInput{Name: "свекла", Qty: pfloat(500), Unit: "g"}); err != nil {
		t.Fatal(err)
	}
	servings := 6
	card, err := f.svc.RecipeCard(ctx, owner, space, f.ids["borsch"], &servings)
	if err != nil {
		t.Fatal(err)
	}
	if card.Servings != 6 || card.BaseServings != 4 {
		t.Fatalf("servings = %d/%d, want 6/4", card.Servings, card.BaseServings)
	}
	if len(card.Ingredients) != 2 {
		t.Fatalf("ingredients = %d, want 2", len(card.Ingredients))
	}
	beet := card.Ingredients[0]
	if beet.Qty == nil || *beet.Qty != 450 || beet.Display != "450 г" || beet.Have != food.HaveYes {
		t.Fatalf("beet = %+v, want 450 г and have", beet)
	}
	chicken := card.Ingredients[1]
	if chicken.Qty == nil || *chicken.Qty != 300 || chicken.Have != food.HaveNone {
		t.Fatalf("chicken = %+v, want 300 and none", chicken)
	}
	if card.Have != 1 || card.HaveTotal != 2 || card.HaveShare == nil || *card.HaveShare != 0.5 {
		t.Fatalf("have = %d/%d %v, want 1/2 0.5", card.Have, card.HaveTotal, card.HaveShare)
	}
	if card.VariantsCount != 1 || len(card.Variants) != 1 || card.Variants[0].Title != "Борщ классический" {
		t.Fatalf("variants = %+v, want the classic one", card.Variants)
	}
	if !slices.Equal(card.Equipment, []string{"stove"}) || len(card.MissingEquipment) != 0 {
		t.Fatalf("equipment = %v missing %v", card.Equipment, card.MissingEquipment)
	}
	if len(card.Steps) != 1 || card.SourceURL == nil || card.UnsafeFor != nil || card.Warning != nil {
		t.Fatalf("steps/url/safety = %+v", card)
	}
	// A recipe that needs a missing multicooker marks it.
	multi, err := f.svc.RecipeCard(ctx, owner, space, f.ids["plov-multi"], nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(multi.MissingEquipment, []string{"multicooker"}) {
		t.Fatalf("missing = %v, want [multicooker]", multi.MissingEquipment)
	}
	// Default servings are the space servings.
	if multi.Servings != 1 {
		t.Fatalf("default servings = %d, want 1 (one member)", multi.Servings)
	}
}

func TestRecipeCardSourceDisabled(t *testing.T) {
	f := newSearchFixture(t)
	ctx := context.Background()
	owner, space := f.space(t)
	if _, err := f.svc.RecipeCard(ctx, owner, space, f.ids["testsrc-dish"], nil); err != nil {
		t.Fatal(err)
	}
	if _, err := importer.SetSourceEnabled(ctx, f.st, food.LockClassFood, "testsrc", false); err != nil {
		t.Fatal(err)
	}
	card, err := f.svc.RecipeCard(ctx, owner, space, f.ids["testsrc-dish"], nil)
	if err != nil {
		t.Fatal(err)
	}
	if !card.SourceDisabled || card.SourceNote == nil || card.Warning == nil {
		t.Fatalf("disabled = %+v, want a note and a warning", card)
	}
	list, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(titles(list), "Тестовое блюдо") {
		t.Fatalf("disabled source is searched: %v", titles(list))
	}
}

func TestSearchFavoritesOnlyAndRatedByMe(t *testing.T) {
	f := newSearchFixture(t)
	ctx := context.Background()
	owner, space := f.space(t)
	borsch := f.ids["borsch"]
	zucchini := f.ids["zucchini-chicken"]
	spread := f.ids["zucchini-spread"]

	other := f.user(t, "search-other")
	if err := f.workspaces.AddMember(ctx, owner, space, other); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SetFavorite(ctx, owner, space, borsch); err != nil {
		t.Fatal(err)
	}
	five := 5
	if _, err := f.svc.SetFeedback(ctx, owner, space, zucchini, food.FeedbackInput{Stars: &five}); err != nil {
		t.Fatal(err)
	}
	// The other member rated the spread: rated_by_me must not count it for
	// the owner, and a never-suggest-only row has no stars either.
	if _, err := f.svc.SetFeedback(ctx, other, space, spread, food.FeedbackInput{Stars: &five}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SetFavorite(ctx, owner, space, spread); err != nil {
		t.Fatal(err)
	}

	list, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{FavoritesOnly: true, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(list); !slices.Contains(got, "Борщ") || !slices.Contains(got, "Кабачковая икра") || slices.Contains(got, "Кабачки с курицей") {
		t.Fatalf("favorites_only titles = %v, want Борщ + Кабачковая икра only", got)
	}

	list, err = f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{RatedByMe: true, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(list); len(got) != 1 || got[0] != "Кабачки с курицей" {
		t.Fatalf("rated_by_me titles = %v, want only the owner's rated dish", got)
	}

	// The other member sees their own rated dish instead.
	list, err = f.svc.SearchRecipes(ctx, other, space, food.SearchFilter{RatedByMe: true, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(list); len(got) != 1 || got[0] != "Кабачковая икра" {
		t.Fatalf("other rated_by_me titles = %v, want only Кабачковая икра", got)
	}
}

func TestSearchMineKeepsOnlySpaceRecipes(t *testing.T) {
	f := newSearchFixture(t)
	ctx := context.Background()
	owner, space := f.space(t)
	f.exec(t, `INSERT INTO food_recipes (workspace_id, source, source_id, title, servings, dish_type)
		VALUES ($1::uuid, 'manual', 'mine-1', 'Свой суп', 2, 'soup')`, space)
	list, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Mine: true, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(list); len(got) != 1 || got[0] != "Свой суп" {
		t.Fatalf("mine titles = %v, want only the space recipe", got)
	}
	all, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(titles(all), "Свой суп") || !slices.Contains(titles(all), "Борщ") {
		t.Fatalf("all titles = %v, want both the catalogue and the space recipe", titles(all))
	}
}

func TestSearchRandomOrder(t *testing.T) {
	f := newSearchFixture(t)
	ctx := context.Background()
	owner, space := f.space(t)

	full, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	wantSet := titles(full)
	slices.Sort(wantSet)

	seed := seed64(42)
	first, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Sort: "random", Seed: seed, Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 3 || first.NextCursor == "" {
		t.Fatalf("random page 1 = %d items, cursor %q, want a full page with a cursor", len(first.Items), first.NextCursor)
	}
	// The same seed and filters give the same shuffle.
	again, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Sort: "random", Seed: seed, Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(titles(first), titles(again)) {
		t.Fatalf("same seed = %v, want %v", titles(again), titles(first))
	}
	// The cursor carries the seed and the offset: the next pages continue
	// the same shuffle without repeats and cover the whole filtered set.
	paged := titles(first)
	cursor := first.NextCursor
	for cursor != "" {
		page, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Sort: "random", Limit: 3, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		paged = append(paged, titles(page)...)
		cursor = page.NextCursor
	}
	if len(paged) != len(setOf(paged)) {
		t.Fatalf("random pages repeat dishes: %v", paged)
	}
	gotSet := append([]string{}, paged...)
	slices.Sort(gotSet)
	if !slices.Equal(gotSet, wantSet) {
		t.Fatalf("random set = %v, want %v (all filters, shuffled)", gotSet, wantSet)
	}

	// Filters still apply inside the shuffle.
	lunch, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Sort: "random", Seed: seed64(9), Meal: "lunch", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if got := sortedTitles(lunch); !slices.Equal(got, []string{"Борщ", "Загадочный суп", "Кабачки с курицей", "Тестовое блюдо"}) {
		t.Fatalf("random lunch = %v, want the lunch pool only", got)
	}

	// An unknown sort is invalid.
	if _, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Sort: "newest"}); err == nil {
		t.Fatal("unknown sort = nil error, want invalid")
	}
}

func setOf(in []string) map[string]bool {
	out := make(map[string]bool, len(in))
	for _, s := range in {
		out[s] = true
	}
	return out
}

func sortedTitles(list food.RecipeList) []string {
	out := titles(list)
	slices.Sort(out)
	return out
}

func TestSearchForeignSpace(t *testing.T) {
	f := newSearchFixture(t)
	ctx := context.Background()
	owner, space := f.space(t)
	stranger := f.user(t, "stranger")
	if _, err := f.svc.SearchRecipes(ctx, stranger, space, food.SearchFilter{}); !isNotFound(err) {
		t.Fatalf("foreign search = %v, want not found", err)
	}
	if _, err := f.svc.RecipeCard(ctx, stranger, space, f.ids["borsch"], nil); !isNotFound(err) {
		t.Fatalf("foreign card = %v, want not found", err)
	}
	if _, err := f.svc.SearchRecipes(ctx, owner, space, food.SearchFilter{Cursor: "nope"}); err == nil {
		t.Fatalf("bad cursor: want an error")
	}
	_ = owner
}

func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	for err != nil {
		if err == workspace.ErrNotFound {
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			// errors.Unwrap fallback
			return false
		}
		err = u.Unwrap()
	}
	return false
}
