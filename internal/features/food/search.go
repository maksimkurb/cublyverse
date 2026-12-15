package food

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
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
)

// MealDishTypes maps a meal slot to the dish types that fit it (DESIGN §4).
// It is the SQL pool of a meal: for breakfast it still lists snack, because
// SQL cannot tell sandwiches from the rest of «закуски» — the Go filter in
// the search and the planner narrows snack at breakfast to sandwiches
// (suggest.IsSandwich). No выпечка at breakfast, no salads at lunch/dinner.
var MealDishTypes = map[string][]string{
	MealBreakfast: {"breakfast", "porridge", "snack"},
	MealLunch:     {"soup", "stew", "main"},
	MealDinner:    {"main", "stew"},
	MealSnack:     {"snack", "salad", "bake", "dessert", "drink"},
}

// KnownLabels are the recipe labels of DESIGN §2.
var KnownLabels = []string{"fiber_high", "low_fat"}

// SearchFilter is the parsed GET /recipes query.
type SearchFilter struct {
	// Q is the free text; product words must all be in the recipe.
	Q string
	// Cuisine is a cuisine code, empty for any.
	Cuisine string
	// MaxMin keeps recipes within the minutes; nil for any.
	MaxMin *int
	// Labels must all be on the recipe.
	Labels []string
	// Meal is a meal slot, empty for any.
	Meal string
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
// order and "s" for the text-score order.
type searchCursor struct {
	Kind  string  `json:"k"`
	Value float64 `json:"v"`
	Views int64   `json:"w"`
	ID    string  `json:"id"`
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
	if c.Kind != wantKind || c.ID == "" {
		return c, invalid("Некорректный курсор.")
	}
	if _, err := workspace.ParseID(c.ID); err != nil {
		return c, invalid("Некорректный курсор.")
	}
	return c, nil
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
func (s *Service) SearchRecipes(ctx context.Context, userID, workspaceID string, f SearchFilter) (RecipeList, error) {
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
	if f.HaveMin != nil && (*f.HaveMin < 0 || *f.HaveMin > 1) {
		return RecipeList{}, invalid("Доля «есть дома» — от 0 до 1.")
	}
	ingredientIDs, textPart, err := s.splitQuery(ctx, f.Q)
	if err != nil {
		return RecipeList{}, err
	}
	textMode := textPart != ""
	kind := "r"
	if textMode {
		kind = "s"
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
				FavoritesOnly: f.FavoritesOnly, RatedByMe: f.RatedByMe, CallerID: callerID,
			})
		} else {
			hidden, err = q.CountFoodRecipesMissingEquipment(ctx, db.CountFoodRecipesMissingEquipmentParams{
				WorkspaceID: wid, Cuisine: f.Cuisine, MaxMin: maxMinParam(f.MaxMin),
				Labels: orEmpty(labels), DishTypes: orEmpty(dishTypes),
				HasAllergy: hasAllergy, Allergens: orEmpty(allergens), NeverIds: orEmpty(neverIDs),
				IngredientIds: orEmpty(ingredientIDs), Equipment: orEmpty(prefs.Equipment),
				FavoritesOnly: f.FavoritesOnly, RatedByMe: f.RatedByMe, CallerID: callerID,
			})
		}
		if err != nil {
			return RecipeList{}, fmt.Errorf("count hidden recipes: %w", err)
		}
	}

	out := RecipeList{Items: []RecipeSummary{}, HiddenByEquipment: hidden, HasHiddenEquipment: hidden > 0}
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
				FavoritesOnly: f.FavoritesOnly, RatedByMe: f.RatedByMe, CallerID: callerID,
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
				FavoritesOnly: f.FavoritesOnly, RatedByMe: f.RatedByMe, CallerID: callerID,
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
		kept, examined, returned, hasReturned, err := s.filterSearchBatch(ctx, userID, workspaceID, rows, textMode, neverNames, f.HaveMin, f.Meal, limit-len(out.Items))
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
func (s *Service) filterSearchBatch(ctx context.Context, userID, workspaceID string, rows []searchRow, textMode bool, neverNames []string, haveMin *float64, meal string, want int) (kept []RecipeSummary, examined, returned searchPos, hasReturned bool, err error) {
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
	if len(neverNames) > 0 {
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
