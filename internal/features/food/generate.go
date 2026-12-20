package food

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/suggest"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Generate modes of POST /plan/generate (DESIGN §10, story F5-2).
const (
	// GenerateEmpty fills only empty slots ("Собрать неделю").
	GenerateEmpty = "empty"
	// GenerateAll replaces the planned entries as well ("Собрать заново").
	GenerateAll = "all"
)

// Generation balances of POST /plan/generate (DESIGN §4): the per-run
// presets the owner picks at generation time («Неделя с упором на
// клетчатку», «…на белок», «Лёгкая неделя»), on top of the space
// fiber_goal_g pref.
const (
	// BalanceDefault is the ordinary run: the space fiber goal (if any)
	// applies, nothing else changes.
	BalanceDefault = ""
	// BalanceFiber emphasises fiber for this run: the effective goal is
	// the space pref when set, otherwise FiberRunGoalG.
	BalanceFiber = "fiber"
	// BalanceProtein emphasises protein per portion for this run.
	BalanceProtein = "protein"
	// BalanceLight penalises calorie-heavy dishes for this run.
	BalanceLight = "light"
)

// Planner pool sizes (DESIGN §4, §14): the SQL prefilter cuts the catalogue
// to the best pool_limit rows per meal (for breakfast after its time limit
// and the sandwich narrowing, so quick breakfasts are not crowded out),
// the known pool keeps liked dishes below the per-meal cut within reach.
const (
	suggestPoolPerMeal = 2000
	suggestKnownPool   = 20000
)

// GenerateInput is the validated body of POST /plan/generate.
type GenerateInput struct {
	// Week is the Monday of the filled week ("" for the current week).
	Week string
	// Mode is GenerateEmpty or GenerateAll.
	Mode string
	// Day optionally scopes the run to one day of the week
	// ("Пересобрать день"): only that day is filled or replaced, the other
	// days stay untouched. "" builds the whole week.
	Day string
	// Seed makes the run reproducible; nil is a random week.
	Seed *int64
	// Balance is one of the Balance* presets ("" = space default).
	Balance string
}

// generateDayOf validates the optional single-day scope of a run against
// its week: a day outside Monday..Sunday is a client error. Nil means the
// whole week.
func generateDayOf(monday time.Time, day string) (*time.Time, error) {
	if day == "" {
		return nil, nil
	}
	d, err := parsePlanDay(day)
	if err != nil {
		return nil, err
	}
	if d.Before(monday) || d.After(monday.AddDate(0, 0, 6)) {
		return nil, invalid("День «%s» не входит в неделю с понедельника «%s».", day, formatPlanDay(monday))
	}
	return &d, nil
}

// effectiveFiberGoal resolves the fiber goal in grams of one generation
// run: with balance=fiber it is the space pref when set, else
// FiberRunGoalG; without the override it is the pref alone (0 = no goal).
func effectiveFiberGoal(prefs Prefs, balance string) int {
	if prefs.FiberGoalG != nil {
		return *prefs.FiberGoalG
	}
	if balance == BalanceFiber {
		return FiberRunGoalG
	}
	return 0
}

// checkBalance validates the balance of a generation request.
func checkBalance(balance string) error {
	switch balance {
	case BalanceDefault, BalanceFiber, BalanceProtein, BalanceLight:
		return nil
	}
	return invalid("Неизвестный баланс «%s»: допустимы только «fiber», «protein» и «light».", balance)
}

// SlotReason is why the planner chose the dish of a slot (or why the slot
// stayed as it is).
type SlotReason struct {
	Day      string
	Slot     string
	RecipeID *string
	Reasons  []string
}

// Generation is the week run: the entries it wrote with the reasons of every
// touched slot.
type Generation struct {
	Week    string
	Seed    int64
	Entries []PlanEntry
	Reasons []SlotReason
	// AgentUsed and AgentRounds report the Hermes-assisted planning of the
	// run: whether at least one agent round returned a usable answer, and
	// how many agent calls were made (0 when the planner is off).
	AgentUsed   bool
	AgentRounds int
}

// ProgressFunc reports a generation stage (Russian text) and progress
// 0..1. The async job worker persists it; the sync path passes nil.
type ProgressFunc func(stage string, progress float64)

// PlanAlternative is one replacement candidate for a plan slot.
type PlanAlternative struct {
	RecipeID    string
	Title       string
	TotalMin    *int
	Servings    int
	DishType    string
	ProteinKind string
	Cuisine     *string
	Course      []string
	Labels      []string
	RatingBayes float64
	Views       int64
	Reasons     []string
	// Photo is the candidate photo (placeholder, signed address or nil),
	// like PlanEntry.Photo.
	Photo *string
}

// Alternatives is the standing entry of a slot with its replacements.
type Alternatives struct {
	Entry *PlanEntry
	Items []PlanAlternative
}

// randomSeed draws the seed of a week run without one ("без seed — случайный").
func randomSeed() int64 {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return time.Now().UnixNano()
	}
	return int64(binary.LittleEndian.Uint64(b[:]) & (1<<63 - 1))
}

// poolRecipe is one planner candidate with everything the scoring needs.
type poolRecipe struct {
	id       pgtype.UUID
	group    pgtype.UUID
	title    string
	dish     string
	protein  string
	cuisine  *string
	course   []string
	rubrics  []string
	totalMin *int32
	rating   float64
	views    int64
	labels   []string
	fat      *float64
	fiber    *float64
	proteinG *float64
	kcal     *float64
	key      string
	servings *int32
}

// pool is the merged candidate pool of one space with the per-recipe scoring
// inputs the service computed.
type pool struct {
	recipes []poolRecipe
	byID    map[pgtype.UUID]int
	titles  map[pgtype.UUID]string
}

// suggestMeals lists the distinct scheduled meals over all days of the
// week. Snack never appears: it is placed on demand, never generated.
func suggestMeals(prefs Prefs) []string {
	seen := map[string]bool{}
	var out []string
	for _, day := range prefs.Meals.Days {
		for _, m := range day {
			if m == MealSnack {
				continue
			}
			if !seen[m] {
				seen[m], out = true, append(out, m)
			}
		}
	}
	return out
}

// orEmptyStrings turns a nil list into an empty one for ANY over it.
func orEmptyStrings(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func orEmptyUUIDs(list []pgtype.UUID) []pgtype.UUID {
	if list == nil {
		return []pgtype.UUID{}
	}
	return list
}

// loadSuggestPool cuts the candidate pool: the best rows per meal with the
// hard filters already applied, the space recipes, and the known pool the
// liked and avoided dishes are matched against. Unsafe recipes never reach
// the planner: the text barrier lives in the stored allergens (F2-8), and the
// never-eat text check runs here in Go, like the search does.
func (s *Service) loadSuggestPool(ctx context.Context, wid pgtype.UUID, meals []string, prefs Prefs, diets []db.ListFoodMemberDietsRow) (*pool, error) {
	q := s.st.Queries()
	var allergens []string
	seenAllergen := map[string]bool{}
	var neverIDs []pgtype.UUID
	seenNever := map[pgtype.UUID]bool{}
	for _, m := range diets {
		for _, a := range m.Allergens {
			if !seenAllergen[a] {
				seenAllergen[a], allergens = true, append(allergens, a)
			}
		}
		for _, id := range m.NeverIngredients {
			if !seenNever[id] {
				seenNever[id], neverIDs = true, append(neverIDs, id)
			}
		}
	}
	slices.Sort(allergens)

	merged := map[pgtype.UUID]poolRecipe{}
	add := func(rows []db.ListSuggestCandidatesRow) {
		for _, r := range rows {
			if _, ok := merged[r.ID]; ok {
				continue
			}
			m := poolRecipe{
				id: r.ID, group: r.GroupID, title: r.Title, dish: r.DishType,
				protein: r.ProteinKind, cuisine: r.Cuisine, course: r.Course, rubrics: r.SourceRubrics,
				totalMin: r.TotalMin, rating: r.RatingBayes, views: r.Views,
				labels: r.Labels, fat: r.Fat, fiber: r.Fiber, proteinG: r.Protein, kcal: r.Kcal, servings: r.Servings,
			}
			if r.DedupeKey != nil {
				m.key = *r.DedupeKey
			}
			merged[r.ID] = m
		}
	}
	for _, meal := range meals {
		types, err := dishTypesOf(meal)
		if err != nil {
			return nil, err
		}
		// Breakfast cuts its pool in SQL: only recipes within the breakfast
		// limit (favourites excepted) and sandwiches among snacks reach the
		// best-2000 cut, so quick breakfasts are not crowded out by long or
		// non-sandwich rows. Other meals keep the plain rating cut — their
		// limits relax by stages in the planner.
		var maxMin *int32
		sandwichOnly := false
		if meal == MealBreakfast {
			v := int32(prefs.BreakfastMaxMin)
			if v <= 0 {
				v = int32(DefaultBreakfastMaxMin)
			}
			maxMin, sandwichOnly = &v, true
		}
		rows, err := q.ListSuggestCandidates(ctx, db.ListSuggestCandidatesParams{
			WorkspaceID: wid, DishTypes: types,
			HasAllergy: len(allergens) > 0, Allergens: orEmptyStrings(allergens),
			NeverIds: orEmptyUUIDs(neverIDs), Equipment: orEmptyStrings(prefs.Equipment),
			PoolLimit: suggestPoolPerMeal, MaxMin: maxMin, SandwichOnly: sandwichOnly,
		})
		if err != nil {
			return nil, fmt.Errorf("list suggest candidates: %w", err)
		}
		add(rows)
	}
	knownRows, err := q.ListSuggestKnownPool(ctx, db.ListSuggestKnownPoolParams{
		WorkspaceID: wid,
		HasAllergy:  len(allergens) > 0, Allergens: orEmptyStrings(allergens),
		NeverIds: orEmptyUUIDs(neverIDs), Equipment: orEmptyStrings(prefs.Equipment),
		KnownLimit: suggestKnownPool,
	})
	if err != nil {
		return nil, fmt.Errorf("list suggest known pool: %w", err)
	}
	for _, r := range knownRows {
		if _, ok := merged[r.ID]; ok {
			if m := merged[r.ID]; m.key == "" && r.DedupeKey != nil {
				m.key = *r.DedupeKey
				merged[r.ID] = m
			}
			continue
		}
		m := poolRecipe{
			id: r.ID, group: r.GroupID, title: r.Title, dish: r.DishType,
			protein: r.ProteinKind, cuisine: r.Cuisine, course: r.Course, rubrics: r.SourceRubrics,
			totalMin: r.TotalMin, rating: r.RatingBayes, views: r.Views,
			labels: r.Labels, fat: r.Fat, fiber: r.Fiber, servings: r.Servings,
		}
		if r.DedupeKey != nil {
			m.key = *r.DedupeKey
		}
		merged[r.ID] = m
	}
	if len(merged) == 0 {
		return &pool{byID: map[pgtype.UUID]int{}, titles: map[pgtype.UUID]string{}}, nil
	}
	ids := make([]pgtype.UUID, 0, len(merged))
	for id := range merged {
		ids = append(ids, id)
	}
	if len(neverIDs) > 0 {
		rows, err := q.FoodSearchSafetyLines(ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("read safety lines: %w", err)
		}
		byRecipe := map[pgtype.UUID][]db.FoodSearchSafetyLinesRow{}
		for _, l := range rows {
			byRecipe[l.RecipeID] = append(byRecipe[l.RecipeID], l)
		}
		names := neverTextNames(diets, nameCacheOf(ctx, q, diets))
		for id, r := range merged {
			if violatesNever(byRecipe[id], r.title, names) {
				delete(merged, id)
			}
		}
	}
	out := &pool{byID: make(map[pgtype.UUID]int, len(merged)), titles: make(map[pgtype.UUID]string, len(merged))}
	for id, r := range merged {
		out.byID[id] = len(out.recipes)
		out.recipes = append(out.recipes, r)
		out.titles[id] = r.title
	}
	return out, nil
}

func nameCacheOf(ctx context.Context, q *db.Queries, diets []db.ListFoodMemberDietsRow) map[pgtype.UUID]string {
	out := map[pgtype.UUID]string{}
	var ids []pgtype.UUID
	seen := map[pgtype.UUID]bool{}
	for _, m := range diets {
		for _, id := range m.NeverIngredients {
			if !seen[id] {
				seen[id], ids = true, append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return out
	}
	named, err := q.FoodIngredientNamesByIDs(ctx, ids)
	if err != nil {
		return out
	}
	for _, n := range named {
		out[n.ID] = n.Name
	}
	return out
}

func neverTextNames(diets []db.ListFoodMemberDietsRow, cache map[pgtype.UUID]string) []string {
	var out []string
	for _, m := range diets {
		for _, id := range m.NeverIngredients {
			if name, ok := cache[id]; ok {
				out = append(out, name)
			}
		}
	}
	return out
}

// scoreCandidates maps the pool to the pure planner input: family stars,
// known dishes, favourites, the pantry share, and the member taste hits.
func (s *Service) scoreCandidates(ctx context.Context, userID, workspaceID string, wid pgtype.UUID, p *pool, diets []db.ListFoodMemberDietsRow, servings int) ([]suggest.Candidate, error) {
	q := s.st.Queries()
	ids := make([]pgtype.UUID, 0, len(p.recipes))
	for _, r := range p.recipes {
		ids = append(ids, r.id)
	}
	stars := map[pgtype.UUID]float64{}
	if len(ids) > 0 {
		rows, err := q.ListSuggestStars(ctx, db.ListSuggestStarsParams{WorkspaceID: wid, Ids: ids})
		if err != nil {
			return nil, fmt.Errorf("list suggest stars: %w", err)
		}
		for _, r := range rows {
			stars[r.RecipeID] = r.StarsAvg
		}
	}
	known, err := q.ListSuggestKnownDishes(ctx)
	if err != nil {
		return nil, fmt.Errorf("list known dishes: %w", err)
	}
	favorites := map[pgtype.UUID]bool{}
	if len(ids) > 0 {
		// Favourites exempt the dish from the repeat window.
		rows, err := q.ListSuggestFavorites(ctx, wid)
		if err != nil {
			return nil, fmt.Errorf("list favorites: %w", err)
		}
		for _, id := range rows {
			favorites[id] = true
		}
	}
	var lines map[pgtype.UUID][]db.FoodSearchSafetyLinesRow
	if len(ids) > 0 {
		rows, err := q.FoodSearchSafetyLines(ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("read safety lines: %w", err)
		}
		lines = map[pgtype.UUID][]db.FoodSearchSafetyLinesRow{}
		for _, l := range rows {
			lines[l.RecipeID] = append(lines[l.RecipeID], l)
		}
	}
	ingredients := map[pgtype.UUID][]pgtype.UUID{}
	var allIngs []pgtype.UUID
	seenIng := map[pgtype.UUID]bool{}
	for id, ls := range lines {
		for _, l := range ls {
			if !l.IngredientID.Valid {
				continue
			}
			ingredients[id] = append(ingredients[id], l.IngredientID)
			if !seenIng[l.IngredientID] {
				seenIng[l.IngredientID] = true
				allIngs = append(allIngs, l.IngredientID)
			}
		}
	}
	spicy := map[pgtype.UUID]bool{}
	if len(allIngs) > 0 {
		rows, err := q.ListSuggestSpicy(ctx, allIngs)
		if err != nil {
			return nil, fmt.Errorf("list spicy: %w", err)
		}
		for _, id := range rows {
			spicy[id] = true
		}
	}
	tastes, err := q.ListSuggestMemberTastes(ctx, wid)
	if err != nil {
		return nil, fmt.Errorf("list member tastes: %w", err)
	}
	type memberTaste struct {
		dislike map[pgtype.UUID]bool
		tags    []string
	}
	var members []memberTaste
	for _, t := range tastes {
		mt := memberTaste{dislike: map[pgtype.UUID]bool{}}
		for _, id := range t.DislikeIngredients {
			mt.dislike[id] = true
		}
		var notes []Note
		if err := json.Unmarshal(t.Notes, &notes); err != nil {
			return nil, fmt.Errorf("decode notes: %w", err)
		}
		for _, n := range notes {
			mt.tags = append(mt.tags, n.Tags...)
		}
		members = append(members, mt)
	}
	have := map[string]RecipeHave{}
	if len(ids) > 0 {
		reqs := make([]HaveRequest, 0, len(ids))
		for _, id := range ids {
			reqs = append(reqs, HaveRequest{RecipeID: workspace.FormatID(id), Servings: servings})
		}
		var err error
		have, err = s.HaveAtHome(ctx, userID, workspaceID, reqs)
		if err != nil {
			return nil, err
		}
	}
	freshUntil := map[pgtype.UUID]time.Time{}
	ws, today, err := s.spaceToday(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	_ = ws
	pantry, err := q.ListFoodPantryItems(ctx, wid)
	if err != nil {
		return nil, fmt.Errorf("list pantry: %w", err)
	}
	for _, it := range pantry {
		if !it.IngredientID.Valid || (it.Level != LevelHave && it.Level != LevelLow) {
			continue
		}
		soon, expired := Expiry(it.ExpiresOn, today)
		if !soon || expired || !it.ExpiresOn.Valid {
			continue
		}
		// The earliest best-before day of a soon-expiring product: the dish
		// scores only on days up to it.
		if cur, ok := freshUntil[it.IngredientID]; !ok || it.ExpiresOn.Time.Before(cur) {
			freshUntil[it.IngredientID] = it.ExpiresOn.Time
		}
	}
	out := make([]suggest.Candidate, 0, len(p.recipes))
	for _, r := range p.recipes {
		c := suggest.Candidate{
			ID: workspace.FormatID(r.id), Group: workspace.FormatID(r.group),
			Title: r.title, DishType: r.dish, Protein: r.protein,
			Course:      orEmptyStrings(r.course),
			Rubrics:     orEmptyStrings(r.rubrics),
			RatingBayes: r.rating, Views: r.views, Labels: orEmptyStrings(r.labels), Fiber: r.fiber,
			ProteinG: r.proteinG, Kcal: r.kcal,
		}
		if r.cuisine != nil {
			c.Cuisine = *r.cuisine
		}
		if r.totalMin != nil {
			v := int(*r.totalMin)
			c.TotalMin = &v
		}
		if avg, ok := stars[r.id]; ok {
			v := avg
			c.StarsAvg = &v
		}
		c.Known = matchKnown(r.key, known)
		c.Favorite = favorites[r.id]
		if h, ok := have[workspace.FormatID(r.id)]; ok {
			c.HaveShare = h.Share
		}
		ings := ingredients[r.id]
		var until time.Time
		for _, id := range ings {
			if d, ok := freshUntil[id]; ok && (until.IsZero() || d.Before(until)) {
				until = d
			}
		}
		c.FreshUntil = until
		idStrs := make([]string, 0, len(ings))
		for _, id := range ings {
			idStrs = append(idStrs, workspace.FormatID(id))
		}
		c.IngredientIDs = idStrs
		for _, m := range members {
			for _, id := range ings {
				if m.dislike[id] {
					c.DislikeHits++
				}
			}
			for _, tag := range m.tags {
				if matchTag(tag, r, ings, spicy) {
					c.TagHits++
				}
			}
		}
		out = append(out, c)
	}
	return out, nil
}

// matchKnown matches the recipe key against the known dishes: the title holds
// every lexeme of the known key (DESIGN §2). Avoid wins over liked.
func matchKnown(key string, known []db.ListSuggestKnownDishesRow) int {
	if key == "" {
		return 0
	}
	title := key
	if i := strings.Index(title, ":"); i >= 0 {
		title = title[:i]
	}
	words := map[string]bool{}
	for _, w := range strings.Fields(title) {
		words[w] = true
	}
	out := 0
	for _, k := range known {
		hit := true
		for _, w := range strings.Fields(k.DedupeKey) {
			if !words[w] {
				hit = false
				break
			}
		}
		if !hit {
			continue
		}
		if k.Kind == "avoid" {
			return -1
		}
		out = 1
	}
	return out
}

// matchTag reports whether the recipe exhibits the refused feature: fatty is
// fat over 20 g a portion, long is over 60 minutes, spicy is a spicy
// ingredient, ing:<id> is the product itself (DESIGN §4).
func matchTag(tag string, r poolRecipe, ings []pgtype.UUID, spicy map[pgtype.UUID]bool) bool {
	switch tag {
	case FeedbackTagFatty:
		return r.fat != nil && *r.fat > 20
	case FeedbackTagLong:
		return r.totalMin != nil && *r.totalMin > 60
	case FeedbackTagSpicy:
		for _, id := range ings {
			if spicy[id] {
				return true
			}
		}
		return false
	}
	if rest, ok := strings.CutPrefix(tag, FeedbackTagIngredientPrefix); ok {
		if id, err := workspace.ParseID(strings.TrimSpace(rest)); err == nil {
			for _, ing := range ings {
				if ing == id {
					return true
				}
			}
		}
	}
	return false
}

// GeneratePlan fills the week with the deterministic planner and writes the
// result: new dishes, replaced dishes and their leftovers, with the final
// portions computed in Go and written once. Cooked, skipped and past slots
// are never touched; comments stay. When the space enabled the agent
// planner and an agent client is configured, accepted agent assignments are
// pinned and the deterministic planner fills the rest. The sync entry point
// used by service-level callers (MCP/bot/tests); the HTTP API runs the same
// core as an async job (see jobs.go).
func (s *Service) GeneratePlan(ctx context.Context, userID, workspaceID string, in GenerateInput) (Generation, error) {
	return s.generatePlan(ctx, userID, workspaceID, in, nil)
}

func (s *Service) generatePlan(ctx context.Context, userID, workspaceID string, in GenerateInput, progress ProgressFunc) (Generation, error) {
	report := func(stage string, p float64) {
		if progress != nil {
			progress(stage, p)
		}
	}
	if in.Mode != GenerateEmpty && in.Mode != GenerateAll {
		return Generation{}, invalid("Неизвестный режим «%s».", in.Mode)
	}
	if err := checkBalance(in.Balance); err != nil {
		return Generation{}, err
	}
	wid, loc, err := s.planLocation(ctx, userID, workspaceID)
	if err != nil {
		return Generation{}, err
	}
	monday, err := parsePlanDay(in.Week)
	if err != nil && in.Week != "" {
		return Generation{}, err
	}
	if in.Week == "" {
		y, m, d := s.now().In(loc).Date()
		monday = time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
		for monday.Weekday() != time.Monday {
			monday = monday.AddDate(0, 0, -1)
		}
	} else if monday.Weekday() != time.Monday {
		return Generation{}, invalid("Неделя должна начинаться с понедельника.")
	}
	y, m, d := s.now().In(loc).Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	sunday := monday.AddDate(0, 0, 6)
	onlyDay, err := generateDayOf(monday, in.Day)
	if err != nil {
		return Generation{}, err
	}
	seed := randomSeed()
	if in.Seed != nil {
		seed = *in.Seed
	}
	prefs, err := s.Prefs(ctx, userID, workspaceID)
	if err != nil {
		return Generation{}, err
	}
	q := s.st.Queries()
	diets, err := q.ListFoodMemberDiets(ctx, wid)
	if err != nil {
		return Generation{}, fmt.Errorf("list member diets: %w", err)
	}
	weekRows, err := q.ListFoodPlanEntries(ctx, db.ListFoodPlanEntriesParams{
		WorkspaceID: wid,
		Day:         pgtype.Date{Time: monday, Valid: true},
		Day_2:       pgtype.Date{Time: sunday, Valid: true},
	})
	if err != nil {
		return Generation{}, fmt.Errorf("list plan entries: %w", err)
	}
	recentRows, err := q.ListSuggestRecentEntries(ctx, db.ListSuggestRecentEntriesParams{
		WorkspaceID: wid,
		Day:         pgtype.Date{Time: monday.AddDate(0, 0, -suggest.RepeatDays), Valid: true},
		Day_2:       pgtype.Date{Time: sunday.AddDate(0, 0, suggest.RepeatDays), Valid: true},
	})
	if err != nil {
		return Generation{}, fmt.Errorf("list recent entries: %w", err)
	}
	report("Загружаем блюда…", 0.1)
	p, err := s.loadSuggestPool(ctx, wid, suggestMeals(prefs), prefs, diets)
	if err != nil {
		return Generation{}, err
	}
	cands, err := s.scoreCandidates(ctx, userID, workspaceID, wid, p, diets, prefs.Servings)
	if err != nil {
		return Generation{}, err
	}
	report("Оцениваем блюда…", 0.3)
	input := s.suggestInput(monday, today, prefs, p, weekRows, recentRows, cands, seed, in.Mode == GenerateAll, effectiveFiberGoal(prefs, in.Balance), in.Balance, onlyDay)
	agentUsed, agentRounds := false, 0
	var agentAlts map[swapKey][]string
	if prefs.AgentPlanner && s.agentConfigured() {
		pinned, alts, used, rounds := s.agentPlan(ctx, input, prefs, cands, progress)
		input.Kept = append(input.Kept, pinned...)
		agentUsed, agentRounds = used, rounds
		agentAlts = alts
	}
	report("Проверяем и записываем…", 0.9)
	planned := suggest.Plan(input)
	// Ready-made swap options of every written slot: the agent-proposed
	// alternatives first, the deterministic ranking fills up to two with
	// dishes not already standing in the final week.
	swapOpts := generationSwapOptions(planned, cands, input.Recent, prefs, effectiveFiberGoal(prefs, in.Balance), in.Balance, seed, agentAlts)
	by := parseUser(userID)
	written := map[string]pgtype.UUID{}
	var wrote bool
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		// Phase zero removes the planned entries the schedule no longer
		// covers: a planned breakfast/lunch/dinner whose day does not
		// schedule that meal any more (the day was switched off after the
		// entry was planned) would otherwise live forever, because the
		// planner only ever writes scheduled slots. Cooked and skipped
		// entries are history and stay; snack entries are manual on-demand
		// entries and are never generated or deleted here. Deleting a
		// planned cook-ahead cook also deletes its still planned leftovers
		// anywhere in the week; cooked leftovers stay.
		for _, r := range weekRows {
			if r.Status != PlanPlanned || r.Slot == MealSnack {
				continue
			}
			if onlyDay != nil && formatPlanDay(r.Day.Time) != formatPlanDay(*onlyDay) {
				// A single-day run cleans up only its own day; the other
				// days keep even their unscheduled planned entries.
				continue
			}
			if slices.Contains(mealsOfDay(prefs, r.Day.Time), r.Slot) {
				continue
			}
			if r.CookMode == CookModeCook {
				leftovers, err := q.ListFoodPlanLeftovers(ctx, db.ListFoodPlanLeftoversParams{
					WorkspaceID: wid, LeftoverOf: r.ID,
				})
				if err != nil {
					return fmt.Errorf("list leftovers of removed cook: %w", err)
				}
				for _, l := range leftovers {
					if l.Status != PlanPlanned {
						continue
					}
					if _, err := q.DeleteFoodPlanLeftover(ctx, db.DeleteFoodPlanLeftoverParams{
						WorkspaceID: wid, ID: l.ID, LeftoverOf: r.ID,
					}); err != nil {
						return fmt.Errorf("delete leftover of removed cook: %w", err)
					}
					wrote = true
				}
			}
			if _, err := q.DeleteFoodPlanEntry(ctx, db.DeleteFoodPlanEntryParams{
				WorkspaceID: wid,
				Day:         pgtype.Date{Time: r.Day.Time, Valid: true},
				Slot:        r.Slot,
			}); err != nil {
				return fmt.Errorf("delete unscheduled planned entry: %w", err)
			}
			wrote = true
		}
		// Phase one writes every new or replaced dish with its final
		// portions; leftovers of a replaced cook are deleted on the days the
		// planner reuses and promoted elsewhere, so nothing is fixed up
		// afterwards.
		for _, a := range planned.Slots {
			if a.Leftover || a.RecipeID == "" {
				continue
			}
			day := pgtype.Date{Time: a.Day, Valid: true}
			row, err := q.GetFoodPlanEntry(ctx, db.GetFoodPlanEntryParams{WorkspaceID: wid, Day: day, Slot: a.Meal})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("read plan entry: %w", err)
			}
			missing := errors.Is(err, pgx.ErrNoRows)
			rid, err := workspace.ParseID(a.RecipeID)
			if err != nil {
				return fmt.Errorf("parse recipe id: %w", err)
			}
			title := p.titles[rid]
			if missing {
				created, err := q.CreateFoodPlanEntry(ctx, db.CreateFoodPlanEntryParams{
					WorkspaceID: wid, Day: day, Slot: a.Meal, RecipeID: rid,
					TitleSnapshot: title, Servings: int32(a.Servings), UpdatedBy: by,
				})
				if err != nil {
					if isUniqueViolation(err) {
						return &PlanConflictError{Code: CodePlanChanged}
					}
					return fmt.Errorf("create plan entry: %w", err)
				}
				written[a.Day.Format("2006-01-02")+" "+a.Meal] = created.ID
				if err := storeSwapOptionsTx(ctx, q, created.ID, swapOpts[swapKey{day: a.Day.Format("2006-01-02"), slot: a.Meal}]); err != nil {
					return err
				}
				wrote = true
				continue
			}
			if row.Status != PlanPlanned {
				continue
			}
			if row.CookMode == CookModeCook {
				leftovers, err := q.ListFoodPlanLeftovers(ctx, db.ListFoodPlanLeftoversParams{
					WorkspaceID: wid, LeftoverOf: row.ID,
				})
				if err != nil {
					return fmt.Errorf("list leftovers: %w", err)
				}
				targets := map[string]bool{}
				for _, t := range planned.Slots {
					if t.LeftoverOf.Equal(a.Day) && t.CookedMeal() == a.Meal && t.RecipeID != "" {
						targets[t.Day.Format("2006-01-02")+" "+t.Meal] = true
					}
				}
				for _, l := range leftovers {
					if targets[l.Day.Time.Format("2006-01-02")+" "+l.Slot] {
						if _, err := q.DeleteFoodPlanLeftover(ctx, db.DeleteFoodPlanLeftoverParams{
							WorkspaceID: wid, ID: l.ID, LeftoverOf: row.ID,
						}); err != nil {
							return fmt.Errorf("delete leftover: %w", err)
						}
					} else if err := q.PromoteFoodPlanLeftover(ctx, db.PromoteFoodPlanLeftoverParams{
						WorkspaceID: wid, ID: l.ID, LeftoverOf: row.ID,
					}); err != nil {
						return fmt.Errorf("promote leftover: %w", err)
					}
				}
			}
			updated, err := q.UpdateFoodPlanEntry(ctx, db.UpdateFoodPlanEntryParams{
				ID: row.ID, RecipeID: rid, TitleSnapshot: title,
				Servings: int32(a.Servings), UpdatedBy: by,
			})
			if err != nil {
				return fmt.Errorf("update plan entry: %w", err)
			}
			written[a.Day.Format("2006-01-02")+" "+a.Meal] = updated.ID
			if err := storeSwapOptionsTx(ctx, q, updated.ID, swapOpts[swapKey{day: a.Day.Format("2006-01-02"), slot: a.Meal}]); err != nil {
				return err
			}
			wrote = true
		}
		// Phase two clears the leftover days of the written cooks: a planned
		// row there is replaced by the leftovers (mode all), anything else
		// means the slot changed under the run. Only the targets of written
		// cooks are touched, so a skipped cook changes nothing around it.
		for _, a := range planned.Slots {
			if !a.Leftover || a.RecipeID == "" {
				continue
			}
			if _, ok := written[a.LeftoverOf.Format("2006-01-02")+" "+a.CookedMeal()]; !ok {
				continue
			}
			day := pgtype.Date{Time: a.Day, Valid: true}
			row, err := q.GetFoodPlanEntry(ctx, db.GetFoodPlanEntryParams{WorkspaceID: wid, Day: day, Slot: a.Meal})
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return fmt.Errorf("read leftover day: %w", err)
			}
			if row.Status != PlanPlanned || row.CookMode == CookModeLeftover {
				return &PlanConflictError{Code: CodePlanChanged}
			}
			if _, err := q.DeleteFoodPlanEntry(ctx, db.DeleteFoodPlanEntryParams{
				WorkspaceID: wid, Day: day, Slot: a.Meal,
			}); err != nil {
				return fmt.Errorf("clear leftover day: %w", err)
			}
		}
		// Phase three creates the leftovers of the new cooks on the cleared
		// days. A day taken meanwhile lost the race: the run aborts with
		// 409 plan_changed and changes nothing, like a stale single write.
		for _, a := range planned.Slots {
			if !a.Leftover || a.RecipeID == "" {
				continue
			}
			cook, ok := written[a.LeftoverOf.Format("2006-01-02")+" "+a.CookedMeal()]
			if !ok {
				continue
			}
			rid, err := workspace.ParseID(a.RecipeID)
			if err != nil {
				return fmt.Errorf("parse recipe id: %w", err)
			}
			_, err = q.CreateFoodPlanLeftover(ctx, db.CreateFoodPlanLeftoverParams{
				WorkspaceID: wid, Day: pgtype.Date{Time: a.Day, Valid: true}, Slot: a.Meal,
				RecipeID: rid, TitleSnapshot: p.titles[rid],
				Servings: int32(a.Servings), LeftoverOf: cook, UpdatedBy: by,
			})
			if err != nil {
				if isUniqueViolation(err) {
					return &PlanConflictError{Code: CodePlanChanged}
				}
				return fmt.Errorf("create leftover: %w", err)
			}
			wrote = true
		}
		return nil
	})
	if err != nil {
		return Generation{}, err
	}
	out := Generation{Week: formatPlanDay(monday), Seed: seed, Entries: []PlanEntry{}, Reasons: []SlotReason{}, AgentUsed: agentUsed, AgentRounds: agentRounds}
	for _, a := range planned.Slots {
		if a.RecipeID == "" {
			// A slot the planner could not fill: report the reason only for
			// an empty slot, a kept dish needs no excuse.
			empty, err := s.slotEmpty(ctx, wid, a.Day, a.Meal)
			if err != nil {
				return Generation{}, err
			}
			if empty {
				out.Reasons = append(out.Reasons, SlotReason{
					Day: formatPlanDay(a.Day), Slot: a.Meal, Reasons: a.Reasons,
				})
			}
			continue
		}
		entry, err := s.freshEntry(ctx, wid, a.Day, a.Meal, userID, workspaceID)
		if err != nil {
			return Generation{}, err
		}
		if entry == nil {
			continue
		}
		out.Entries = append(out.Entries, *entry)
		id := a.RecipeID
		out.Reasons = append(out.Reasons, SlotReason{
			Day: formatPlanDay(a.Day), Slot: a.Meal, RecipeID: &id, Reasons: a.Reasons,
		})
	}
	if wrote {
		s.notify(ctx, workspaceID, NotifyPlan)
		// Placed dishes get their step markup in the background, as a
		// hand-placed one does (DESIGN §3).
		ids := make([]string, 0, len(out.Entries))
		for _, e := range out.Entries {
			if e.RecipeID != nil && e.LeftoverOf == nil {
				ids = append(ids, *e.RecipeID)
			}
		}
		s.triggerMarkupIDs(ids)
	}
	return out, nil
}

// slotEmpty reports whether the slot holds no entry.
func (s *Service) slotEmpty(ctx context.Context, wid pgtype.UUID, day time.Time, slot string) (bool, error) {
	_, err := s.st.Queries().GetFoodPlanEntry(ctx, db.GetFoodPlanEntryParams{
		WorkspaceID: wid, Day: pgtype.Date{Time: day, Valid: true}, Slot: slot,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("read plan entry: %w", err)
	}
	return false, nil
}

// suggestInput maps the week, the standing entries and the scored pool to the
// pure planner input.
func (s *Service) suggestInput(monday, today time.Time, prefs Prefs, p *pool, weekRows []db.ListFoodPlanEntriesRow, recentRows []db.ListSuggestRecentEntriesRow, cands []suggest.Candidate, seed int64, replacePlanned bool, fiberGoal int, balance string, onlyDay *time.Time) suggest.Input {
	in := suggest.Input{
		Today: today, Servings: prefs.Servings,
		WeekdayMaxMin: prefs.WeekdayMaxMin, WeekendMaxMin: prefs.WeekendMaxMin, BreakfastMaxMin: prefs.BreakfastMaxMin, FiberGoalG: fiberGoal, Balance: balance,
		CuisinesPrefer: prefs.CuisinesPrefer, CuisinesAvoid: prefs.CuisinesAvoid,
		Candidates: cands, Seed: seed, ReplacePlanned: replacePlanned,
		DinnerToLunch: prefs.DinnerToLunch,
	}
	if onlyDay != nil {
		// Single-day run: the planner sees only that day; the standing
		// entries of the other days still seed the weekly balance below.
		in.Days = append(in.Days, suggest.MealDay{Day: *onlyDay, Meals: mealsOfDay(prefs, *onlyDay)})
	} else {
		for i := 0; i < 7; i++ {
			day := monday.AddDate(0, 0, i)
			in.Days = append(in.Days, suggest.MealDay{Day: day, Meals: mealsOfDay(prefs, day)})
		}
	}
	proteinByGroup := map[string]string{}
	for _, c := range cands {
		proteinByGroup[c.Group] = c.Protein
	}
	groupOf := func(id pgtype.UUID) string {
		if i, ok := p.byID[id]; ok {
			return cands[i].Group
		}
		return workspace.FormatID(id)
	}
	dayByID := map[pgtype.UUID]time.Time{}
	slotByID := map[pgtype.UUID]string{}
	for _, r := range weekRows {
		dayByID[r.ID] = r.Day.Time
		slotByID[r.ID] = r.Slot
	}
	for _, r := range weekRows {
		if !r.RecipeID.Valid {
			in.Kept = append(in.Kept, suggest.Kept{
				Day: r.Day.Time, Meal: r.Slot, Status: r.Status,
			})
			continue
		}
		k := suggest.Kept{
			Day: r.Day.Time, Meal: r.Slot, Group: groupOf(r.RecipeID),
			Protein: proteinByGroup[groupOf(r.RecipeID)],
			Status:  r.Status, Leftover: r.CookMode == CookModeLeftover,
		}
		if onlyDay != nil && r.CookMode == CookModeLeftover && formatPlanDay(r.Day.Time) == formatPlanDay(*onlyDay) {
			// A single-day run must not detach a leftover from its cook on
			// another day: reporting it as non-planned keeps the slot out
			// of the fillable set (its cook seeds the balance instead).
			k.Status = PlanCooked
		}
		if r.CookMode == CookModeLeftover && r.LeftoverOf.Valid {
			if d, ok := dayByID[r.LeftoverOf]; ok {
				k.CookDay = d
				k.CookMeal = slotByID[r.LeftoverOf]
			}
		}
		in.Kept = append(in.Kept, k)
	}
	for _, r := range recentRows {
		in.Recent = append(in.Recent, suggest.Recent{
			Group: workspace.FormatID(r.GroupID), Day: r.Day.Time,
		})
	}
	return in
}

// DefaultAlternativesLimit is the classic three replacement candidates.
const DefaultAlternativesLimit = 3

// MaxAlternativesLimit caps the requested candidate count.
const MaxAlternativesLimit = 50

// SlotAlternatives ranks the replacements of one slot: the same pool the
// week planner uses, the standing dish excluded, the best three with
// different proteins when possible. Nothing is written.
func (s *Service) SlotAlternatives(ctx context.Context, userID, workspaceID, day, slot string, seed *int64) (Alternatives, error) {
	return s.SlotAlternativesWithLimit(ctx, userID, workspaceID, day, slot, seed, DefaultAlternativesLimit)
}

// SlotAlternativesWithLimit is SlotAlternatives with a caller-chosen count
// (the scrollable replacement list); a count outside 1..MaxAlternativesLimit
// is invalid, 0 keeps the classic three.
func (s *Service) SlotAlternativesWithLimit(ctx context.Context, userID, workspaceID, day, slot string, seed *int64, limit int) (Alternatives, error) {
	if limit == 0 {
		limit = DefaultAlternativesLimit
	}
	if limit < 1 || limit > MaxAlternativesLimit {
		return Alternatives{}, invalid("Число кандидатов — от 1 до %d.", MaxAlternativesLimit)
	}
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return Alternatives{}, err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return Alternatives{}, workspace.ErrNotFound
	}
	dayTime, err := parsePlanDay(day)
	if err != nil {
		return Alternatives{}, err
	}
	if !validSlot(slot) {
		return Alternatives{}, invalid("Неизвестный приём пищи «%s».", slot)
	}
	q := s.st.Queries()
	diets, err := q.ListFoodMemberDiets(ctx, wid)
	if err != nil {
		return Alternatives{}, fmt.Errorf("list member diets: %w", err)
	}
	prefs, err := s.Prefs(ctx, userID, workspaceID)
	if err != nil {
		return Alternatives{}, err
	}
	p, err := s.loadSuggestPool(ctx, wid, []string{slot}, prefs, diets)
	if err != nil {
		return Alternatives{}, err
	}
	cands, err := s.scoreCandidates(ctx, userID, workspaceID, wid, p, diets, prefs.Servings)
	if err != nil {
		return Alternatives{}, err
	}
	entry, err := s.freshEntry(ctx, wid, dayTime, slot, userID, workspaceID)
	if err != nil {
		return Alternatives{}, err
	}
	var exclude string
	if entry != nil && entry.RecipeID != nil {
		if rid, err := workspace.ParseID(*entry.RecipeID); err == nil {
			if i, ok := p.byID[rid]; ok {
				exclude = cands[i].Group
			} else {
				exclude = *entry.RecipeID
			}
		}
	}
	monday := dayTime
	for monday.Weekday() != time.Monday {
		monday = monday.AddDate(0, 0, -1)
	}
	weekRows, err := q.ListFoodPlanEntries(ctx, db.ListFoodPlanEntriesParams{
		WorkspaceID: wid,
		Day:         pgtype.Date{Time: monday, Valid: true},
		Day_2:       pgtype.Date{Time: monday.AddDate(0, 0, 6), Valid: true},
	})
	if err != nil {
		return Alternatives{}, fmt.Errorf("list plan entries: %w", err)
	}
	taken := map[string]bool{}
	for _, r := range weekRows {
		if r.RecipeID.Valid {
			if i, ok := p.byID[r.RecipeID]; ok {
				taken[cands[i].Group] = true
			} else {
				taken[workspace.FormatID(r.RecipeID)] = true
			}
		}
	}
	recentRows, err := q.ListSuggestRecentEntries(ctx, db.ListSuggestRecentEntriesParams{
		WorkspaceID: wid,
		Day:         pgtype.Date{Time: dayTime.AddDate(0, 0, -suggest.RepeatDays), Valid: true},
		Day_2:       pgtype.Date{Time: dayTime.AddDate(0, 0, suggest.RepeatDays), Valid: true},
	})
	if err != nil {
		return Alternatives{}, fmt.Errorf("list recent entries: %w", err)
	}
	var recent []suggest.Recent
	for _, r := range recentRows {
		recent = append(recent, suggest.Recent{Group: workspace.FormatID(r.GroupID), Day: r.Day.Time})
	}
	useSeed := randomSeed()
	if seed != nil {
		useSeed = *seed
	}
	ranked := suggest.AlternativesN(cands, dayTime, slot, slotLimit(dayTime, slot, prefs), recent, taken, exclude, prefs.CuisinesPrefer, prefs.CuisinesAvoid, effectiveFiberGoal(prefs, BalanceDefault), BalanceDefault, useSeed, limit)
	out := Alternatives{Entry: entry, Items: []PlanAlternative{}}
	for _, a := range ranked {
		var totalMin *int
		if a.Candidate.TotalMin != nil {
			v := *a.Candidate.TotalMin
			totalMin = &v
		}
		var cuisine *string
		if a.Candidate.Cuisine != "" {
			v := a.Candidate.Cuisine
			cuisine = &v
		}
		out.Items = append(out.Items, PlanAlternative{
			RecipeID: a.Candidate.ID, Title: a.Candidate.Title, TotalMin: totalMin,
			Servings: prefs.Servings, DishType: a.Candidate.DishType,
			ProteinKind: a.Candidate.Protein, Cuisine: cuisine,
			Course: orEmptyStrings(a.Candidate.Course), Labels: orEmptyStrings(a.Candidate.Labels),
			RatingBayes: a.Candidate.RatingBayes, Views: a.Candidate.Views,
			Reasons: a.Reasons,
		})
	}
	if err := s.fillAlternativePhotos(ctx, out.Items); err != nil {
		return Alternatives{}, err
	}
	return out, nil
}

// fillAlternativePhotos attaches the dish photo to every ranked alternative
// with one query for all of them (never one per recipe).
func (s *Service) fillAlternativePhotos(ctx context.Context, items []PlanAlternative) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]pgtype.UUID, 0, len(items))
	for _, item := range items {
		rid, err := workspace.ParseID(item.RecipeID)
		if err != nil {
			continue
		}
		ids = append(ids, rid)
	}
	rows, err := s.st.Queries().FoodRecipePhotosByIDs(ctx, ids)
	if err != nil {
		return fmt.Errorf("read alternative photos: %w", err)
	}
	byID := make(map[string]db.FoodRecipePhotosByIDsRow, len(rows))
	for _, row := range rows {
		byID[workspace.FormatID(row.ID)] = row
	}
	for i := range items {
		row, ok := byID[items[i].RecipeID]
		if !ok {
			continue
		}
		items[i].Photo = DisplayPhoto(row.Source, row.ImageUrl, s.photoSign)
	}
	return nil
}

// generationSwapOptions computes the stored ready-made alternatives of the
// written slots of one generation run (swap.go): every non-leftover filled
// slot gets up to PlanSwapOptionsCount options — the agent-proposed ones
// (already validated in agentPlan) first, deterministically ranked fill
// after, never a dish already standing in the final week.
func generationSwapOptions(planned suggest.Output, cands []suggest.Candidate, recent []suggest.Recent, prefs Prefs, fiberGoal int, balance string, seed int64, agentAlts map[swapKey][]string) map[swapKey][]string {
	byID := make(map[string]suggest.Candidate, len(cands))
	for _, c := range cands {
		byID[c.ID] = c
	}
	taken := map[string]bool{}
	var targets []swapTarget
	for _, a := range planned.Slots {
		if a.RecipeID == "" {
			continue
		}
		if c, ok := byID[a.RecipeID]; ok {
			taken[c.Group] = true
		} else {
			taken[a.RecipeID] = true
		}
		if !a.Leftover {
			targets = append(targets, swapTarget{day: a.Day, slot: a.Meal, recipeID: a.RecipeID})
		}
	}
	return swapOptionsFromCandidates(cands, recent, taken, targets, agentAlts, prefs, fiberGoal, balance, seed)
}

// storeSwapOptionsTx persists the ready-made options of one written entry.
func storeSwapOptionsTx(ctx context.Context, q *db.Queries, entryID pgtype.UUID, ids []string) error {
	raw, err := encodeSwapIDs(ids)
	if err != nil {
		return err
	}
	if _, err := q.SetFoodPlanEntryAlternatives(ctx, db.SetFoodPlanEntryAlternativesParams{ID: entryID, Alternatives: raw}); err != nil {
		return fmt.Errorf("store swap options: %w", err)
	}
	return nil
}

// dayLimit is the cooking-time limit of a day: weekends use the weekend list.
func dayLimit(day time.Time, prefs Prefs) int {
	if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		return prefs.WeekendMaxMin
	}
	return prefs.WeekdayMaxMin
}

// slotLimit is the cooking-time limit of one slot: breakfasts always use the
// breakfast limit, other meals the day limit.
func slotLimit(day time.Time, slot string, prefs Prefs) int {
	if slot == MealBreakfast {
		if prefs.BreakfastMaxMin > 0 {
			return prefs.BreakfastMaxMin
		}
		return DefaultBreakfastMaxMin
	}
	return dayLimit(day, prefs)
}
