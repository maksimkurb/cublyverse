package food

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// DefaultTimezone is the time zone of a space whose settings row is missing.
const DefaultTimezone = "Europe/Moscow"

// Meal slots of a day.
const (
	MealBreakfast = "breakfast"
	MealLunch     = "lunch"
	MealDinner    = "dinner"
	MealSnack     = "snack"
)

// Defaults of the shared settings (DESIGN §2).
const (
	DefaultWeekdayMaxMin   = 45
	DefaultWeekendMaxMin   = 90
	DefaultBreakfastMaxMin = 20
)

// Meals lists the meals generation schedules per day of the week:
// Days[i] is Monday+i (0=Monday..6=Sunday). Each day is a subset of
// breakfast/lunch/dinner; snack is never scheduled (it is placed on demand),
// and an empty day is a day off. Stored as {"days": [[...] x7]} (00041).
type Meals struct {
	Days [][]string `json:"days"`

	// legacyWD/legacyWE hold the pre-00041 weekday/weekend lists while a
	// stored row is being decoded; they are never marshalled back.
	legacyWD []string `json:"-"`
	legacyWE []string `json:"-"`
}

// plannedMeals is the canonical order of the schedulable meals.
var plannedMeals = []string{MealBreakfast, MealLunch, MealDinner}

// defaultMealsDays is the default schedule: every day breakfast, lunch and
// dinner (the old weekday and weekend defaults of DESIGN §2).
func defaultMealsDays() [][]string {
	out := make([][]string, 7)
	for i := range out {
		out[i] = defaultMeals()
	}
	return out
}

// normalizeMealsDays makes a stored schedule safe to read: exactly seven
// non-nil lists, duplicates dropped, canonical breakfast/lunch/dinner
// order, unknown codes (including a legacy snack) dropped. A legacy
// {"weekday","weekend"} shape is converted like migration 00041.
func normalizeMealsDays(m Meals) [][]string {
	days := m.Days
	if len(days) != 7 && (m.legacyWeekday() != nil || m.legacyWeekend() != nil) {
		days = legacyMealsDays(m)
	}
	out := make([][]string, 7)
	for i := 0; i < 7; i++ {
		var day []string
		if i < len(days) {
			day = days[i]
		}
		out[i] = canonicalPlannedMeals(day)
	}
	return out
}

func (m Meals) legacyWeekday() []string { return m.rawLegacy("weekday") }
func (m Meals) legacyWeekend() []string { return m.rawLegacy("weekend") }

// rawLegacy is filled by decodeMeals from a pre-00041 row; it is not part
// of the stored shape.
func (m Meals) rawLegacy(key string) []string {
	if key == "weekday" {
		return m.legacyWD
	}
	return m.legacyWE
}

func legacyMealsDays(m Meals) [][]string {
	wd := canonicalPlannedMeals(m.legacyWeekday())
	we := canonicalPlannedMeals(m.legacyWeekend())
	if m.legacyWeekday() == nil {
		wd = defaultMeals()
	}
	return [][]string{wd, wd, wd, wd, wd, we, we}
}

// canonicalPlannedMeals returns the schedulable meals of list in canonical
// breakfast/lunch/dinner order, without repeats or unknown codes.
func canonicalPlannedMeals(list []string) []string {
	out := []string{}
	for _, meal := range plannedMeals {
		for _, code := range list {
			if code == meal {
				out = append(out, meal)
				break
			}
		}
	}
	return out
}

// decodeMeals reads the stored meals JSON, accepting both the current
// {"days":[...]} shape and the legacy {"weekday","weekend"} one.
func decodeMeals(raw []byte) (Meals, error) {
	var probe struct {
		Days    [][]string `json:"days"`
		Weekday []string   `json:"weekday"`
		Weekend []string   `json:"weekend"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return Meals{}, err
	}
	m := Meals{Days: probe.Days, legacyWD: probe.Weekday, legacyWE: probe.Weekend}
	m.Days = normalizeMealsDays(m)
	return m, nil
}

// Prefs are the shared settings of a food space with every default filled in.
type Prefs struct {
	Timezone  string
	Equipment []string
	Meals     Meals
	// Servings is the number of portions to plan for. ServingsAuto reports that
	// it is the current member count rather than a number somebody set.
	Servings      int
	ServingsAuto  bool
	WeekdayMaxMin int
	WeekendMaxMin int
	// BreakfastMaxMin is the cooking-time limit of breakfasts only, on
	// weekdays and weekends alike.
	BreakfastMaxMin int
	// FiberGoalG is the daily fiber goal in grams the planner scores
	// against; nil means no goal (no fiber bonus, no breakfast flour
	// penalty). A per-run balance=fiber generation falls back to
	// FiberRunGoalG when this is nil.
	FiberGoalG *int
	// CuisinesPrefer defaults to every familiar cuisine, AisleOrder to the
	// order of the aisle table.
	CuisinesPrefer []string
	CuisinesAvoid  []string
	AisleOrder     []string
	// OnboardedAt is nil until the shared part of the questionnaire is done or
	// skipped.
	OnboardedAt *time.Time
	UpdatedAt   *time.Time
	// DinnerToLunch («ужин доедаем на обед»): a cooked dinner leaves one
	// portion of leftovers for the next day's lunch of the same week.
	DinnerToLunch bool
	// AgentPlanner («ИИ-планировщик») asks the configured agent (Hermes) to
	// distribute dishes over the week during generation; Go validates every
	// assignment and the deterministic planner fills the rest.
	AgentPlanner bool
	// PlannerInstructions are the household's free-text wishes for the AI
	// planner; empty when none.
	PlannerInstructions string
	// AgentConfigured is derived, not stored: the agent endpoint
	// (FOOD_AGENT_*) is configured on this server. When false, AgentPlanner
	// has no effect.
	AgentConfigured bool
}

// Note is one remembered remark of a member (DESIGN §2, JSONB shapes).
type Note struct {
	ID       string   `json:"id"`
	Text     string   `json:"text"`
	RecipeID string   `json:"recipe_id,omitempty"`
	Tags     []string `json:"tags"`
	Source   string   `json:"source"`
	At       string   `json:"at"`
}

// Notify says which notifications a member wants; everything is off by default.
type Notify struct {
	Weekly    bool   `json:"weekly"`
	WeeklyAt  string `json:"weekly_at"`
	Morning   bool   `json:"morning"`
	MorningAt string `json:"morning_at"`
}

// MemberPrefs are the personal settings of one member.
type MemberPrefs struct {
	Allergens          []string
	NeverIngredients   []string
	DislikeIngredients []string
	// Never and Dislike are the same entries with names for display.
	Never       []IngredientRef
	Dislike     []IngredientRef
	Notes       []Note
	Notify      Notify
	OnboardedAt *time.Time
	UpdatedAt   *time.Time
}

// defaultNotify is Notify with everything off.
func defaultNotify() Notify {
	return Notify{WeeklyAt: "sun 18:00", MorningAt: "08:00"}
}

// Prefs reads the shared settings of the space. A missing row reads as the
// defaults, so nothing needs creating when a space is made.
func (s *Service) Prefs(ctx context.Context, userID, workspaceID string) (Prefs, error) {
	ws, err := s.Space(ctx, userID, workspaceID)
	if err != nil {
		return Prefs{}, err
	}
	wid, err := workspace.ParseID(ws.ID)
	if err != nil {
		return Prefs{}, err
	}
	q := s.st.Queries()

	out := Prefs{
		Timezone:        DefaultTimezone,
		Equipment:       []string{"stove", "oven", "blender", "mixer"},
		Meals:           Meals{Days: defaultMealsDays()},
		WeekdayMaxMin:   DefaultWeekdayMaxMin,
		WeekendMaxMin:   DefaultWeekendMaxMin,
		BreakfastMaxMin: DefaultBreakfastMaxMin,
		CuisinesAvoid:   []string{},
		ServingsAuto:    true,
		AgentConfigured: s.agentConfigured(),
	}
	row, err := q.GetFoodPrefs(ctx, wid)
	found := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Prefs{}, fmt.Errorf("read food prefs: %w", err)
	}
	var servings *int32
	if found {
		out.Timezone = row.Timezone
		out.Equipment = row.Equipment
		meals, err := decodeMeals(row.Meals)
		if err != nil {
			return Prefs{}, fmt.Errorf("decode meals: %w", err)
		}
		out.Meals = meals
		out.WeekdayMaxMin = int(row.WeekdayMaxMin)
		out.WeekendMaxMin = int(row.WeekendMaxMin)
		out.BreakfastMaxMin = int(row.BreakfastMaxMin)
		if row.FiberGoalG != nil {
			v := int(*row.FiberGoalG)
			out.FiberGoalG = &v
		}
		out.CuisinesAvoid = row.CuisinesAvoid
		out.CuisinesPrefer = row.CuisinesPrefer
		out.AisleOrder = row.AisleOrder
		out.AgentPlanner = row.AgentPlanner
		out.DinnerToLunch = row.DinnerToLunch
		out.PlannerInstructions = row.PlannerInstructions
		if row.OnboardedAt.Valid {
			out.OnboardedAt = &row.OnboardedAt.Time
		}
		updated := row.UpdatedAt
		out.UpdatedAt = &updated
		servings = row.Servings
	}

	if servings != nil {
		out.Servings, out.ServingsAuto = int(*servings), false
	} else {
		members, err := q.CountWorkspaceMembers(ctx, wid)
		if err != nil {
			return Prefs{}, fmt.Errorf("count members: %w", err)
		}
		out.Servings = int(members)
	}
	if out.CuisinesPrefer == nil {
		if out.CuisinesPrefer, err = q.ListFamiliarFoodCuisines(ctx); err != nil {
			return Prefs{}, fmt.Errorf("list familiar cuisines: %w", err)
		}
	}
	if out.AisleOrder == nil {
		if out.AisleOrder, err = q.ListFoodAisleCodes(ctx); err != nil {
			return Prefs{}, fmt.Errorf("list aisles: %w", err)
		}
	}
	return out, nil
}

// MemberPrefs reads the personal settings of the user in the space; a missing
// row reads as the defaults. A member sees only their own.
func (s *Service) MemberPrefs(ctx context.Context, userID, workspaceID string) (MemberPrefs, error) {
	ws, err := s.Space(ctx, userID, workspaceID)
	if err != nil {
		return MemberPrefs{}, err
	}
	wid, err := workspace.ParseID(ws.ID)
	if err != nil {
		return MemberPrefs{}, err
	}
	uid, err := workspace.ParseID(userID)
	if err != nil {
		return MemberPrefs{}, workspace.ErrNotFound
	}
	out := MemberPrefs{
		Allergens:          []string{},
		NeverIngredients:   []string{},
		DislikeIngredients: []string{},
		Never:              []IngredientRef{},
		Dislike:            []IngredientRef{},
		Notes:              []Note{},
		Notify:             defaultNotify(),
	}
	row, err := s.st.Queries().GetFoodMemberPrefs(ctx, db.GetFoodMemberPrefsParams{WorkspaceID: wid, UserID: uid})
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return MemberPrefs{}, fmt.Errorf("read member prefs: %w", err)
	}
	out.Allergens = row.Allergens
	out.NeverIngredients = formatIDs(row.NeverIngredients)
	out.DislikeIngredients = formatIDs(row.DislikeIngredients)
	if out.Never, err = s.ingredientRefs(ctx, row.NeverIngredients); err != nil {
		return MemberPrefs{}, err
	}
	if out.Dislike, err = s.ingredientRefs(ctx, row.DislikeIngredients); err != nil {
		return MemberPrefs{}, err
	}
	if err := json.Unmarshal(row.Notes, &out.Notes); err != nil {
		return MemberPrefs{}, fmt.Errorf("decode notes: %w", err)
	}
	if err := json.Unmarshal(row.Notify, &out.Notify); err != nil {
		return MemberPrefs{}, fmt.Errorf("decode notify: %w", err)
	}
	if row.OnboardedAt.Valid {
		out.OnboardedAt = &row.OnboardedAt.Time
	}
	updated := row.UpdatedAt
	out.UpdatedAt = &updated
	return out, nil
}

func defaultMeals() []string { return []string{MealBreakfast, MealLunch, MealDinner} }

func formatIDs(ids []pgtype.UUID) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, workspace.FormatID(id))
	}
	return out
}
