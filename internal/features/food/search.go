package food

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/suggest"
	"github.com/maksimkurb/cublyverse/internal/searchtext"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Search page defaults (DESIGN §13).
const (
	// DefaultSearchLimit is the page size when the client sends no limit.
	DefaultSearchLimit = 20
	// MaxSearchLimit caps a page.
	MaxSearchLimit = 50
	// searchBatchSize is how many catalogue rows one SQL round reads while
	// the Go filters (never-eat text, have share) fill the page.
	searchBatchSize = 100
	// randomPoolSize bounds the rating-ordered pool `sort=random` shuffles:
	// one indexed page of the best matches, never a scan of the catalogue.
	randomPoolSize = 500
)

// MealDishTypes maps a meal slot to the dish types that fit it (DESIGN §4).
// It is an alias of suggest.MealDishTypes, the single source of truth shared
// with the planner and the search: for breakfast it still lists snack,
// because the SQL pool cannot tell sandwiches from the rest of «закуски» by
// dish type alone (the SQL pool narrows it by rubric/title, and the Go
// filter in the search and the planner narrows it further —
// suggest.IsSandwich). No выпечка at breakfast, no salads at lunch/dinner.
var MealDishTypes = suggest.MealDishTypes

// KnownLabels are the recipe labels of DESIGN §2.
var KnownLabels = []string{"fiber_high", "low_fat"}

// SearchFilter is the parsed GET /recipes query.
type SearchFilter struct {
	// Q is the free text; product words must all be in the recipe.
	Q string
	// allText makes every word of Q a text word, even those that name a
	// product (the fallback of an empty search, see SearchRecipes).
	allText bool
	// Cuisine is a cuisine code, empty for any.
	Cuisine string
	// MaxMin keeps recipes within the minutes; nil for any.
	MaxMin *int
	// Labels must all be on the recipe.
	Labels []string
	// Meal is a meal slot, empty for any.
	Meal string
	// DishType is one dish type code (soup, main, …), empty for any. With a
	// meal it must be one of the types fitting the meal.
	DishType string
	// IncludeIngredients / ExcludeIngredients are product names (dictionary
	// names or synonyms, or raw words): every included product must be in
	// the recipe, no excluded product may be. Applied in Go over the
	// ingredient lines, like the never-eat check.
	IncludeIngredients []string
	ExcludeIngredients []string
	// Per-portion nutrition bounds; nil is unbounded, a recipe with unknown
	// nutrition never passes a bound.
	FiberMin, FiberMax     *float64
	ProteinMin, ProteinMax *float64
	KcalMin, KcalMax       *float64
	// ShowAllEquipment shows the recipes that miss the equipment of the space
	// with their missing equipment listed. By default (false) they are hidden
	// and counted in HiddenByEquipment.
	ShowAllEquipment bool
	// HaveMin keeps recipes with at least this share at home; nil for any.
	HaveMin *float64
	// FavoritesOnly keeps only recipes in the space favorites.
	FavoritesOnly bool
	// RatedByMe keeps only recipes the caller rated with stars (a feedback
	// row of the caller with non-null stars, any value).
	RatedByMe bool
	// Mine keeps only recipes of the space itself (hand-written and imported
	// own recipes), excluding the shared catalogue.
	Mine bool
	// Sort is the order: empty keeps the default (rating without text, text
	// score with text), "random" shuffles a bounded pool of that order.
	Sort string
	// Seed is the deterministic shuffle seed of Sort "random"; nil draws a
	// fresh one (the cursor then carries it to the next pages).
	Seed *int64
	// Cursor is the opaque cursor of the previous page, empty for the first.
	Cursor string
	// Limit is the page size.
	Limit int
}

// RecipeSummary is one dish group of the search results (its main version).
type RecipeSummary struct {
	ID               string
	Title            string
	ImageURL         *string
	TotalMin         *int
	Servings         int
	Cuisine          *string
	Course           []string
	DishType         string
	ProteinKind      string
	RatingValue      *float64
	RatingCount      int
	Views            int64
	Likes            *int
	RatingBayes      float64
	Kcal             *float64
	Protein          *float64
	Fat              *float64
	Carbs            *float64
	Fiber            *float64
	FiberPartial     bool
	Labels           []string
	SourceCode       string
	SourceName       string
	SourceURL        *string
	Equipment        []string
	MissingEquipment []string
	Have             int
	HaveTotal        int
	HaveShare        *float64
	VariantsCount    int64
	// ImportStatus/ImportStep/ImportError carry the URL-import label of a
	// recipe being imported («Импорт…», «Ждёт проверки», «Не удалось»);
	// nil for a recipe that did not come from a link.
	ImportStatus *string
	ImportStep   *string
	ImportError  *string
}

// RecipeList is one page of the search.
type RecipeList struct {
	Items              []RecipeSummary
	NextCursor         string
	HiddenByEquipment  int64
	HasHiddenEquipment bool
}

// searchCursor is the keyset of the last row: the order key (rating_bayes or
// text score), the tie-break views, and the id. Kind is "r" for the rating
// order, "s" for the text-score order and "x" for the random shuffle, whose
// Value is the offset into the shuffled pool and whose Seed carries the
// shuffle to the next pages.
type searchCursor struct {
	Kind  string  `json:"k"`
	Value float64 `json:"v"`
	Views int64   `json:"w"`
	ID    string  `json:"id,omitempty"`
	Seed  int64   `json:"seed,omitempty"`
}

func encodeSearchCursor(c searchCursor) string {
	raw, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeSearchCursor(raw, wantKind string) (searchCursor, error) {
	var c searchCursor
	if raw == "" {
		return searchCursor{Kind: wantKind}, nil
	}
	parsed, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return c, invalid("Некорректный курсор.")
	}
	if err := json.Unmarshal(parsed, &c); err != nil {
		return c, invalid("Некорректный курсор.")
	}
	if c.Kind != wantKind {
		return c, invalid("Некорректный курсор.")
	}
	if wantKind == "x" {
		// The random cursor is an offset into the shuffled pool plus its
		// seed; it names no row.
		if c.Value < 0 || c.Value != float64(int64(c.Value)) {
			return c, invalid("Некорректный курсор.")
		}
		return c, nil
	}
	if c.ID == "" {
		return c, invalid("Некорректный курсор.")
	}
	if _, err := workspace.ParseID(c.ID); err != nil {
		return c, invalid("Некорректный курсор.")
	}
	return c, nil
}

// validDishType reports whether code is a known dish type (DESIGN §2).
func validDishType(code string) bool {
	switch code {
	case "soup", "stew", "main", "side", "salad", "porridge", "breakfast", "bake", "dessert", "drink", "snack", "other":
		return true
	}
	return false
}

// ingredientTerm is one include/exclude product of a criteria search: a
// dictionary id when the name resolved, otherwise the raw name matched
// against ingredient lines and the title by text.
type ingredientTerm struct {
	id    pgtype.UUID
	hasID bool
	name  string
}

// ingredientTerms carries the resolved include/exclude products.
type ingredientTerms struct {
	include []ingredientTerm
	exclude []ingredientTerm
}

// nutritionBounds carries the per-portion bounds of a criteria search.
type nutritionBounds struct {
	fiberMin, fiberMax     *float64
	proteinMin, proteinMax *float64
	kcalMin, kcalMax       *float64
}

// resolveIngredientTerms maps product names to dictionary ids where the
// recogniser knows them (whole phrases and synonyms included).
func (s *Service) resolveIngredientTerms(ctx context.Context, names []string) ([]ingredientTerm, error) {
	out := make([]ingredientTerm, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		id, ok, err := s.recognize(ctx, name)
		if err != nil {
			return nil, err
		}
		out = append(out, ingredientTerm{id: id, hasID: ok, name: name})
	}
	return out, nil
}

// termMatches reports whether the term names one ingredient line (by id, or
// by the text match against its raw line).
func termMatches(term ingredientTerm, lines []db.FoodSearchSafetyLinesRow) bool {
	for _, l := range lines {
		if term.hasID {
			if l.IngredientID.Valid && l.IngredientID == term.id {
				return true
			}
			continue
		}
		if neverInText(l.Raw, []string{term.name}) {
			return true
		}
	}
	return false
}

// withinBounds reports whether a known value passes both bounds; unknown
// nutrition never passes a bound that is set.
func withinBounds(v, min, max *float64) bool {
	if min == nil && max == nil {
		return true
	}
	if v == nil {
		return false
	}
	if min != nil && *v < *min {
		return false
	}
	if max != nil && *v > *max {
		return false
	}
	return true
}

// searchRowNutrition reads the per-portion nutrition of one search hit.
func searchRowNutrition(r searchRow, textMode bool) (kcal, protein, fiber *float64) {
	if textMode {
		return r.row.Kcal, r.row.Protein, r.row.Fiber
	}
	return r.rating.Kcal, r.rating.Protein, r.rating.Fiber
}

// dishTypesOf maps a meal slot to dish types, or rejects an unknown one.
func dishTypesOf(meal string) ([]string, error) {
	if meal == "" {
		return []string{}, nil
	}
	types, ok := MealDishTypes[meal]
	if !ok {
		return nil, invalid("Неизвестный приём пищи «%s».", meal)
	}
	return types, nil
}

// checkLabels rejects unknown label codes.
func checkLabels(labels []string) ([]string, error) {
	out := make([]string, 0, len(labels))
	for _, label := range labels {
		if !slices.Contains(KnownLabels, label) {
			return nil, invalid("Неизвестный ярлык «%s».", label)
		}
		if !slices.Contains(out, label) {
			out = append(out, label)
		}
	}
	return out, nil
}

// orEmpty turns a nil list into an empty one so ANY over it stays false
// (a NULL array would poison the comparison instead).
func orEmpty[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

// splitQuery folds the query like the catalogue index and splits it into
// words. recognised reports whether a word names a reference ingredient.
func (s *Service) splitQuery(ctx context.Context, q string) (ingredientIDs []pgtype.UUID, textPart string, err error) {
	words := strings.Fields(searchtext.Fold(q))
	if len(words) == 0 {
		return nil, "", nil
	}
	seen := map[pgtype.UUID]bool{}
	var text []string
	for _, w := range words {
		id, ok, err := s.recognize(ctx, w)
		if err != nil {
			return nil, "", err
		}
		if ok && !seen[id] {
			seen[id] = true
			ingredientIDs = append(ingredientIDs, id)
			continue
		}
		if !ok {
			text = append(text, w)
		}
	}
	return ingredientIDs, strings.Join(text, " "), nil
}

// spaceDiets loads what the search must hide: the union of allergens and
// "never eat" ingredients of every current member, plus the reference names of
// the "never eat" ingredients for the raw-line check.
func (s *Service) spaceDiets(ctx context.Context, wid pgtype.UUID) (allergens []string, neverIDs []pgtype.UUID, neverNames map[pgtype.UUID]string, err error) {
	rows, err := s.st.Queries().ListFoodMemberDiets(ctx, wid)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("list member diets: %w", err)
	}
	haveAllergen := map[string]bool{}
	seenNever := map[pgtype.UUID]bool{}
	for _, row := range rows {
		for _, a := range row.Allergens {
			haveAllergen[a] = true
		}
		for _, id := range row.NeverIngredients {
			if !seenNever[id] {
				seenNever[id] = true
				neverIDs = append(neverIDs, id)
			}
		}
	}
	for a := range haveAllergen {
		allergens = append(allergens, a)
	}
	slices.Sort(allergens)
	neverNames = map[pgtype.UUID]string{}
	if len(neverIDs) > 0 {
		names, err := s.st.Queries().FoodIngredientNamesByIDs(ctx, neverIDs)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("read never names: %w", err)
		}
		for _, n := range names {
			neverNames[n.ID] = n.Name
		}
	}
	return allergens, neverIDs, neverNames, nil
}

// SearchRecipes runs GET /recipes: one card per dish group, best first,
// unsafe recipes hidden, missing equipment hidden or marked.
//
// A word that names a product ("салат" is a synonym of lettuce) becomes a
// must-have product, so a title like "Салат Оливье" would match nothing when
// the recipe has no lettuce. When the first page is empty and some word was
// taken for a product, the search runs again with every word as text.
func (s *Service) SearchRecipes(ctx context.Context, userID, workspaceID string, f SearchFilter) (RecipeList, error) {
	var usedProducts bool
	out, err := s.searchRecipes(ctx, userID, workspaceID, f, &usedProducts)
	if err != nil || !usedProducts || len(out.Items) > 0 || f.Cursor != "" || f.allText {
		return out, err
	}
	f.allText = true
	again, err := s.searchRecipes(ctx, userID, workspaceID, f, new(bool))
	if err != nil || len(again.Items) == 0 {
		return out, err
	}
	return again, nil
}

// searchRecipes is SearchRecipes without the fallback; usedProducts tells
// whether some word of the query was taken for a product.
func (s *Service) searchRecipes(ctx context.Context, userID, workspaceID string, f SearchFilter, usedProducts *bool) (RecipeList, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return RecipeList{}, err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return RecipeList{}, workspace.ErrNotFound
	}
	callerID, err := workspace.ParseID(userID)
	if err != nil {
		return RecipeList{}, workspace.ErrNotFound
	}
	limit := f.Limit
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	if limit > MaxSearchLimit {
		limit = MaxSearchLimit
	}
	labels, err := checkLabels(f.Labels)
	if err != nil {
		return RecipeList{}, err
	}
	dishTypes, err := dishTypesOf(f.Meal)
	if err != nil {
		return RecipeList{}, err
	}
	if f.DishType != "" {
		if !validDishType(f.DishType) {
			return RecipeList{}, invalid("Неизвестный тип блюда «%s».", f.DishType)
		}
		if f.Meal != "" && !slices.Contains(dishTypes, f.DishType) {
			return RecipeList{}, invalid("Тип блюда «%s» не подходит приёму «%s».", f.DishType, f.Meal)
		}
		dishTypes = []string{f.DishType}
	}
	for _, bound := range [][2]*float64{{f.FiberMin, f.FiberMax}, {f.ProteinMin, f.ProteinMax}, {f.KcalMin, f.KcalMax}} {
		if bound[0] != nil && bound[1] != nil && *bound[0] > *bound[1] {
			return RecipeList{}, invalid("Нижняя граница больше верхней.")
		}
	}
	if f.HaveMin != nil && (*f.HaveMin < 0 || *f.HaveMin > 1) {
		return RecipeList{}, invalid("Доля «есть дома» — от 0 до 1.")
	}
	ingredientIDs, textPart, err := s.splitQuery(ctx, f.Q)
	if err != nil {
		return RecipeList{}, err
	}
	*usedProducts = len(ingredientIDs) > 0
	if f.allText {
		ingredientIDs, textPart = nil, strings.Join(strings.Fields(searchtext.Fold(f.Q)), " ")
	}
	if f.Sort != "" && f.Sort != "random" {
		return RecipeList{}, invalid("Неизвестный порядок поиска «%s».", f.Sort)
	}
	terms := ingredientTerms{}
	if len(f.IncludeIngredients) > 0 || len(f.ExcludeIngredients) > 0 {
		var err error
		terms.include, err = s.resolveIngredientTerms(ctx, f.IncludeIngredients)
		if err != nil {
			return RecipeList{}, err
		}
		terms.exclude, err = s.resolveIngredientTerms(ctx, f.ExcludeIngredients)
		if err != nil {
			return RecipeList{}, err
		}
	}
	bounds := nutritionBounds{fiberMin: f.FiberMin, fiberMax: f.FiberMax, proteinMin: f.ProteinMin, proteinMax: f.ProteinMax, kcalMin: f.KcalMin, kcalMax: f.KcalMax}
	textMode := textPart != ""
	kind := "r"
	if textMode {
		kind = "s"
	}
	if f.Sort == "random" {
		kind = "x"
	}
	cursor, err := decodeSearchCursor(f.Cursor, kind)
	if err != nil {
		return RecipeList{}, err
	}
	prefs, err := s.Prefs(ctx, userID, workspaceID)
	if err != nil {
		return RecipeList{}, err
	}
	allergens, neverIDs, neverNamesByID, err := s.spaceDiets(ctx, wid)
	if err != nil {
		return RecipeList{}, err
	}
	neverNames := make([]string, 0, len(neverNamesByID))
	for _, name := range neverNamesByID {
		neverNames = append(neverNames, name)
	}
	hasAllergy := len(allergens) > 0
	q := s.st.Queries()

	// The hidden-by-equipment count runs over the same filters once.
	var hidden int64
	if !f.ShowAllEquipment {
		if textMode {
			hidden, err = q.CountFoodRecipesMissingEquipmentByScore(ctx, db.CountFoodRecipesMissingEquipmentByScoreParams{
				WorkspaceID: wid, QueryText: textPart, Cuisine: f.Cuisine, MaxMin: maxMinParam(f.MaxMin),
				Labels: orEmpty(labels), DishTypes: orEmpty(dishTypes),
				HasAllergy: hasAllergy, Allergens: orEmpty(allergens), NeverIds: orEmpty(neverIDs),
				IngredientIds: orEmpty(ingredientIDs), Equipment: orEmpty(prefs.Equipment),
				FavoritesOnly: f.FavoritesOnly, RatedByMe: f.RatedByMe, Mine: f.Mine, CallerID: callerID,
			})
		} else {
			hidden, err = q.CountFoodRecipesMissingEquipment(ctx, db.CountFoodRecipesMissingEquipmentParams{
				WorkspaceID: wid, Cuisine: f.Cuisine, MaxMin: maxMinParam(f.MaxMin),
				Labels: orEmpty(labels), DishTypes: orEmpty(dishTypes),
				HasAllergy: hasAllergy, Allergens: orEmpty(allergens), NeverIds: orEmpty(neverIDs),
				IngredientIds: orEmpty(ingredientIDs), Equipment: orEmpty(prefs.Equipment),
				FavoritesOnly: f.FavoritesOnly, RatedByMe: f.RatedByMe, Mine: f.Mine, CallerID: callerID,
			})
		}
		if err != nil {
			return RecipeList{}, fmt.Errorf("count hidden recipes: %w", err)
		}
	}

	out := RecipeList{Items: []RecipeSummary{}, HiddenByEquipment: hidden, HasHiddenEquipment: hidden > 0}
	if f.Sort == "random" {
		return s.searchRandom(ctx, userID, workspaceID, wid, callerID, f, searchRandomInput{
			labels: labels, dishTypes: dishTypes, allergens: allergens, neverIDs: neverIDs,
			neverNames: neverNames, textMode: textMode, textPart: textPart, prefs: prefs,
			ingredientIDs: ingredientIDs, terms: terms, bounds: bounds,
			hasAllergy: hasAllergy, limit: limit, cursor: cursor, out: out,
		})
	}
	cursorPos := searchPos{Value: cursor.Value, Views: cursor.Views, ID: cursor.ID}
	var lastReturned searchPos
	var haveReturned bool
	if f.Cursor == "" {
		cursorPos.ID = ""
	}
	for len(out.Items) < limit {
		batchSize := int32(searchBatchSize)
		var rows []searchRow
		var idCursor pgtype.UUID
		if cursorPos.ID != "" {
			idCursor, _ = workspace.ParseID(cursorPos.ID)
		}
		if textMode {
			dbRows, err := q.SearchFoodRecipesByScore(ctx, db.SearchFoodRecipesByScoreParams{
				WorkspaceID: wid, QueryText: textPart, Cuisine: f.Cuisine, MaxMin: maxMinParam(f.MaxMin),
				Labels: orEmpty(labels), DishTypes: orEmpty(dishTypes),
				HasAllergy: hasAllergy, Allergens: orEmpty(allergens), NeverIds: orEmpty(neverIDs),
				IngredientIds: orEmpty(ingredientIDs), Equipment: orEmpty(prefs.Equipment),
				FavoritesOnly: f.FavoritesOnly, RatedByMe: f.RatedByMe, Mine: f.Mine, CallerID: callerID,
				RequireEquipment: !f.ShowAllEquipment,
				ScoreCursor:      float64Ptr(cursorPos.Value, f.Cursor != ""),
				ViewsCursor:      int64Ptr(cursorPos.Views, f.Cursor != ""),
				IDCursor:         idCursor,
				PageSize:         batchSize,
			})
			if err != nil {
				return RecipeList{}, fmt.Errorf("search recipes: %w", err)
			}
			for _, r := range dbRows {
				rows = append(rows, searchRow{row: r, score: r.Score})
			}
		} else {
			dbRows, err := q.SearchFoodRecipesByRating(ctx, db.SearchFoodRecipesByRatingParams{
				WorkspaceID: wid, Cuisine: f.Cuisine, MaxMin: maxMinParam(f.MaxMin),
				Labels: orEmpty(labels), DishTypes: orEmpty(dishTypes),
				HasAllergy: hasAllergy, Allergens: orEmpty(allergens), NeverIds: orEmpty(neverIDs),
				IngredientIds: orEmpty(ingredientIDs), Equipment: orEmpty(prefs.Equipment),
				FavoritesOnly: f.FavoritesOnly, RatedByMe: f.RatedByMe, Mine: f.Mine, CallerID: callerID,
				RequireEquipment: !f.ShowAllEquipment,
				RatingCursor:     float64Ptr(cursorPos.Value, f.Cursor != "" || cursorPos.Value != 0),
				ViewsCursor:      int64Ptr(cursorPos.Views, f.Cursor != "" || cursorPos.Value != 0),
				IDCursor:         idCursor,
				PageSize:         batchSize,
			})
			if err != nil {
				return RecipeList{}, fmt.Errorf("search recipes: %w", err)
			}
			for _, r := range dbRows {
				rows = append(rows, searchRow{rating: r})
			}
		}
		if len(rows) == 0 {
			break
		}
		kept, examined, returned, hasReturned, err := s.filterSearchBatch(ctx, userID, workspaceID, rows, textMode, neverNames, f.HaveMin, f.Meal, terms, bounds, limit-len(out.Items))
		if err != nil {
			return RecipeList{}, err
		}
		out.Items = append(out.Items, kept...)
		cursorPos = examined
		if hasReturned {
			lastReturned, haveReturned = returned, true
		}
		if len(rows) < searchBatchSize {
			break
		}
	}
	if err := s.attachImportStatuses(ctx, out.Items); err != nil {
		return RecipeList{}, err
	}
	if len(out.Items) == limit && haveReturned {
		// There may be more: the last batch was full or rows were skipped.
		out.NextCursor = encodeSearchCursor(searchCursor{Kind: kind, Value: lastReturned.Value, Views: lastReturned.Views, ID: lastReturned.ID})
	}
	return out, nil
}

// searchRandomInput carries the already-resolved filters of one random
// search into searchRandom.
type searchRandomInput struct {
	labels        []string
	dishTypes     []string
	allergens     []string
	neverIDs      []pgtype.UUID
	neverNames    []string
	textMode      bool
	textPart      string
	prefs         Prefs
	ingredientIDs []pgtype.UUID
	terms         ingredientTerms
	bounds        nutritionBounds
	hasAllergy    bool
	limit         int
	cursor        searchCursor
	out           RecipeList
}

// searchRandom serves `sort=random`: one bounded pool in the default order
// (the rating index, or the text score with text) is shuffled with the seed
// in Go — the catalogue is never scanned with ORDER BY random() — and the
// usual Go filters fill the page from the shuffle. The cursor is the offset
// of the next row in that same shuffle, so pages of one press never repeat.
func (s *Service) searchRandom(ctx context.Context, userID, workspaceID string, wid, callerID pgtype.UUID, f SearchFilter, in searchRandomInput) (RecipeList, error) {
	seed := randomSeed()
	if in.cursor.Seed != 0 {
		seed = in.cursor.Seed
	}
	if f.Seed != nil {
		seed = *f.Seed
	}
	q := s.st.Queries()
	ingredientIDs := in.ingredientIDs
	var pool []searchRow
	if in.textMode {
		dbRows, err := q.SearchFoodRecipesByScore(ctx, db.SearchFoodRecipesByScoreParams{
			WorkspaceID: wid, QueryText: in.textPart, Cuisine: f.Cuisine, MaxMin: maxMinParam(f.MaxMin),
			Labels: orEmpty(in.labels), DishTypes: orEmpty(in.dishTypes),
			HasAllergy: in.hasAllergy, Allergens: orEmpty(in.allergens), NeverIds: orEmpty(in.neverIDs),
			IngredientIds: orEmpty(ingredientIDs), Equipment: orEmpty(in.prefs.Equipment),
			FavoritesOnly: f.FavoritesOnly, RatedByMe: f.RatedByMe, Mine: f.Mine, CallerID: callerID,
			RequireEquipment: !f.ShowAllEquipment,
			PageSize:         randomPoolSize,
		})
		if err != nil {
			return RecipeList{}, fmt.Errorf("search recipes: %w", err)
		}
		for _, r := range dbRows {
			pool = append(pool, searchRow{row: r, score: r.Score})
		}
	} else {
		dbRows, err := q.SearchFoodRecipesByRating(ctx, db.SearchFoodRecipesByRatingParams{
			WorkspaceID: wid, Cuisine: f.Cuisine, MaxMin: maxMinParam(f.MaxMin),
			Labels: orEmpty(in.labels), DishTypes: orEmpty(in.dishTypes),
			HasAllergy: in.hasAllergy, Allergens: orEmpty(in.allergens), NeverIds: orEmpty(in.neverIDs),
			IngredientIds: orEmpty(ingredientIDs), Equipment: orEmpty(in.prefs.Equipment),
			FavoritesOnly: f.FavoritesOnly, RatedByMe: f.RatedByMe, Mine: f.Mine, CallerID: callerID,
			RequireEquipment: !f.ShowAllEquipment,
			PageSize:         randomPoolSize,
		})
		if err != nil {
			return RecipeList{}, fmt.Errorf("search recipes: %w", err)
		}
		for _, r := range dbRows {
			pool = append(pool, searchRow{rating: r})
		}
	}
	rand.New(rand.NewSource(seed)).Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
	indexByID := make(map[string]int, len(pool))
	for i, r := range pool {
		indexByID[workspace.FormatID(r.id())] = i
	}
	out := in.out
	start := int(in.cursor.Value)
	if start > len(pool) {
		start = len(pool)
	}
	var lastReturned searchPos
	haveReturned := false
	for examined := start; len(out.Items) < in.limit && examined < len(pool); {
		end := min(examined+searchBatchSize, len(pool))
		kept, _, returned, hasReturned, err := s.filterSearchBatch(ctx, userID, workspaceID, pool[examined:end], in.textMode, in.neverNames, f.HaveMin, f.Meal, in.terms, in.bounds, in.limit-len(out.Items))
		if err != nil {
			return RecipeList{}, err
		}
		out.Items = append(out.Items, kept...)
		if hasReturned {
			lastReturned, haveReturned = returned, true
		}
		examined = end
	}
	if len(out.Items) == in.limit && haveReturned {
		if next := indexByID[lastReturned.ID] + 1; next < len(pool) {
			out.NextCursor = encodeSearchCursor(searchCursor{Kind: "x", Value: float64(next), Seed: seed})
		}
	}
	return out, nil
}

// searchPos is the keyset position in the order: the order value
// (rating_bayes or text score), the tie-break views, and the id.
type searchPos struct {
	Value float64
	Views int64
	ID    string
}

func maxMinParam(maxMin *int) *int32 {
	if maxMin == nil {
		return nil
	}
	v := int32(*maxMin)
	return &v
}

func float64Ptr(v float64, ok bool) *float64 {
	if !ok {
		return nil
	}
	return &v
}

func int64Ptr(v int64, ok bool) *int64 {
	if !ok {
		return nil
	}
	return &v
}

// searchRow is one SQL hit of either order.
type searchRow struct {
	rating db.SearchFoodRecipesByRatingRow
	row    db.SearchFoodRecipesByScoreRow
	score  float64
}

func (r searchRow) id() pgtype.UUID {
	if r.row.ID.Valid {
		return r.row.ID
	}
	return r.rating.ID
}

func (r searchRow) views() int64 {
	if r.row.ID.Valid {
		return r.row.Views
	}
	return r.rating.Views
}

func (r searchRow) title() string {
	if r.row.ID.Valid {
		return r.row.Title
	}
	return r.rating.Title
}

func (r searchRow) dishType() string {
	if r.row.ID.Valid {
		return r.row.DishType
	}
	return r.rating.DishType
}

func (r searchRow) rubrics() []string {
	if r.row.ID.Valid {
		return r.row.SourceRubrics
	}
	return r.rating.SourceRubrics
}

func (r searchRow) pos() searchPos {
	key := r.rating.RatingBayes
	return searchPos{Value: key, Views: r.views(), ID: workspace.FormatID(r.id())}
}

func (r searchRow) scorePos(score float64) searchPos {
	return searchPos{Value: score, Views: r.views(), ID: workspace.FormatID(r.id())}
}

// filterSearchBatch drops the rows the Go checks hide (never-eat text, have
// share), builds the summaries of up to want kept rows, and reports the
// position of the last examined row (to continue the scan) and of the last
// kept row (the next page starts after it).
func (s *Service) filterSearchBatch(ctx context.Context, userID, workspaceID string, rows []searchRow, textMode bool, neverNames []string, haveMin *float64, meal string, terms ingredientTerms, bounds nutritionBounds, want int) (kept []RecipeSummary, examined, returned searchPos, hasReturned bool, err error) {
	ids := make([]pgtype.UUID, 0, len(rows))
	ids = append(ids, rows[0].id())
	seen := map[pgtype.UUID]bool{rows[0].id(): true}
	for _, r := range rows[1:] {
		if !seen[r.id()] {
			seen[r.id()] = true
			ids = append(ids, r.id())
		}
	}
	var safety map[pgtype.UUID][]db.FoodSearchSafetyLinesRow
	if len(neverNames) > 0 || len(terms.include) > 0 || len(terms.exclude) > 0 {
		lines, err := s.st.Queries().FoodSearchSafetyLines(ctx, ids)
		if err != nil {
			return nil, examined, returned, false, fmt.Errorf("read safety lines: %w", err)
		}
		safety = map[pgtype.UUID][]db.FoodSearchSafetyLinesRow{}
		for _, l := range lines {
			safety[l.RecipeID] = append(safety[l.RecipeID], l)
		}
	}
	reqs := make([]HaveRequest, 0, len(ids))
	for _, id := range ids {
		reqs = append(reqs, HaveRequest{RecipeID: workspace.FormatID(id)})
	}
	have, err := s.HaveAtHome(ctx, userID, workspaceID, reqs)
	if err != nil {
		return nil, examined, returned, false, err
	}
	equip, err := s.st.Queries().FoodRecipeEquipmentByIDs(ctx, ids)
	if err != nil {
		return nil, examined, returned, false, fmt.Errorf("read equipment: %w", err)
	}
	equipByRecipe := map[pgtype.UUID][]string{}
	for _, e := range equip {
		equipByRecipe[e.RecipeID] = append(equipByRecipe[e.RecipeID], e.EquipmentCode)
	}
	prefs, err := s.Prefs(ctx, userID, workspaceID)
	if err != nil {
		return nil, examined, returned, false, err
	}
	spaceEquip := map[string]bool{}
	for _, code := range prefs.Equipment {
		spaceEquip[code] = true
	}
	for _, r := range rows {
		id := r.id()
		pos := r.pos()
		if textMode {
			pos = r.scorePos(r.score)
		}
		examined = pos
		if len(kept) >= want {
			continue
		}
		// At breakfast the snack dish type is sandwiches only, like in the
		// planner (no other закуски, no выпечка — bake is not in the pool).
		if meal == MealBreakfast && r.dishType() == "snack" && !suggest.IsSandwich(r.title(), r.rubrics()) {
			continue
		}
		if len(neverNames) > 0 && violatesNever(safety[id], r.title(), neverNames) {
			continue
		}
		if len(terms.include) > 0 {
			all := true
			for _, term := range terms.include {
				if !termMatches(term, safety[id]) && (term.hasID || !neverInText(r.title(), []string{term.name})) {
					all = false
					break
				}
			}
			if !all {
				continue
			}
		}
		if len(terms.exclude) > 0 {
			anyHit := false
			for _, term := range terms.exclude {
				if termMatches(term, safety[id]) || (!term.hasID && neverInText(r.title(), []string{term.name})) {
					anyHit = true
					break
				}
			}
			if anyHit {
				continue
			}
		}
		kcal, proteinG, fiberG := searchRowNutrition(r, textMode)
		if !withinBounds(fiberG, bounds.fiberMin, bounds.fiberMax) || !withinBounds(proteinG, bounds.proteinMin, bounds.proteinMax) || !withinBounds(kcal, bounds.kcalMin, bounds.kcalMax) {
			continue
		}
		h := have[workspace.FormatID(id)]
		share := haveShareOf(h)
		if haveMin != nil && (share == nil || *share < *haveMin) {
			continue
		}
		kept = append(kept, summarizeSearchRow(r, textMode, equipByRecipe[id], spaceEquip, h, share, prefs.Servings))
		returned, hasReturned = pos, true
	}
	return kept, examined, returned, hasReturned, nil
}

// violatesNever reports whether the title or a matched raw line of the recipe
// names a "never eat" product. Unmatched lines never count (DESIGN §4).
func violatesNever(lines []db.FoodSearchSafetyLinesRow, title string, neverNames []string) bool {
	if title != "" && neverInText(title, neverNames) {
		return true
	}
	for _, l := range lines {
		if !l.IngredientID.Valid {
			continue
		}
		if neverInText(l.Raw, neverNames) {
			return true
		}
	}
	return false
}

func haveShareOf(h RecipeHave) *float64 {
	if h.Total == 0 {
		return nil
	}
	share := h.Share
	return &share
}

func summarizeSearchRow(r searchRow, textMode bool, equipment []string, spaceEquip map[string]bool, h RecipeHave, share *float64, fallbackServings int) RecipeSummary {
	var (
		id                               pgtype.UUID
		title, description               string
		cuisine                          *string
		course, labels                   []string
		dishType, proteinKind            string
		ratingValue                      *float64
		ratingCount                      int32
		views                            int64
		likes                            *int32
		ratingBayes                      float64
		servings                         *int32
		totalMin                         *int32
		imageURL, sourceURL              *string
		kcal, protein, fat, carbs, fiber *float64
		fiberPartial                     bool
		source, sourceName               string
		variantsCount                    int64
	)
	if textMode {
		row := r.row
		id, title, description = row.ID, row.Title, row.Description
		cuisine = row.Cuisine
		course, labels = row.Course, row.Labels
		dishType, proteinKind = row.DishType, row.ProteinKind
		ratingValue = row.RatingValue
		ratingCount = row.RatingCount
		views = row.Views
		likes = row.Likes
		ratingBayes = row.RatingBayes
		servings = row.Servings
		totalMin = row.TotalMin
		imageURL = row.ImageUrl
		sourceURL = row.SourceUrl
		kcal, protein, fat, carbs, fiber = row.Kcal, row.Protein, row.Fat, row.Carbs, row.Fiber
		fiberPartial = row.FiberPartial
		source, sourceName = row.Source, row.SourceName
		variantsCount = row.VariantsCount
	} else {
		row := r.rating
		id, title = row.ID, row.Title
		cuisine = row.Cuisine
		course, labels = row.Course, row.Labels
		dishType, proteinKind = row.DishType, row.ProteinKind
		ratingValue = row.RatingValue
		ratingCount = row.RatingCount
		views = row.Views
		likes = row.Likes
		ratingBayes = row.RatingBayes
		servings = row.Servings
		totalMin = row.TotalMin
		imageURL = row.ImageUrl
		kcal, protein, fat, carbs, fiber = row.Kcal, row.Protein, row.Fat, row.Carbs, row.Fiber
		fiberPartial = row.FiberPartial
		source, sourceName = row.Source, row.SourceName
		sourceURL = row.SourceUrl
		variantsCount = row.VariantsCount
		_ = description
	}
	var missing []string
	for _, code := range orEmpty(equipment) {
		if !spaceEquip[code] {
			missing = append(missing, code)
		}
	}
	slices.Sort(missing)
	return RecipeSummary{
		ID: workspace.FormatID(id), Title: title,
		ImageURL: imageURL, TotalMin: pgInt(totalMin), Servings: servingsOr(servings, fallbackServings),
		Cuisine: cuisine, Course: orEmpty(course),
		DishType: dishType, ProteinKind: proteinKind,
		RatingValue: ratingValue, RatingCount: int(ratingCount), Views: views, Likes: pgInt(likes),
		RatingBayes: ratingBayes,
		Kcal:        kcal, Protein: protein, Fat: fat, Carbs: carbs, Fiber: fiber,
		FiberPartial: fiberPartial, Labels: orEmpty(labels),
		SourceCode: source, SourceName: sourceName, SourceURL: sourceURL,
		Equipment: orEmpty(equipment), MissingEquipment: orEmpty(missing),
		Have: h.Have, HaveTotal: h.Total, HaveShare: share,
		VariantsCount: variantsCount,
	}
}

func pgInt[T int | int32 | int64](v *T) *int {
	if v == nil {
		return nil
	}
	out := int(*v)
	return &out
}

// servingsOr is the written portions, or the space servings when the source
// did not say.
func servingsOr(v *int32, fallback int) int {
	if v == nil || *v <= 0 {
		if fallback <= 0 {
			return 1
		}
		return fallback
	}
	return int(*v)
}
