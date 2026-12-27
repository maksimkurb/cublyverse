package food

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Cook-ahead ("варка впрок", U-3-2, DESIGN §2, §4, §6): when a dish is placed
// the cook may choose "варим ещё на N дней" (N up to MaxLeftoverDays). The
// placed entry becomes the cooked dish (cook_mode = cook) with the portions
// of all its days, and up to N following empty slots of the same meal become
// its leftovers (cook_mode = leftover, leftover_of pointing at the cooked
// entry) with the portions of one day. Occupied slots are skipped, the week
// is never crossed. Leftovers never go to the shopping list themselves
// (F6-2 reads only cook entries); removing, replacing or skipping the cooked
// dish turns its leftovers into ordinary dishes, whose products then show up
// in "Купить".
const (
	// CookModeCook is an entry cooked for its own day (and its leftovers).
	CookModeCook = "cook"
	// CookModeLeftover is an entry eaten as leftovers of another entry.
	CookModeLeftover = "leftover"
)

// MaxLeftoverDays caps cook-ahead: "варим ещё на N дней" with N up to 3
// (DESIGN §10); more is a 400.
const MaxLeftoverDays = 3

// checkLeftoverDays validates the cook-ahead of a PUT: nil keeps the
// leftovers of an unchanged dish as they are, an explicit value rebuilds the
// set to exactly that many days.
func checkLeftoverDays(n *int) (int, error) {
	if n == nil {
		return 0, nil
	}
	if *n < 0 || *n > MaxLeftoverDays {
		return 0, invalid("«Варим ещё» — от 0 до %d дней.", MaxLeftoverDays)
	}
	return *n, nil
}

// LeftoverTargetDays returns up to n calendar days after day for the leftovers
// of the same meal, oldest first. Days where occupied reports true are
// skipped, and the week is never crossed: the walk stops at Sunday, so a
// leftover never spills into the next week. The function is pure (no time
// zone, no database): a date belongs to exactly one Monday-to-Sunday week,
// which is also the week of GET /plan in the time zone of the space. The
// automatic planner (F5-2) reuses it for its own cook-ahead.
func LeftoverTargetDays(day time.Time, n int, occupied func(time.Time) bool) []time.Time {
	if n <= 0 {
		return nil
	}
	var out []time.Time
	for d := 1; len(out) < n; d++ {
		cand := day.AddDate(0, 0, d)
		if cand.Weekday() == time.Monday {
			break
		}
		if occupied != nil && occupied(cand) {
			continue
		}
		out = append(out, cand)
	}
	return out
}

// PromoteLeftoversTx turns the leftovers of a cooked entry into ordinary
// dishes (DESIGN §6): they keep their servings, status and day, only the link
// is cleared and the version grows, so clients holding them see
// 409 plan_changed on their next write. It reports how many entries changed.
// The slot marks of F6-4 (skip) call it when a cooked dish goes away; the
// planner of F5-2 calls it when it rebuilds a week.
func PromoteLeftoversTx(ctx context.Context, q *db.Queries, ws, cook pgtype.UUID) (int64, error) {
	n, err := q.PromoteFoodPlanLeftovers(ctx, db.PromoteFoodPlanLeftoversParams{
		WorkspaceID: ws, LeftoverOf: cook,
	})
	if err != nil {
		return 0, fmt.Errorf("promote leftovers: %w", err)
	}
	return n, nil
}

// placeLeftoversTx creates up to n leftover entries of the cooked dish in the
// following empty slots of the same meal and reports how many were placed.
// The cooked entry keeps the portions of all its days, every leftover keeps
// the portions of one day (daily). A day taken by a concurrent transaction is
// skipped, not an error.
func placeLeftoversTx(ctx context.Context, q *db.Queries, ws pgtype.UUID, cook db.FoodPlanEntry, daily int32, n int, by pgtype.UUID) (int, error) {
	if n <= 0 {
		return 0, nil
	}
	day := cook.Day.Time
	takenRows, err := q.ListFoodPlanSlotDays(ctx, db.ListFoodPlanSlotDaysParams{
		WorkspaceID: ws, Slot: cook.Slot,
		Day:   pgtype.Date{Time: day, Valid: true},
		Day_2: pgtype.Date{Time: day.AddDate(0, 0, 6), Valid: true},
	})
	if err != nil {
		return 0, fmt.Errorf("list slot days: %w", err)
	}
	taken := make(map[string]bool, len(takenRows))
	for _, d := range takenRows {
		taken[formatPlanDay(d.Time)] = true
	}
	placed := 0
	targets := LeftoverTargetDays(day, n, func(t time.Time) bool { return taken[formatPlanDay(t)] })
	for _, cand := range targets {
		_, err := q.CreateFoodPlanLeftover(ctx, db.CreateFoodPlanLeftoverParams{
			WorkspaceID: ws, Day: pgtype.Date{Time: cand, Valid: true}, Slot: cook.Slot,
			RecipeID: cook.RecipeID, TitleSnapshot: cook.TitleSnapshot,
			Servings: daily, LeftoverOf: cook.ID, UpdatedBy: by,
		})
		if err != nil {
			if isUniqueViolation(err) {
				continue
			}
			return placed, fmt.Errorf("create leftover: %w", err)
		}
		placed++
	}
	return placed, nil
}

// placeDinnerCarryoverTx puts one leftover of a cooked dinner into the lunch
// of the next day («ужин доедаем на обед»). It does nothing when the next day
// starts a new week, the lunch is taken, or a concurrent write took it. It
// reports how many leftovers were placed (0 or 1).
func placeDinnerCarryoverTx(ctx context.Context, q *db.Queries, ws pgtype.UUID, cook db.FoodPlanEntry, daily int32, by pgtype.UUID) (int, error) {
	next := cook.Day.Time.AddDate(0, 0, 1)
	if next.Weekday() == time.Monday {
		return 0, nil
	}
	day := pgtype.Date{Time: next, Valid: true}
	if _, err := q.GetFoodPlanEntry(ctx, db.GetFoodPlanEntryParams{WorkspaceID: ws, Day: day, Slot: MealLunch}); err == nil {
		return 0, nil // the lunch is taken
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("read carryover lunch: %w", err)
	}
	_, err := q.CreateFoodPlanLeftover(ctx, db.CreateFoodPlanLeftoverParams{
		WorkspaceID: ws, Day: day, Slot: MealLunch,
		RecipeID: cook.RecipeID, TitleSnapshot: cook.TitleSnapshot,
		Servings: daily, LeftoverOf: cook.ID, UpdatedBy: by,
	})
	if err != nil {
		if isUniqueViolation(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("create dinner carryover: %w", err)
	}
	return 1, nil
}

// PutDinnerOnLunch leaves a portion of the dinner for the lunch of the next
// day («доесть завтра на обед»): the lunch becomes a leftover and the dinner
// grows by the portions of one day, so "Купить" counts them. Unlike the
// automatic carryover it is an explicit wish and may cross into the next week.
//
// An occupied lunch is 409 plan_changed with that lunch as the entry; passing
// its version replaces it. A dinner that is already eaten the next day answers
// unchanged. A cooked dinner keeps its portions: the food is already made.
func (s *Service) PutDinnerOnLunch(ctx context.Context, userID, workspaceID, day string, version, lunchVersion *int) (PlanEntry, error) {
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
	next := dayTime.AddDate(0, 0, 1)
	by := parseUser(userID)
	changed, lunchTaken := false, false
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		dinner, err := lockEntry(ctx, q, wid, dayTime, MealDinner)
		if err != nil {
			return err
		}
		if err := checkEntryVersion(dinner, version); err != nil {
			return err
		}
		if dinner.CookMode != CookModeCook || dinner.Status == PlanSkipped || !dinner.RecipeID.Valid {
			return invalid("Доесть можно только ужин, который готовят.")
		}
		leftovers, err := q.ListFoodPlanLeftovers(ctx, db.ListFoodPlanLeftoversParams{WorkspaceID: wid, LeftoverOf: dinner.ID})
		if err != nil {
			return fmt.Errorf("list leftovers: %w", err)
		}
		lunch, err := lockEntry(ctx, q, wid, next, MealLunch)
		switch {
		case errors.Is(err, ErrRowDeleted):
		case err != nil:
			return err
		case lunch.LeftoverOf == dinner.ID:
			return nil
		case lunch.Status == PlanCooked:
			return invalid("Обед следующего дня уже приготовлен.")
		case lunchVersion == nil || *lunchVersion != int(lunch.Version):
			lunchTaken = true
			return errStaleSlot
		default:
			if lunch.CookMode == CookModeCook {
				if _, err := PromoteLeftoversTx(ctx, q, wid, lunch.ID); err != nil {
					return err
				}
			}
			if _, err := q.DeleteFoodPlanEntry(ctx, db.DeleteFoodPlanEntryParams{WorkspaceID: wid, Day: lunch.Day, Slot: MealLunch}); err != nil {
				return fmt.Errorf("delete the replaced lunch: %w", err)
			}
		}
		daily := dinner.Servings
		if n := int32(len(leftovers)); n > 0 && dinner.Servings%(1+n) == 0 {
			daily = dinner.Servings / (1 + n)
		}
		if _, err := q.CreateFoodPlanLeftover(ctx, db.CreateFoodPlanLeftoverParams{
			WorkspaceID: wid, Day: pgtype.Date{Time: next, Valid: true}, Slot: MealLunch,
			RecipeID: dinner.RecipeID, TitleSnapshot: dinner.TitleSnapshot,
			Servings: daily, LeftoverOf: dinner.ID, UpdatedBy: by,
		}); err != nil {
			if isUniqueViolation(err) {
				lunchTaken = true
				return errStaleSlot
			}
			return fmt.Errorf("create the lunch: %w", err)
		}
		if dinner.Status == PlanPlanned {
			if _, err := q.SetFoodPlanEntryServings(ctx, db.SetFoodPlanEntryServingsParams{
				ID: dinner.ID, Servings: dinner.Servings + daily,
			}); err != nil {
				return fmt.Errorf("scale the dinner: %w", err)
			}
		}
		changed = true
		return nil
	})
	if errors.Is(err, errStaleSlot) {
		conflict := &PlanConflictError{Code: CodePlanChanged}
		at, slot := dayTime, MealDinner
		if lunchTaken {
			at, slot = next, MealLunch
			conflict.Message = "На обед следующего дня уже стоит другое блюдо."
		}
		entry, ferr := s.freshEntry(ctx, wid, at, slot, userID, workspaceID)
		if ferr != nil {
			return PlanEntry{}, ferr
		}
		conflict.Entry = entry
		return PlanEntry{}, conflict
	}
	if err != nil {
		return PlanEntry{}, err
	}
	if changed {
		s.notify(ctx, workspaceID, NotifyPlan)
	}
	return s.readEntry(ctx, wid, dayTime, MealDinner, userID, workspaceID)
}
