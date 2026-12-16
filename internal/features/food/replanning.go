package food

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/suggest"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Replanning by words (DESIGN §7): the agent cannot write the plan, it
// proposes. This file gives it the missing handle — a whole day rebuilt at
// once. ProposeRegenerateDay runs the deterministic planner dry for one
// day of the week (the same pool, scoring and balance state the real
// generation uses; the dry run is deterministic and does not call the
// agent planner — the household instructions reach the agent through its
// context, and an agent that wants them honoured dish by dish sets slots
// itself via food_propose) and stores the result as a pending proposal of
// plan.set operations guarded by expect_recipe_id, exactly like a
// hand-written agent proposal: nothing is written until a person accepts,
// and a slot changed in between fails the apply with plan_changed. Undoing
// an applied rebuild is the swap options the replace leaves behind (each
// replaced dish becomes the first option of its slot).

// dayPlanAssignments dry-runs the planner for one day and returns the
// assignments to write: non-leftover filled slots of that day.
func (s *Service) dayPlanAssignments(ctx context.Context, userID, workspaceID string, day time.Time) ([]suggest.Assignment, error) {
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return nil, workspace.ErrNotFound
	}
	loc, err := time.LoadLocation(DefaultTimezone)
	if err != nil {
		loc = time.UTC
	}
	if prefs, perr := s.Prefs(ctx, userID, workspaceID); perr == nil && prefs.Timezone != "" {
		if l, lerr := time.LoadLocation(prefs.Timezone); lerr == nil {
			loc = l
		}
	}
	now := s.now().In(loc)
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	monday := day
	for monday.Weekday() != time.Monday {
		monday = monday.AddDate(0, 0, -1)
	}
	sunday := monday.AddDate(0, 0, 6)
	prefs, err := s.Prefs(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	q := s.st.Queries()
	diets, err := q.ListFoodMemberDiets(ctx, wid)
	if err != nil {
		return nil, fmt.Errorf("list member diets: %w", err)
	}
	weekRows, err := q.ListFoodPlanEntries(ctx, db.ListFoodPlanEntriesParams{
		WorkspaceID: wid,
		Day:         pgtype.Date{Time: monday, Valid: true},
		Day_2:       pgtype.Date{Time: sunday, Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("list plan entries: %w", err)
	}
	recentRows, err := q.ListSuggestRecentEntries(ctx, db.ListSuggestRecentEntriesParams{
		WorkspaceID: wid,
		Day:         pgtype.Date{Time: monday.AddDate(0, 0, -suggest.RepeatDays), Valid: true},
		Day_2:       pgtype.Date{Time: sunday.AddDate(0, 0, suggest.RepeatDays), Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("list recent entries: %w", err)
	}
	p, err := s.loadSuggestPool(ctx, wid, suggestMeals(prefs), prefs, diets)
	if err != nil {
		return nil, err
	}
	cands, err := s.scoreCandidates(ctx, userID, workspaceID, wid, p, diets, prefs.Servings)
	if err != nil {
		return nil, err
	}
	in := s.suggestInput(monday, today, prefs, p, weekRows, recentRows, cands, randomSeed(), true, effectiveFiberGoal(prefs, BalanceDefault), BalanceDefault, &day)
	planned := suggest.Plan(in)
	var out []suggest.Assignment
	for _, a := range planned.Slots {
		if a.RecipeID == "" || a.Leftover {
			continue
		}
		out = append(out, a)
	}
	return out, nil
}

// ProposeRegenerateDay creates a pending proposal rebuilding one plan day:
// deterministic dry-run assignments as plan.set ops with expect_recipe_id
// taken from the standing entries. source is "voice" or "mcp"; screen is
// the voice screen (nil for MCP).
func (s *Service) ProposeRegenerateDay(ctx context.Context, userID, workspaceID, dayStr, source string, screen *string) (Proposal, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return Proposal{}, err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return Proposal{}, workspace.ErrNotFound
	}
	day, err := parsePlanDay(dayStr)
	if err != nil {
		return Proposal{}, err
	}
	assignments, err := s.dayPlanAssignments(ctx, userID, workspaceID, day)
	if err != nil {
		return Proposal{}, err
	}
	if len(assignments) == 0 {
		return Proposal{}, invalid("На этот день подбор ничего не нашёл: день прошёл или в расписании нет приёмов пищи.")
	}
	// Current dishes of the week, for the expect guards.
	monday := day
	for monday.Weekday() != time.Monday {
		monday = monday.AddDate(0, 0, -1)
	}
	rows, err := s.st.Queries().ListFoodPlanEntries(ctx, db.ListFoodPlanEntriesParams{
		WorkspaceID: wid,
		Day:         pgtype.Date{Time: monday, Valid: true},
		Day_2:       pgtype.Date{Time: monday.AddDate(0, 0, 6), Valid: true},
	})
	if err != nil {
		return Proposal{}, fmt.Errorf("list plan entries: %w", err)
	}
	current := map[string]string{}
	for _, r := range rows {
		if r.RecipeID.Valid {
			current[formatPlanDay(r.Day.Time)+"/"+r.Slot] = workspace.FormatID(r.RecipeID)
		}
	}
	ops := make([]ProposalOp, 0, len(assignments))
	for _, a := range assignments {
		op := ProposalOp{
			Op:       OpPlanSet,
			Day:      pStrDay(formatPlanDay(a.Day)),
			Slot:     pStrDay(a.Meal),
			RecipeID: pStrDay(a.RecipeID),
		}
		if cur, ok := current[formatPlanDay(a.Day)+"/"+a.Meal]; ok && cur != a.RecipeID {
			op.ExpectRecipeID = pStrDay(cur)
		} else if ok {
			// The dry run kept the standing dish: no op needed. (Still
			// goes through expect so a change in between is reported.)
			op.ExpectRecipeID = pStrDay(cur)
			continue
		}
		ops = append(ops, op)
	}
	if len(ops) == 0 {
		return Proposal{}, invalid("В плане на этот день подбор ничего не меняет.")
	}
	explanation := "Пересобираю день " + dayStr + ": " + formatOpsCount(len(ops)) + "."
	return s.CreateProposal(ctx, userID, workspaceID, ProposalInput{
		Source: source, Screen: screen, Explanation: explanation, Ops: ops,
	})
}

func pStrDay(s string) *string { return &s }

func formatOpsCount(n int) string {
	return fmt.Sprintf("%d %s", n, pluralOps(n))
}

func pluralOps(n int) string {
	if n == 1 {
		return "блюдо"
	}
	if n >= 2 && n <= 4 {
		return "блюда"
	}
	return "блюд"
}
