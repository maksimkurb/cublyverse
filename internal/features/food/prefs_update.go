package food

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/seed"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// NotifyPrefs is the kind sent to the notifier when settings change.
const NotifyPrefs = "prefs"

// CuisineOther is the neutral cuisine: it is never preferred or avoided.
const CuisineOther = "other"

// Limits of the numeric settings.
const (
	maxServings = 100
	maxMinutes  = 1440
	// maxFiberGoalG caps the daily fiber goal of a space, grams.
	maxFiberGoalG = 200
	// maxPlannerInstructions caps the wishes for the AI planner, runes.
	maxPlannerInstructions = 2000
	// FiberRunGoalG is the fiber goal of one generation run that asked for
	// the fiber balance (balance=fiber) in a space without a fiber_goal_g
	// pref: 30 g/day is a typical daily fiber target.
	FiberRunGoalG = 30
)

// ValidationError is a request the service refuses; Message is for the user.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return "food: " + e.Message }

func invalid(format string, args ...any) error {
	return &ValidationError{Message: fmt.Sprintf(format, args...)}
}

// ErrNoteNotFound is returned when the caller has no note with that id.
var ErrNoteNotFound = errors.New("food: note not found")

var (
	weeklyAtRE  = regexp.MustCompile(`^(mon|tue|wed|thu|fri|sat|sun) ([01]\d|2[0-3]):[0-5]\d$`)
	morningAtRE = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
)

// MealsPatch replaces the per-day meal schedule. Days is Monday..Sunday:
// exactly seven lists, each a subset of breakfast/lunch/dinner (snack is
// invalid in the plan prefs); an empty list is a day off.
type MealsPatch struct {
	Days *[][]string
}

// checkMealsDays validates a per-day schedule and returns it normalized:
// exactly seven lists, each only breakfast/lunch/dinner, duplicates
// dropped, canonical breakfast/lunch/dinner order within a day.
func checkMealsDays(days [][]string) ([][]string, error) {
	if len(days) != 7 {
		return nil, invalid("Приёмов пищи должно быть ровно 7 списков — по одному на каждый день недели (понедельник — воскресенье).")
	}
	out := make([][]string, 7)
	for i, day := range days {
		for _, code := range day {
			if code == MealSnack {
				return nil, invalid("Перекус нельзя планировать расписанием: он ставится вручную по запросу.")
			}
			if !slices.Contains(plannedMeals, code) {
				return nil, invalid("Приём пищи «%s» неизвестен.", code)
			}
		}
		out[i] = canonicalPlannedMeals(day)
	}
	return out, nil
}

// PrefsPatch changes the shared settings. A nil field stays as it is; for one
// field the last write wins (DESIGN §2, "Номер версии").
type PrefsPatch struct {
	Timezone        *string
	Equipment       *[]string
	Meals           *MealsPatch
	Servings        *int
	ServingsAuto    bool // return servings to the number of members
	WeekdayMaxMin   *int
	WeekendMaxMin   *int
	BreakfastMaxMin *int
	// FiberGoalG sets the daily fiber goal in grams; FiberGoalClear
	// removes it (the generated client cannot tell an explicit null from
	// an absent field, so clearing has its own flag like ServingsAuto).
	FiberGoalG     *int
	FiberGoalClear bool
	CuisinesPrefer *[]string
	CuisinesAvoid  *[]string
	AisleOrder     *[]string
	// Onboarded marks the shared questionnaire as done or skipped.
	Onboarded bool
	// DinnerToLunch toggles «ужин доедаем на обед».
	DinnerToLunch *bool
	// AgentPlanner toggles the Hermes-assisted planning («ИИ-планировщик»).
	AgentPlanner *bool
	// PlannerInstructions replaces the wishes for the AI planner; "" clears.
	PlannerInstructions *string
}

// NotifyPatch changes the sub-fields of Notify that are not nil.
type NotifyPatch struct {
	Weekly    *bool
	WeeklyAt  *string
	Morning   *bool
	MorningAt *string
}

// MemberPrefsPatch changes the personal settings of the caller.
type MemberPrefsPatch struct {
	Allergens          *[]string
	NeverIngredients   *[]string
	DislikeIngredients *[]string
	Notify             *NotifyPatch
	// Onboarded marks the personal questionnaire as done or skipped.
	Onboarded bool
}

// MemberDiet is what a member does not eat; it is visible to every member.
type MemberDiet struct {
	UserID             string
	DisplayName        string
	Allergens          []string
	NeverIngredients   []string
	DislikeIngredients []string
	// Never and Dislike are the same entries with names for display.
	Never   []IngredientRef
	Dislike []IngredientRef
}

// MemberDiets lists allergies, "never eat" and "dislike" of every current
// member of the space. notes and notify are not part of it. Whoever left the
// space is not listed.
func (s *Service) MemberDiets(ctx context.Context, userID, workspaceID string) ([]MemberDiet, error) {
	ws, err := s.Space(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	wid, err := workspace.ParseID(ws.ID)
	if err != nil {
		return nil, err
	}
	rows, err := s.st.Queries().ListFoodMemberDiets(ctx, wid)
	if err != nil {
		return nil, fmt.Errorf("list member diets: %w", err)
	}
	out := make([]MemberDiet, 0, len(rows))
	for _, row := range rows {
		name := ""
		if row.DisplayName != nil {
			name = *row.DisplayName
		}
		never, err := s.ingredientRefs(ctx, row.NeverIngredients)
		if err != nil {
			return nil, err
		}
		dislike, err := s.ingredientRefs(ctx, row.DislikeIngredients)
		if err != nil {
			return nil, err
		}
		out = append(out, MemberDiet{
			UserID:             workspace.FormatID(row.UserID),
			DisplayName:        name,
			Allergens:          row.Allergens,
			NeverIngredients:   formatIDs(row.NeverIngredients),
			DislikeIngredients: formatIDs(row.DislikeIngredients),
			Never:              never,
			Dislike:            dislike,
		})
	}
	return out, nil
}

// UpdatePrefs changes the shared settings of the space; any member may. The
// row is created with the defaults on the first write.
func (s *Service) UpdatePrefs(ctx context.Context, userID, workspaceID string, patch PrefsPatch) (Prefs, error) {
	ws, err := s.Space(ctx, userID, workspaceID)
	if err != nil {
		return Prefs{}, err
	}
	wid, err := workspace.ParseID(ws.ID)
	if err != nil {
		return Prefs{}, err
	}
	if patch, err = s.checkPrefsPatch(ctx, patch); err != nil {
		return Prefs{}, err
	}

	err = s.st.InTx(ctx, func(q *db.Queries) error {
		if err := q.EnsureFoodPrefs(ctx, wid); err != nil {
			return fmt.Errorf("ensure food prefs: %w", err)
		}
		// The row lock makes concurrent patches of different fields queue up
		// instead of overwriting each other.
		row, err := q.LockFoodPrefs(ctx, wid)
		if err != nil {
			return fmt.Errorf("lock food prefs: %w", err)
		}
		arg := db.UpdateFoodPrefsParams{
			WorkspaceID:         wid,
			Timezone:            row.Timezone,
			Equipment:           row.Equipment,
			Meals:               row.Meals,
			Servings:            row.Servings,
			WeekdayMaxMin:       row.WeekdayMaxMin,
			WeekendMaxMin:       row.WeekendMaxMin,
			BreakfastMaxMin:     row.BreakfastMaxMin,
			FiberGoalG:          row.FiberGoalG,
			CuisinesPrefer:      row.CuisinesPrefer,
			CuisinesAvoid:       row.CuisinesAvoid,
			AisleOrder:          row.AisleOrder,
			OnboardedAt:         row.OnboardedAt,
			AgentPlanner:        row.AgentPlanner,
			DinnerToLunch:       row.DinnerToLunch,
			PlannerInstructions: row.PlannerInstructions,
		}
		if patch.Timezone != nil {
			arg.Timezone = *patch.Timezone
		}
		if patch.Equipment != nil {
			arg.Equipment = *patch.Equipment
		}
		if patch.Meals != nil {
			meals, err := decodeMeals(row.Meals)
			if err != nil {
				return fmt.Errorf("decode meals: %w", err)
			}
			if patch.Meals.Days != nil {
				meals.Days = *patch.Meals.Days
			}
			meals.legacyWD, meals.legacyWE = nil, nil
			if arg.Meals, err = json.Marshal(meals); err != nil {
				return fmt.Errorf("encode meals: %w", err)
			}
		}
		switch {
		case patch.Servings != nil:
			n := int32(*patch.Servings)
			arg.Servings = &n
		case patch.ServingsAuto:
			arg.Servings = nil
		}
		if patch.WeekdayMaxMin != nil {
			arg.WeekdayMaxMin = int32(*patch.WeekdayMaxMin)
		}
		if patch.WeekendMaxMin != nil {
			arg.WeekendMaxMin = int32(*patch.WeekendMaxMin)
		}
		if patch.BreakfastMaxMin != nil {
			arg.BreakfastMaxMin = int32(*patch.BreakfastMaxMin)
		}
		if patch.FiberGoalClear {
			arg.FiberGoalG = nil
		} else if patch.FiberGoalG != nil {
			n := int32(*patch.FiberGoalG)
			arg.FiberGoalG = &n
		}
		if patch.AisleOrder != nil {
			arg.AisleOrder = *patch.AisleOrder
		}
		if patch.PlannerInstructions != nil {
			arg.PlannerInstructions = *patch.PlannerInstructions
		}
		if patch.DinnerToLunch != nil {
			arg.DinnerToLunch = *patch.DinnerToLunch
		}
		if patch.AgentPlanner != nil {
			arg.AgentPlanner = *patch.AgentPlanner
		}
		if err := mergeCuisines(ctx, q, &arg, patch); err != nil {
			return err
		}
		if patch.Onboarded && !arg.OnboardedAt.Valid {
			arg.OnboardedAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
		}
		if err := q.UpdateFoodPrefs(ctx, arg); err != nil {
			return fmt.Errorf("update food prefs: %w", err)
		}
		return nil
	})
	if err != nil {
		return Prefs{}, err
	}
	s.notify(ctx, ws.ID, NotifyPrefs)
	return s.Prefs(ctx, userID, workspaceID)
}

// mergeCuisines applies the cuisine lists of the patch. A cuisine cannot be
// preferred and avoided at once: when only one list is sent, it wins over the
// stored other one.
func mergeCuisines(ctx context.Context, q *db.Queries, arg *db.UpdateFoodPrefsParams, patch PrefsPatch) error {
	if patch.CuisinesPrefer == nil && patch.CuisinesAvoid == nil {
		return nil
	}
	if patch.CuisinesPrefer != nil && patch.CuisinesAvoid != nil {
		for _, code := range *patch.CuisinesPrefer {
			if slices.Contains(*patch.CuisinesAvoid, code) {
				return invalid("Кухня «%s» не может быть и любимой, и нежеланной.", code)
			}
		}
	}
	if patch.CuisinesPrefer != nil {
		arg.CuisinesPrefer = *patch.CuisinesPrefer
		if patch.CuisinesAvoid == nil {
			arg.CuisinesAvoid = without(arg.CuisinesAvoid, *patch.CuisinesPrefer)
		}
	}
	if patch.CuisinesAvoid != nil {
		arg.CuisinesAvoid = *patch.CuisinesAvoid
		if patch.CuisinesPrefer == nil {
			prefer := arg.CuisinesPrefer
			if prefer == nil {
				// The stored NULL means "every familiar cuisine"; it is
				// written out only when an avoided cuisine has to leave it.
				familiar, err := q.ListFamiliarFoodCuisines(ctx)
				if err != nil {
					return fmt.Errorf("list familiar cuisines: %w", err)
				}
				if len(without(familiar, arg.CuisinesAvoid)) == len(familiar) {
					return nil
				}
				prefer = familiar
			}
			arg.CuisinesPrefer = without(prefer, arg.CuisinesAvoid)
		}
	}
	return nil
}

// without returns list minus the codes in drop, in order, never nil.
func without(list, drop []string) []string {
	out := make([]string, 0, len(list))
	for _, code := range list {
		if !slices.Contains(drop, code) {
			out = append(out, code)
		}
	}
	return out
}

// checkPrefsPatch validates the patch against its own limits and against the
// reference tables, and returns it with the lists de-duplicated.
func (s *Service) checkPrefsPatch(ctx context.Context, p PrefsPatch) (PrefsPatch, error) {
	if p.Timezone != nil {
		name := *p.Timezone
		if _, err := time.LoadLocation(name); err != nil || name == "" || name == "Local" {
			return p, invalid("Неизвестный часовой пояс «%s».", name)
		}
	}
	if p.Servings != nil && (*p.Servings < 1 || *p.Servings > maxServings) {
		return p, invalid("Порций должно быть от 1 до %d.", maxServings)
	}
	for _, n := range []*int{p.WeekdayMaxMin, p.WeekendMaxMin, p.BreakfastMaxMin} {
		if n != nil && (*n < 1 || *n > maxMinutes) {
			return p, invalid("Лимит времени — от 1 до %d минут.", maxMinutes)
		}
	}
	if p.Servings != nil && p.ServingsAuto {
		return p, invalid("Порции нельзя задать числом и вернуть к числу участников одновременно.")
	}
	if p.FiberGoalG != nil && (*p.FiberGoalG < 1 || *p.FiberGoalG > maxFiberGoalG) {
		return p, invalid("Цель по клетчатке — от 1 до %d грамм в день.", maxFiberGoalG)
	}
	if p.PlannerInstructions != nil {
		text := strings.TrimSpace(*p.PlannerInstructions)
		if utf8.RuneCountInString(text) > maxPlannerInstructions {
			return p, invalid("Инструкции для ИИ — не длиннее %d символов.", maxPlannerInstructions)
		}
		p.PlannerInstructions = &text
	}
	if p.FiberGoalG != nil && p.FiberGoalClear {
		return p, invalid("Цель по клетчатке нельзя задать числом и убрать одновременно.")
	}
	q := s.st.Queries()
	var err error
	if p.Meals != nil && p.Meals.Days != nil {
		days, err := checkMealsDays(*p.Meals.Days)
		if err != nil {
			return p, err
		}
		p.Meals.Days = &days
	}
	if p.Equipment != nil {
		if p.Equipment, err = s.checkReference(ctx, "Посуда", p.Equipment, q.ListFoodEquipmentCodes, false); err != nil {
			return p, err
		}
	}
	if p.CuisinesPrefer != nil {
		if p.CuisinesPrefer, err = s.checkReference(ctx, "Кухня", p.CuisinesPrefer, q.ListFoodCuisineCodes, true); err != nil {
			return p, err
		}
	}
	if p.CuisinesAvoid != nil {
		if p.CuisinesAvoid, err = s.checkReference(ctx, "Кухня", p.CuisinesAvoid, q.ListFoodCuisineCodes, true); err != nil {
			return p, err
		}
	}
	if p.AisleOrder != nil {
		if p.AisleOrder, err = s.checkReference(ctx, "Отдел", p.AisleOrder, q.ListFoodAisleCodes, false); err != nil {
			return p, err
		}
	}
	return p, nil
}

// checkReference validates codes against the codes list returns.
func (s *Service) checkReference(ctx context.Context, what string, codes *[]string, list func(context.Context) ([]string, error), neutralOther bool) (*[]string, error) {
	known, err := list(ctx)
	if err != nil {
		return nil, fmt.Errorf("list %s codes: %w", what, err)
	}
	if neutralOther {
		for _, code := range *codes {
			if code == CuisineOther {
				return nil, invalid("Кухню «другая» нельзя ни выбрать, ни исключить.")
			}
		}
	}
	checked, err := checkCodes(what, *codes, known)
	if err != nil {
		return nil, err
	}
	return &checked, nil
}

// checkCodes returns codes without repeats, or a ValidationError naming the
// first one that is not in known.
func checkCodes(what string, codes, known []string) ([]string, error) {
	out := make([]string, 0, len(codes))
	for _, code := range codes {
		if !slices.Contains(known, code) {
			return nil, invalid("%s «%s» неизвестна.", what, code)
		}
		if !slices.Contains(out, code) {
			out = append(out, code)
		}
	}
	return out, nil
}

// UpdateMemberPrefs changes the personal settings of the caller. It cannot
// touch anybody else's: the row is always the caller's own.
func (s *Service) UpdateMemberPrefs(ctx context.Context, userID, workspaceID string, patch MemberPrefsPatch) (MemberPrefs, error) {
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
	if patch.Allergens != nil {
		checked, err := checkCodes("Аллерген", *patch.Allergens, seed.Allergens)
		if err != nil {
			return MemberPrefs{}, err
		}
		patch.Allergens = &checked
	}
	var never, dislike []pgtype.UUID
	if patch.NeverIngredients != nil {
		if never, err = s.checkIngredients(ctx, *patch.NeverIngredients); err != nil {
			return MemberPrefs{}, err
		}
	}
	if patch.DislikeIngredients != nil {
		if dislike, err = s.checkIngredients(ctx, *patch.DislikeIngredients); err != nil {
			return MemberPrefs{}, err
		}
	}
	if n := patch.Notify; n != nil {
		if n.WeeklyAt != nil && !weeklyAtRE.MatchString(*n.WeeklyAt) {
			return MemberPrefs{}, invalid("Время недельной сводки — день недели и время, например «sun 18:00».")
		}
		if n.MorningAt != nil && !morningAtRE.MatchString(*n.MorningAt) {
			return MemberPrefs{}, invalid("Время утреннего напоминания — ЧЧ:ММ.")
		}
	}

	err = s.st.InTx(ctx, func(q *db.Queries) error {
		if err := q.EnsureFoodMemberPrefs(ctx, db.EnsureFoodMemberPrefsParams{WorkspaceID: wid, UserID: uid}); err != nil {
			return fmt.Errorf("ensure member prefs: %w", err)
		}
		row, err := q.LockFoodMemberPrefs(ctx, db.LockFoodMemberPrefsParams{WorkspaceID: wid, UserID: uid})
		if err != nil {
			return fmt.Errorf("lock member prefs: %w", err)
		}
		arg := db.UpdateFoodMemberPrefsParams{
			WorkspaceID:        wid,
			UserID:             uid,
			Allergens:          row.Allergens,
			NeverIngredients:   row.NeverIngredients,
			DislikeIngredients: row.DislikeIngredients,
			Notes:              row.Notes,
			Notify:             row.Notify,
			OnboardedAt:        row.OnboardedAt,
		}
		if patch.Allergens != nil {
			arg.Allergens = *patch.Allergens
		}
		if patch.NeverIngredients != nil {
			arg.NeverIngredients = never
		}
		if patch.DislikeIngredients != nil {
			arg.DislikeIngredients = dislike
		}
		if patch.Notify != nil {
			notify := defaultNotify()
			if err := json.Unmarshal(row.Notify, &notify); err != nil {
				return fmt.Errorf("decode notify: %w", err)
			}
			n := patch.Notify
			if n.Weekly != nil {
				notify.Weekly = *n.Weekly
			}
			if n.WeeklyAt != nil {
				notify.WeeklyAt = *n.WeeklyAt
			}
			if n.Morning != nil {
				notify.Morning = *n.Morning
			}
			if n.MorningAt != nil {
				notify.MorningAt = *n.MorningAt
			}
			if arg.Notify, err = json.Marshal(notify); err != nil {
				return fmt.Errorf("encode notify: %w", err)
			}
		}
		if patch.Onboarded && !arg.OnboardedAt.Valid {
			arg.OnboardedAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
		}
		if err := q.UpdateFoodMemberPrefs(ctx, arg); err != nil {
			return fmt.Errorf("update member prefs: %w", err)
		}
		return nil
	})
	if err != nil {
		return MemberPrefs{}, err
	}
	s.notify(ctx, ws.ID, NotifyPrefs)
	return s.MemberPrefs(ctx, userID, workspaceID)
}

// checkIngredients parses ids, drops repeats and checks that each one is a
// confirmed ingredient of the reference table.
func (s *Service) checkIngredients(ctx context.Context, ids []string) ([]pgtype.UUID, error) {
	out := make([]pgtype.UUID, 0, len(ids))
	seen := map[pgtype.UUID]bool{}
	for _, raw := range ids {
		id, err := workspace.ParseID(raw)
		if err != nil {
			return nil, invalid("Некорректный id продукта «%s».", raw)
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return out, nil
	}
	found, err := s.st.Queries().ListExistingFoodIngredients(ctx, out)
	if err != nil {
		return nil, fmt.Errorf("check ingredients: %w", err)
	}
	have := map[pgtype.UUID]bool{}
	for _, id := range found {
		have[id] = true
	}
	for _, id := range out {
		if !have[id] {
			return nil, invalid("Продукт «%s» не найден в справочнике.", workspace.FormatID(id))
		}
	}
	return out, nil
}

// DeleteNote forgets one remembered note of the caller.
func (s *Service) DeleteNote(ctx context.Context, userID, workspaceID, noteID string) error {
	ws, err := s.Space(ctx, userID, workspaceID)
	if err != nil {
		return err
	}
	wid, err := workspace.ParseID(ws.ID)
	if err != nil {
		return err
	}
	uid, err := workspace.ParseID(userID)
	if err != nil {
		return workspace.ErrNotFound
	}
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		row, err := q.LockFoodMemberPrefs(ctx, db.LockFoodMemberPrefsParams{WorkspaceID: wid, UserID: uid})
		if err != nil {
			// No row means no notes.
			return ErrNoteNotFound
		}
		var notes []Note
		if err := json.Unmarshal(row.Notes, &notes); err != nil {
			return fmt.Errorf("decode notes: %w", err)
		}
		kept := slices.DeleteFunc(slices.Clone(notes), func(n Note) bool { return n.ID == noteID })
		if len(kept) == len(notes) {
			return ErrNoteNotFound
		}
		encoded, err := json.Marshal(kept)
		if err != nil {
			return fmt.Errorf("encode notes: %w", err)
		}
		return q.UpdateFoodMemberPrefs(ctx, db.UpdateFoodMemberPrefsParams{
			WorkspaceID: wid, UserID: uid,
			Allergens: row.Allergens, NeverIngredients: row.NeverIngredients,
			DislikeIngredients: row.DislikeIngredients, Notes: encoded,
			Notify: row.Notify, OnboardedAt: row.OnboardedAt,
		})
	})
	if err != nil {
		return err
	}
	s.notify(ctx, ws.ID, NotifyPrefs)
	return nil
}

// removeMemberData is the OnMemberRemoved hook (DESIGN §1, §6). It runs in the
// transaction that removes the membership. The leaver's personal settings and
// their ratings and "never suggest" marks go, so their allergies and marks stop
// applying; what the space owns (plan, favourites, comments, pantry, shopping)
// stays. The departure is announced with pg_notify in the same transaction,
// so the hub of every replica closes the member's streams only when the
// removal commits.
func removeMemberData(ctx context.Context, q *db.Queries, spaceID, userID pgtype.UUID) error {
	if _, err := q.DeleteFoodMemberPrefs(ctx, db.DeleteFoodMemberPrefsParams{WorkspaceID: spaceID, UserID: userID}); err != nil {
		return fmt.Errorf("delete member prefs: %w", err)
	}
	if _, err := q.DeleteFoodMemberFeedback(ctx, db.DeleteFoodMemberFeedbackParams{WorkspaceID: spaceID, UserID: userID}); err != nil {
		return fmt.Errorf("delete member feedback: %w", err)
	}
	if err := q.DeleteFoodShoppingWidgetsForMember(ctx, db.DeleteFoodShoppingWidgetsForMemberParams{WorkspaceID: spaceID, UserID: userID}); err != nil {
		return fmt.Errorf("delete member shopping widgets: %w", err)
	}
	if err := q.DeleteFoodTimerPhone(ctx, db.DeleteFoodTimerPhoneParams{WorkspaceID: spaceID, UserID: userID}); err != nil {
		return fmt.Errorf("delete member timer phone: %w", err)
	}
	if err := q.DeleteFoodShoppingLiveMessagesForMember(ctx, db.DeleteFoodShoppingLiveMessagesForMemberParams{WorkspaceID: spaceID, UserID: userID}); err != nil {
		return fmt.Errorf("delete member shopping live messages: %w", err)
	}
	payload, err := memberRemovedPayload(spaceID, userID)
	if err != nil {
		return err
	}
	if _, err := q.NotifyFood(ctx, payload); err != nil {
		return fmt.Errorf("pg_notify member removed: %w", err)
	}
	return nil
}
