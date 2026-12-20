package food

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/nutrition"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Plan entry states (DESIGN §2). F6-4 owns the cooked/skipped transitions;
// F5-1 only reads them and resets a replaced dish to planned.
const (
	PlanPlanned = "planned"
	PlanCooked  = "cooked"
	PlanSkipped = "skipped"
)

// Notifier kinds sent when the plan or its comments change (DESIGN §6).
const (
	NotifyPlan        = "plan"
	NotifyPlanComment = "comment"
)

// CodeUnsafeRecipe is the 409 code of a PUT whose dish is unsafe for somebody
// while allow_allergen is missing.
const CodeUnsafeRecipe = "unsafe_recipe"

// MaxCommentRunes is the longest plan comment text.
const MaxCommentRunes = 2000

// PlanConflictError is a 409 on a plan slot: the slot holds something else
// than the client saw. Entry is the fresh state (nil when the slot is empty).
// Message overrides the default screen text for Code when set.
type PlanConflictError struct {
	Code    string
	Entry   *PlanEntry
	Message string
}

func (e *PlanConflictError) Error() string { return "food: conflict " + e.Code }

// UnsafeRecipeError refuses a dish that is unsafe for somebody without an
// explicit allow_allergen. Members names the members it is unsafe for.
type UnsafeRecipeError struct {
	Members []UnsafeMember
}

func (e *UnsafeRecipeError) Error() string { return "food: unsafe recipe" }

var (
	errStaleSlot      = errors.New("food: stale plan slot")
	errConcurrentSlot = errors.New("food: concurrent plan insert")
)

// PlanEntry is one dish in a day slot of the week plan.
type PlanEntry struct {
	ID               string
	Day              string
	Slot             string
	RecipeID         *string
	Title            string
	Servings         int
	CookMode         string
	LeftoverOf       *string
	Status           string
	Version          int
	OffSchedule      bool
	UnsafeFor        []UnsafeMember
	MissingEquipment []string
	Warning          *string
	// Photo is the dish photo for the week tile and the stream snapshot:
	// the placeholder of sources without photos, a signed imageproxy address
	// for a stored photo, nil when the recipe has no photo or is deleted.
	Photo *string
	// Nutrition per portion of the dish (nil when unknown or deleted).
	Kcal    *float64
	Protein *float64
	Fat     *float64
	Carbs   *float64
	// Alternatives are the ready-made swap options of the slot (swap.go):
	// resolved titles, times and photos of the stored recipe ids.
	Alternatives []PlanSwapOption
	// altIDs are the stored option ids before resolution (internal).
	altIDs []string
}

// PlanSummary is the balance of the week over planned dishes.
type PlanSummary struct {
	Total     int
	FiberHigh int
	LowFat    int
	Fish      int
	Legume    int
}

// WeekPlan is the dishes of one week, Monday to Sunday.
type WeekPlan struct {
	Week    string
	Entries []PlanEntry
	Summary PlanSummary
}

// CommentAuthor is who wrote a plan comment.
type CommentAuthor struct {
	UserID      string
	DisplayName string
}

// PlanComment is a comment on a plan day or slot.
type PlanComment struct {
	ID        string
	Day       string
	Slot      *string
	Text      string
	Author    CommentAuthor
	CreatedAt time.Time
}

// validSlot reports whether slot is a meal of the day grid.
func validSlot(slot string) bool {
	switch slot {
	case MealBreakfast, MealLunch, MealDinner, MealSnack:
		return true
	}
	return false
}

// parsePlanDay parses a YYYY-MM-DD calendar day.
func parsePlanDay(day string) (time.Time, error) {
	t, err := time.Parse("2006-01-02", day)
	if err != nil {
		return time.Time{}, invalid("Неверная дата «%s».", day)
	}
	return t, nil
}

func formatPlanDay(t time.Time) string { return t.Format("2006-01-02") }

// planLocation checks the space and returns its time zone for week boundaries.
func (s *Service) planLocation(ctx context.Context, userID, workspaceID string) (pgtype.UUID, *time.Location, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return pgtype.UUID{}, nil, err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return pgtype.UUID{}, nil, workspace.ErrNotFound
	}
	tz := DefaultTimezone
	if row, err := s.st.Queries().GetFoodPrefs(ctx, wid); err == nil {
		tz = row.Timezone
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, nil, fmt.Errorf("read food prefs: %w", err)
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	return wid, loc, nil
}

// planWeekRange resolves the week to its Monday. An empty week is the current
// week in the time zone of the space; anything but a Monday is rejected.
func (s *Service) planWeekRange(ctx context.Context, userID, workspaceID, week string) (wid pgtype.UUID, monday time.Time, err error) {
	wid, loc, err := s.planLocation(ctx, userID, workspaceID)
	if err != nil {
		return pgtype.UUID{}, time.Time{}, err
	}
	if week == "" {
		y, m, d := s.now().In(loc).Date()
		monday = time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
		for monday.Weekday() != time.Monday {
			monday = monday.AddDate(0, 0, -1)
		}
		return wid, monday, nil
	}
	monday, err = parsePlanDay(week)
	if err != nil {
		return pgtype.UUID{}, time.Time{}, err
	}
	if monday.Weekday() != time.Monday {
		return pgtype.UUID{}, time.Time{}, invalid("Неделя должна начинаться с понедельника.")
	}
	return wid, monday, nil
}

// DefaultWeek returns the Monday of the current week in the time zone of the
// space. The stream uses it when ?week= is missing.
func (s *Service) DefaultWeek(ctx context.Context, userID, workspaceID string) (string, error) {
	_, monday, err := s.planWeekRange(ctx, userID, workspaceID, "")
	if err != nil {
		return "", err
	}
	return formatPlanDay(monday), nil
}

// mealsOfDay returns the scheduled meals for the day from the per-day
// schedule: Days is Monday..Sunday, so the index is (weekday+6)%7 with
// Go's Sunday=0. A missing or short schedule yields no meals.
func mealsOfDay(prefs Prefs, day time.Time) []string {
	index := (int(day.Weekday()) + 6) % 7
	if index < 0 || index >= len(prefs.Meals.Days) {
		return nil
	}
	return prefs.Meals.Days[index]
}

// recipeSafety is what the unsafe check needs per recipe.
type recipeSafety struct {
	title      string
	allergens  []string
	allMatched bool
	lines      []db.FoodRecipeCardLinesRow
}

// unsafeForMembers lists the diets the recipe is unsafe for: an allergen of
// theirs, their "never eat" hit by id or by raw text, or an unrecognised line
// while they have an allergy (DESIGN §4). neverNames maps ingredient ids to
// names for the text check; it is loaded once per request.
func unsafeForMembers(diets []db.ListFoodMemberDietsRow, r recipeSafety, neverNames map[pgtype.UUID]string) []UnsafeMember {
	var out []UnsafeMember
	for _, m := range diets {
		if nutrition.Unsafe(nutrition.AllergenResult{Allergens: r.allergens, AllMatched: r.allMatched}, m.Allergens) {
			out = append(out, UnsafeMember{UserID: workspace.FormatID(m.UserID), DisplayName: displayNameOf(m.DisplayName)})
			continue
		}
		never := map[pgtype.UUID]bool{}
		for _, id := range m.NeverIngredients {
			never[id] = true
		}
		if len(never) == 0 {
			continue
		}
		var names []string
		for id := range never {
			if name, ok := neverNames[id]; ok {
				names = append(names, name)
			}
		}
		hit := false
		if r.title != "" && len(names) > 0 && neverInText(r.title, names) {
			hit = true
		}
		for _, l := range r.lines {
			if l.IngredientID.Valid && never[l.IngredientID] {
				hit = true
				break
			}
			if l.IngredientID.Valid && len(names) > 0 && neverInText(l.Raw, names) {
				hit = true
				break
			}
		}
		if hit {
			out = append(out, UnsafeMember{UserID: workspace.FormatID(m.UserID), DisplayName: displayNameOf(m.DisplayName)})
		}
	}
	return out
}

// neverNames loads the names of every never-eat ingredient of the diets.
func (s *Service) neverNames(ctx context.Context, diets []db.ListFoodMemberDietsRow) (map[pgtype.UUID]string, error) {
	var ids []pgtype.UUID
	seen := map[pgtype.UUID]bool{}
	for _, m := range diets {
		for _, id := range m.NeverIngredients {
			if !seen[id] {
				seen[id], ids = true, append(ids, id)
			}
		}
	}
	out := map[pgtype.UUID]string{}
	if len(ids) == 0 {
		return out, nil
	}
	named, err := s.st.Queries().FoodIngredientNamesByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read never names: %w", err)
	}
	for _, n := range named {
		out[n.ID] = n.Name
	}
	return out, nil
}

// entryWarning composes the screen warning: who the dish is unsafe for,
// whether the source is off, and which equipment the space has not got.
func entryWarning(unsafeFor []UnsafeMember, sourceOff bool, equipNames []string) *string {
	w := cardWarning(unsafeFor, sourceOff)
	var parts []string
	if w != nil {
		parts = append(parts, *w)
	}
	if len(equipNames) > 0 {
		parts = append(parts, "Нет посуды: "+strings.Join(equipNames, ", ")+".")
	}
	if len(parts) == 0 {
		return nil
	}
	joined := strings.Join(parts, " ")
	return &joined
}

// missingEquipment lists the recipe equipment the space has not got.
func missingEquipment(recipe []string, prefs Prefs) []string {
	have := map[string]bool{}
	for _, code := range prefs.Equipment {
		have[code] = true
	}
	var out []string
	for _, code := range recipe {
		if !have[code] && !slices.Contains(out, code) {
			out = append(out, code)
		}
	}
	return out
}

// equipmentNames resolves equipment codes to screen names, falling back to
// the code itself.
func equipmentNames(ctx context.Context, q *db.Queries, codes []string) (map[string]string, error) {
	out := map[string]string{}
	if len(codes) == 0 {
		return out, nil
	}
	rows, err := q.FoodEquipmentNames(ctx, codes)
	if err != nil {
		return nil, fmt.Errorf("read equipment names: %w", err)
	}
	for _, r := range rows {
		out[r.Code] = r.Name
	}
	for _, code := range codes {
		if _, ok := out[code]; !ok {
			out[code] = code
		}
	}
	return out, nil
}

// planDish is everything the week view needs about one standing dish.
type planDish struct {
	title     string
	safety    recipeSafety
	equipment []string
	labels    []string
	protein   string
	sourceOff bool
	source    string
	imageURL  *string
	kcal      *float64
	proteinG  *float64
	fatG      *float64
	carbsG    *float64
}

// loadPlanDish reads the dish data of one recipe (workspace.ErrNotFound when
// it is unknown to the space).
func loadPlanDish(ctx context.Context, q *db.Queries, wid, rid pgtype.UUID) (planDish, error) {
	row, err := q.FoodRecipeCardByID(ctx, db.FoodRecipeCardByIDParams{ID: rid, WorkspaceID: wid})
	if errors.Is(err, pgx.ErrNoRows) {
		return planDish{}, workspace.ErrNotFound
	}
	if err != nil {
		return planDish{}, fmt.Errorf("read recipe: %w", err)
	}
	lines, err := q.FoodRecipeCardLines(ctx, rid)
	if err != nil {
		return planDish{}, fmt.Errorf("read ingredients: %w", err)
	}
	equip, err := q.FoodRecipeCardEquipment(ctx, rid)
	if err != nil {
		return planDish{}, fmt.Errorf("read equipment: %w", err)
	}
	return planDish{
		title:     row.Title,
		safety:    recipeSafety{title: row.Title, allergens: row.Allergens, allMatched: row.AllMatched, lines: lines},
		equipment: equip,
		labels:    row.Labels,
		protein:   row.ProteinKind,
		sourceOff: !row.SourceEnabled,
		source:    row.Source,
		imageURL:  row.ImageUrl,
		kcal:      row.Kcal,
		proteinG:  row.Protein,
		fatG:      row.Fat,
		carbsG:    row.Carbs,
	}, nil
}

// planContext is the space data every plan read needs.
type planContext struct {
	prefs  Prefs
	diets  []db.ListFoodMemberDietsRow
	never  map[pgtype.UUID]string
	names  map[string]string
	dishes map[pgtype.UUID]planDish
}

// loadPlanContext reads the prefs, diets and dish data of the recipes. A
// recipe that disappeared (or is unknown) has no dish: the entry lives on
// its title without dish data.
func (s *Service) loadPlanContext(ctx context.Context, q *db.Queries, wid pgtype.UUID, recipeIDs []pgtype.UUID, userID, workspaceID string) (planContext, error) {
	prefs, err := s.Prefs(ctx, userID, workspaceID)
	if err != nil {
		return planContext{}, err
	}
	diets, err := q.ListFoodMemberDiets(ctx, wid)
	if err != nil {
		return planContext{}, fmt.Errorf("list member diets: %w", err)
	}
	never, err := s.neverNames(ctx, diets)
	if err != nil {
		return planContext{}, err
	}
	seen := map[pgtype.UUID]bool{}
	dishes := make(map[pgtype.UUID]planDish, len(recipeIDs))
	var equipCodes []string
	equipSeen := map[string]bool{}
	for _, rid := range recipeIDs {
		if !rid.Valid || seen[rid] {
			continue
		}
		seen[rid] = true
		dish, err := loadPlanDish(ctx, q, wid, rid)
		if errors.Is(err, workspace.ErrNotFound) {
			continue
		}
		if err != nil {
			return planContext{}, err
		}
		dishes[rid] = dish
		for _, code := range missingEquipment(dish.equipment, prefs) {
			if !equipSeen[code] {
				equipSeen[code], equipCodes = true, append(equipCodes, code)
			}
		}
	}
	names, err := equipmentNames(ctx, q, equipCodes)
	if err != nil {
		return planContext{}, err
	}
	return planContext{prefs: prefs, diets: diets, never: never, names: names, dishes: dishes}, nil
}

// buildEntry renders one stored row for the screen. sign maps a stored recipe
// photo to the address the client shows (nil reads as no proxy: photo-less
// sources still report their placeholder).
func buildEntry(day time.Time, slot string, rowID pgtype.UUID, title string, servings int32, cookMode string, leftoverOf pgtype.UUID, status string, version int32, recipeID pgtype.UUID, dish *planDish, sign func(string) string, pc planContext, altIDs ...[]string) PlanEntry {
	out := PlanEntry{
		ID: workspace.FormatID(rowID), Day: formatPlanDay(day), Slot: slot,
		Title: title, Servings: int(servings), Status: status, Version: int(version),
		CookMode: cookMode, UnsafeFor: []UnsafeMember{}, MissingEquipment: []string{},
		Alternatives: []PlanSwapOption{},
	}
	if len(altIDs) > 0 {
		out.altIDs = altIDs[0]
	}
	if leftoverOf.Valid {
		id := workspace.FormatID(leftoverOf)
		out.LeftoverOf = &id
	}
	// Snack is on demand, never scheduled: a snack entry is a normal manual
	// entry, not an off-schedule one.
	if slot != MealSnack && !slices.Contains(mealsOfDay(pc.prefs, day), slot) {
		out.OffSchedule = true
	}
	if !recipeID.Valid || dish == nil {
		return out
	}
	id := workspace.FormatID(recipeID)
	out.RecipeID = &id
	out.Photo = DisplayPhoto(dish.source, dish.imageURL, sign)
	out.Kcal, out.Protein, out.Fat, out.Carbs = dish.kcal, dish.proteinG, dish.fatG, dish.carbsG
	out.UnsafeFor = unsafeForMembers(pc.diets, dish.safety, pc.never)
	for _, code := range missingEquipment(dish.equipment, pc.prefs) {
		out.MissingEquipment = append(out.MissingEquipment, code)
	}
	equipNames := make([]string, 0, len(out.MissingEquipment))
	for _, code := range out.MissingEquipment {
		equipNames = append(equipNames, pc.names[code])
	}
	out.Warning = entryWarning(out.UnsafeFor, dish.sourceOff, equipNames)
	return out
}

// summarize counts the planned dishes by labels and protein.
func summarize(entries []PlanEntry, dishes map[pgtype.UUID]planDish, ids []pgtype.UUID) PlanSummary {
	var out PlanSummary
	for i, e := range entries {
		if e.Status != PlanPlanned {
			continue
		}
		out.Total++
		if i >= len(ids) || !ids[i].Valid {
			continue
		}
		dish, ok := dishes[ids[i]]
		if !ok {
			continue
		}
		if slices.Contains(dish.labels, "fiber_high") {
			out.FiberHigh++
		}
		if slices.Contains(dish.labels, "low_fat") {
			out.LowFat++
		}
		switch dish.protein {
		case "fish":
			out.Fish++
		case "legume":
			out.Legume++
		}
	}
	return out
}

// WeekPlan returns the dishes of the week, Monday to Sunday.
func (s *Service) WeekPlan(ctx context.Context, userID, workspaceID, week string) (WeekPlan, error) {
	wid, monday, err := s.planWeekRange(ctx, userID, workspaceID, week)
	if err != nil {
		return WeekPlan{}, err
	}
	sunday := monday.AddDate(0, 0, 6)
	q := s.st.Queries()
	rows, err := q.ListFoodPlanEntries(ctx, db.ListFoodPlanEntriesParams{
		WorkspaceID: wid,
		Day:         pgtype.Date{Time: monday, Valid: true},
		Day_2:       pgtype.Date{Time: sunday, Valid: true},
	})
	if err != nil {
		return WeekPlan{}, fmt.Errorf("list plan entries: %w", err)
	}
	var recipeIDs []pgtype.UUID
	for _, r := range rows {
		if r.RecipeID.Valid {
			recipeIDs = append(recipeIDs, r.RecipeID)
		}
	}
	pc, err := s.loadPlanContext(ctx, q, wid, recipeIDs, userID, workspaceID)
	if err != nil {
		return WeekPlan{}, err
	}
	entries := make([]PlanEntry, 0, len(rows))
	ids := make([]pgtype.UUID, 0, len(rows))
	for _, r := range rows {
		var dish *planDish
		if d, ok := pc.dishes[r.RecipeID]; ok {
			dish = &d
		}
		entries = append(entries, buildEntry(r.Day.Time, r.Slot, r.ID, r.TitleSnapshot, r.Servings, r.CookMode, r.LeftoverOf, r.Status, r.Version, r.RecipeID, dish, s.photoSign, pc, parseSwapIDs(r.Alternatives)))
		ids = append(ids, r.RecipeID)
	}
	// Ready-made swap options: entries planned before they were stored get
	// theirs computed in the background (one pool load ranks the whole
	// catalogue — seconds; a week read must stay fast). The backfill
	// persists the options and notifies, so subscribed clients refetch and
	// the chips appear; this response simply carries none yet. A failure to
	// resolve the stored options likewise degrades to a plan without them
	// instead of failing the read.
	s.scheduleSwapBackfill(userID, workspaceID, entries)
	if err := s.attachSwapOptions(ctx, q, entries); err != nil {
		slog.WarnContext(ctx, "food week plan: swap options unavailable", slog.String("error", err.Error()))
		for i := range entries {
			entries[i].Alternatives = []PlanSwapOption{}
		}
	}
	return WeekPlan{Week: formatPlanDay(monday), Entries: entries, Summary: summarize(entries, pc.dishes, ids)}, nil
}

// checkServings validates the portions of a new or replaced dish.
func checkServings(servings *int, fallback int) (int, error) {
	if servings == nil {
		return fallback, nil
	}
	if *servings < minCardServings || *servings > maxCardServings {
		return 0, invalid("Порций должно быть от %d до %d.", minCardServings, maxCardServings)
	}
	return *servings, nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// freshEntry reads the current state of a slot for a 409 answer: nil when the
// slot is empty.
func (s *Service) freshEntry(ctx context.Context, wid pgtype.UUID, day time.Time, slot, userID, workspaceID string) (*PlanEntry, error) {
	q := s.st.Queries()
	row, err := q.GetFoodPlanEntry(ctx, db.GetFoodPlanEntryParams{
		WorkspaceID: wid, Day: pgtype.Date{Time: day, Valid: true}, Slot: slot,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read plan entry: %w", err)
	}
	var recipeIDs []pgtype.UUID
	if row.RecipeID.Valid {
		recipeIDs = append(recipeIDs, row.RecipeID)
	}
	pc, err := s.loadPlanContext(ctx, q, wid, recipeIDs, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	var dish *planDish
	if d, ok := pc.dishes[row.RecipeID]; ok {
		dish = &d
	}
	out := buildEntry(row.Day.Time, row.Slot, row.ID, row.TitleSnapshot, row.Servings, row.CookMode, row.LeftoverOf, row.Status, row.Version, row.RecipeID, dish, s.photoSign, pc, parseSwapIDs(row.Alternatives))
	attached := []PlanEntry{out}
	if err := s.attachSwapOptions(ctx, q, attached); err != nil {
		return nil, err
	}
	out.Alternatives = attached[0].Alternatives
	return &out, nil
}

// SetPlanSlot puts a recipe into the slot or replaces the dish that is
// there. leftoverDays is the cook-ahead ("варим ещё на N дней"): on a new or
// changed dish up to that many following empty slots of the same meal become
// leftovers; the same recipe keeps its leftovers (their portions follow
// servings, the set grows to leftoverDays when it was given and larger).
// Replacing or deleting a cooked dish turns its leftovers into ordinary
// dishes (PromoteLeftoversTx, shared with the skip of F6-4).
func (s *Service) SetPlanSlot(ctx context.Context, userID, workspaceID, day, slot, recipeID string, servings *int, version *int, allowAllergen bool, leftoverDays *int) (PlanEntry, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return PlanEntry{}, err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return PlanEntry{}, workspace.ErrNotFound
	}
	dayTime, err := parsePlanDay(day)
	if err != nil {
		return PlanEntry{}, err
	}
	if !validSlot(slot) {
		return PlanEntry{}, invalid("Неизвестный приём пищи «%s».", slot)
	}
	wantAhead, err := checkLeftoverDays(leftoverDays)
	if err != nil {
		return PlanEntry{}, err
	}
	rid, err := workspace.ParseID(recipeID)
	if err != nil {
		return PlanEntry{}, workspace.ErrNotFound
	}
	q := s.st.Queries()
	dish, err := loadPlanDish(ctx, q, wid, rid)
	if err != nil {
		return PlanEntry{}, err
	}
	prefs, err := s.Prefs(ctx, userID, workspaceID)
	if err != nil {
		return PlanEntry{}, err
	}
	daily, err := checkServings(servings, prefs.Servings)
	if err != nil {
		return PlanEntry{}, err
	}
	diets, err := q.ListFoodMemberDiets(ctx, wid)
	if err != nil {
		return PlanEntry{}, fmt.Errorf("list member diets: %w", err)
	}
	never, err := s.neverNames(ctx, diets)
	if err != nil {
		return PlanEntry{}, err
	}
	if unsafeFor := unsafeForMembers(diets, dish.safety, never); len(unsafeFor) > 0 && !allowAllergen {
		return PlanEntry{}, &UnsafeRecipeError{Members: unsafeFor}
	}
	missing := missingEquipment(dish.equipment, prefs)
	names, err := equipmentNames(ctx, q, missing)
	if err != nil {
		return PlanEntry{}, err
	}
	pc := planContext{prefs: prefs, diets: diets, never: never, names: names}
	// An explicit leftover_days (even 0) overrides the space's dinner carryover.
	carry := prefs.DinnerToLunch && slot == MealDinner && leftoverDays == nil &&
		slices.Contains(mealsOfDay(prefs, dayTime.AddDate(0, 0, 1)), MealLunch)

	by := parseUser(userID)
	dayDate := pgtype.Date{Time: dayTime, Valid: true}
	var out PlanEntry
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		row, err := q.GetFoodPlanEntry(ctx, db.GetFoodPlanEntryParams{WorkspaceID: wid, Day: dayDate, Slot: slot})
		if errors.Is(err, pgx.ErrNoRows) {
			created, err := q.CreateFoodPlanEntry(ctx, db.CreateFoodPlanEntryParams{
				WorkspaceID: wid, Day: dayDate, Slot: slot, RecipeID: rid,
				TitleSnapshot: dish.title, Servings: int32(daily), UpdatedBy: by,
			})
			if err != nil {
				if isUniqueViolation(err) {
					return errConcurrentSlot
				}
				return fmt.Errorf("create plan entry: %w", err)
			}
			if err := s.scaleCookTx(ctx, q, pc, created, &dish, int32(daily), wantAhead, carry, by, &out); err != nil {
				return err
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("read plan entry: %w", err)
		}
		if version == nil || *version != int(row.Version) {
			return errStaleSlot
		}
		if row.CookMode == CookModeCook && row.RecipeID.Valid && row.RecipeID == rid {
			if err := s.rescaleCookTx(ctx, q, pc, row, &dish, int32(daily), wantAhead, leftoverDays != nil, by, &out); err != nil {
				return err
			}
			keptAlts := pruneSwapIDs(parseSwapIDs(row.Alternatives), recipeID)
			raw, err := encodeSwapIDs(keptAlts)
			if err != nil {
				return err
			}
			if _, err := q.SetFoodPlanEntryAlternatives(ctx, db.SetFoodPlanEntryAlternativesParams{ID: row.ID, Alternatives: raw}); err != nil {
				return fmt.Errorf("store swap options: %w", err)
			}
			out.altIDs = keptAlts
			return nil
		}
		if row.CookMode == CookModeCook {
			if _, err := PromoteLeftoversTx(ctx, q, wid, row.ID); err != nil {
				return err
			}
		}
		updated, err := q.UpdateFoodPlanEntry(ctx, db.UpdateFoodPlanEntryParams{
			ID: row.ID, RecipeID: rid, TitleSnapshot: dish.title,
			Servings: int32(daily), UpdatedBy: by,
		})
		if err != nil {
			return fmt.Errorf("update plan entry: %w", err)
		}
		if err := s.scaleCookTx(ctx, q, pc, updated, &dish, int32(daily), wantAhead, carry, by, &out); err != nil {
			return err
		}
		// The replaced dish becomes the first ready-made option, so it can
		// be swapped back in one tap.
		replaced := ""
		if row.RecipeID.Valid {
			replaced = workspace.FormatID(row.RecipeID)
		}
		newAlts := withReplacedAhead(parseSwapIDs(row.Alternatives), replaced, recipeID)
		raw, err := encodeSwapIDs(newAlts)
		if err != nil {
			return err
		}
		if _, err := q.SetFoodPlanEntryAlternatives(ctx, db.SetFoodPlanEntryAlternativesParams{ID: updated.ID, Alternatives: raw}); err != nil {
			return fmt.Errorf("store swap options: %w", err)
		}
		out.altIDs = newAlts
		return nil
	})
	if errors.Is(err, errStaleSlot) || errors.Is(err, errConcurrentSlot) {
		entry, ferr := s.freshEntry(ctx, wid, dayTime, slot, userID, workspaceID)
		if ferr != nil {
			return PlanEntry{}, ferr
		}
		return PlanEntry{}, &PlanConflictError{Code: CodePlanChanged, Entry: entry}
	}
	if err != nil {
		return PlanEntry{}, err
	}
	attached := []PlanEntry{out}
	if err := s.attachSwapOptions(ctx, s.st.Queries(), attached); err != nil {
		return PlanEntry{}, err
	}
	out.Alternatives = attached[0].Alternatives
	s.notify(ctx, workspaceID, NotifyPlan)
	// The recipe may have no step markup yet: mark it up in the background.
	// The request never waits for the LLM.
	s.triggerMarkup(rid)
	return out, nil
}

// scaleCookTx places the leftover set of a fresh or replaced cooked dish and
// scales its portions to all its days. out receives the cooked entry.
func (s *Service) scaleCookTx(ctx context.Context, q *db.Queries, pc planContext, cook db.FoodPlanEntry, dish *planDish, daily int32, wantAhead int, carry bool, by pgtype.UUID, out *PlanEntry) error {
	placed, err := placeLeftoversTx(ctx, q, cook.WorkspaceID, cook, daily, wantAhead, by)
	if err != nil {
		return err
	}
	if carry && placed == 0 {
		// «Ужин доедаем на обед»: one portion goes to the next day's lunch.
		if placed, err = placeDinnerCarryoverTx(ctx, q, cook.WorkspaceID, cook, daily, by); err != nil {
			return err
		}
	}
	if placed > 0 {
		scaled, err := q.SetFoodPlanEntryServings(ctx, db.SetFoodPlanEntryServingsParams{
			ID: cook.ID, Servings: daily * int32(1+placed),
		})
		if err != nil {
			return fmt.Errorf("scale cook servings: %w", err)
		}
		cook = scaled
	}
	*out = buildEntry(cook.Day.Time, cook.Slot, cook.ID, cook.TitleSnapshot, cook.Servings, cook.CookMode, cook.LeftoverOf, cook.Status, cook.Version, cook.RecipeID, dish, s.photoSign, pc)
	return nil
}

// rescaleCookTx follows a portions change of a cooked dish: the leftovers
// stay linked and take the portions of one day in the same transaction, while
// the cooked dish keeps the portions of all its days. An explicit
// leftover_days reconciles the set instead: leftovers past it become ordinary
// dishes, missing ones are placed in the following empty slots.
func (s *Service) rescaleCookTx(ctx context.Context, q *db.Queries, pc planContext, cook db.FoodPlanEntry, dish *planDish, daily int32, wantAhead int, rebuild bool, by pgtype.UUID, out *PlanEntry) error {
	leftovers, err := q.ListFoodPlanLeftovers(ctx, db.ListFoodPlanLeftoversParams{
		WorkspaceID: cook.WorkspaceID, LeftoverOf: cook.ID,
	})
	if err != nil {
		return fmt.Errorf("list leftovers: %w", err)
	}
	kept := len(leftovers)
	if rebuild {
		kept = wantAhead
		for _, extra := range leftovers[min(kept, len(leftovers)):] {
			if err := q.PromoteFoodPlanLeftover(ctx, db.PromoteFoodPlanLeftoverParams{
				WorkspaceID: cook.WorkspaceID, ID: extra.ID, LeftoverOf: cook.ID,
			}); err != nil {
				return fmt.Errorf("promote extra leftover: %w", err)
			}
		}
		if extra := wantAhead - len(leftovers); extra > 0 {
			grown, err := placeLeftoversTx(ctx, q, cook.WorkspaceID, cook, daily, extra, by)
			if err != nil {
				return err
			}
			kept = len(leftovers) + grown
		}
	}
	updated, err := q.UpdateFoodPlanEntry(ctx, db.UpdateFoodPlanEntryParams{
		ID: cook.ID, RecipeID: cook.RecipeID, TitleSnapshot: cook.TitleSnapshot,
		Servings: daily * int32(1+kept), UpdatedBy: by,
	})
	if err != nil {
		return fmt.Errorf("update plan entry: %w", err)
	}
	if _, err := q.SetFoodPlanLeftoverServings(ctx, db.SetFoodPlanLeftoverServingsParams{
		WorkspaceID: cook.WorkspaceID, LeftoverOf: cook.ID, Servings: daily,
	}); err != nil {
		return fmt.Errorf("rescale leftovers: %w", err)
	}
	*out = buildEntry(updated.Day.Time, updated.Slot, updated.ID, updated.TitleSnapshot, updated.Servings, updated.CookMode, updated.LeftoverOf, updated.Status, updated.Version, updated.RecipeID, dish, s.photoSign, pc)
	return nil
}

// ClearPlanSlot removes the dish from the slot. A passed version must match;
// clearing an empty slot changes nothing. Deleting a cooked dish turns its
// leftovers into ordinary dishes (their products then show up in "Купить");
// deleting a leftover leaves the cooked dish as it is.
func (s *Service) ClearPlanSlot(ctx context.Context, userID, workspaceID, day, slot string, version *int) error {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return workspace.ErrNotFound
	}
	dayTime, err := parsePlanDay(day)
	if err != nil {
		return err
	}
	if !validSlot(slot) {
		return invalid("Неизвестный приём пищи «%s».", slot)
	}
	dayDate := pgtype.Date{Time: dayTime, Valid: true}
	cleared := false
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		row, err := q.GetFoodPlanEntry(ctx, db.GetFoodPlanEntryParams{WorkspaceID: wid, Day: dayDate, Slot: slot})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read plan entry: %w", err)
		}
		if version != nil && *version != int(row.Version) {
			return errStaleSlot
		}
		if row.CookMode == CookModeCook {
			if _, err := PromoteLeftoversTx(ctx, q, wid, row.ID); err != nil {
				return err
			}
		}
		n, err := q.DeleteFoodPlanEntry(ctx, db.DeleteFoodPlanEntryParams{WorkspaceID: wid, Day: dayDate, Slot: slot})
		if err != nil {
			return fmt.Errorf("delete plan entry: %w", err)
		}
		cleared = n > 0
		return nil
	})
	if errors.Is(err, errStaleSlot) {
		entry, ferr := s.freshEntry(ctx, wid, dayTime, slot, userID, workspaceID)
		if ferr != nil {
			return ferr
		}
		return &PlanConflictError{Code: CodePlanChanged, Entry: entry}
	}
	if err != nil {
		return err
	}
	if cleared {
		s.notify(ctx, workspaceID, NotifyPlan)
	}
	return nil
}

// PlanComments returns the comments of the week, oldest first.
func (s *Service) PlanComments(ctx context.Context, userID, workspaceID, week string) ([]PlanComment, error) {
	wid, monday, err := s.planWeekRange(ctx, userID, workspaceID, week)
	if err != nil {
		return nil, err
	}
	sunday := monday.AddDate(0, 0, 6)
	rows, err := s.st.Queries().ListFoodPlanComments(ctx, db.ListFoodPlanCommentsParams{
		WorkspaceID: wid,
		Day:         pgtype.Date{Time: monday, Valid: true},
		Day_2:       pgtype.Date{Time: sunday, Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("list plan comments: %w", err)
	}
	out := make([]PlanComment, 0, len(rows))
	for _, r := range rows {
		out = append(out, PlanComment{
			ID: workspace.FormatID(r.ID), Day: formatPlanDay(r.Day.Time), Slot: r.Slot,
			Text:      r.Text,
			Author:    CommentAuthor{UserID: workspace.FormatID(r.UserID), DisplayName: r.DisplayName},
			CreatedAt: r.CreatedAt,
		})
	}
	return out, nil
}

// AddPlanComment leaves a comment on a day (slot nil) or on one slot.
func (s *Service) AddPlanComment(ctx context.Context, userID, workspaceID, day string, slot *string, text string) (PlanComment, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return PlanComment{}, err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return PlanComment{}, workspace.ErrNotFound
	}
	uid, err := workspace.ParseID(userID)
	if err != nil {
		return PlanComment{}, workspace.ErrNotFound
	}
	dayTime, err := parsePlanDay(day)
	if err != nil {
		return PlanComment{}, err
	}
	if slot != nil && !validSlot(*slot) {
		return PlanComment{}, invalid("Неизвестный приём пищи «%s».", *slot)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return PlanComment{}, invalid("Комментарий не может быть пустым.")
	}
	if len([]rune(text)) > MaxCommentRunes {
		return PlanComment{}, invalid("Комментарий слишком длинный (максимум %d символов).", MaxCommentRunes)
	}
	row, err := s.st.Queries().CreateFoodPlanComment(ctx, db.CreateFoodPlanCommentParams{
		WorkspaceID: wid, Day: pgtype.Date{Time: dayTime, Valid: true}, Slot: slot,
		UserID: uid, Text: text,
	})
	if err != nil {
		return PlanComment{}, fmt.Errorf("create plan comment: %w", err)
	}
	name := ""
	if diets, err := s.st.Queries().ListFoodMemberDiets(ctx, wid); err == nil {
		for _, m := range diets {
			if m.UserID == uid && m.DisplayName != nil {
				name = *m.DisplayName
			}
		}
	} else {
		return PlanComment{}, fmt.Errorf("list member diets: %w", err)
	}
	s.notify(ctx, workspaceID, NotifyPlanComment)
	return PlanComment{
		ID: workspace.FormatID(row.ID), Day: formatPlanDay(row.Day.Time), Slot: row.Slot,
		Text:      row.Text,
		Author:    CommentAuthor{UserID: workspace.FormatID(row.UserID), DisplayName: name},
		CreatedAt: row.CreatedAt,
	}, nil
}

// DeletePlanComment deletes the comment; a comment that is gone is
// ErrRowDeleted. Any member may delete any comment.
func (s *Service) DeletePlanComment(ctx context.Context, userID, workspaceID, commentID string) error {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return err
	}
	ws, id, err := parseSpaceRow(workspaceID, commentID)
	if err != nil {
		return err
	}
	n, err := s.st.Queries().DeleteFoodPlanComment(ctx, db.DeleteFoodPlanCommentParams{WorkspaceID: ws, ID: id})
	if err != nil {
		return fmt.Errorf("delete plan comment: %w", err)
	}
	if n == 0 {
		return ErrRowDeleted
	}
	s.notify(ctx, workspaceID, NotifyPlanComment)
	return nil
}
