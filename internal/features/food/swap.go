package food

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/suggest"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Ready-made swap options of a plan slot (DESIGN §4): every filled
// breakfast/lunch/dinner slot carries up to PlanSwapOptionsCount
// alternatives, computed when the week is generated (the agent planner
// proposes them with its assignments, Go validates them the same way, and
// the deterministic ranking fills up whatever is missing). The options are
// stored on the entry as recipe ids (migration 00047); titles, times and
// photos are resolved on read in one query for the whole week. Entries
// planned before the column existed carry none: WeekPlan backfills them
// once, lazily, from the same ranked pool the replacement search uses.
// Swapping to an option (SwapPlanSlot) puts the replaced dish first among
// the options, so swapping back is the same one tap.
const PlanSwapOptionsCount = 2

// PlanSwapOption is one ready-made replacement of a plan entry.
type PlanSwapOption struct {
	RecipeID string
	Title    string
	TotalMin *int
	Photo    *string
}

var (
	errSwapNotOption = errors.New("food: recipe is not a stored swap option")
	errSwapLeftover  = errors.New("food: leftover entries swap together with their cooked dish")
)

// encodeSwapIDs marshals the stored option ids (recipe id strings).
func encodeSwapIDs(ids []string) ([]byte, error) {
	if ids == nil {
		ids = []string{}
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("encode swap options: %w", err)
	}
	return raw, nil
}

// parseSwapIDs reads the stored option ids; a malformed value reads as none
// (the lazy backfill refills it on the next read).
func parseSwapIDs(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}
	var ids []string
	if err := json.Unmarshal(raw, &ids); err != nil {
		return nil
	}
	return ids
}

// pruneSwapIDs drops the current dish, duplicates and blanks, keeping the
// order and at most PlanSwapOptionsCount ids.
func pruneSwapIDs(ids []string, current string) []string {
	out := make([]string, 0, PlanSwapOptionsCount)
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || id == current || seen[id] {
			continue
		}
		seen[id], out = true, append(out, id)
		if len(out) >= PlanSwapOptionsCount {
			break
		}
	}
	return out
}

// withReplacedAhead returns the option list after a dish was replaced: the
// replaced dish first (swap back in one tap), then the previous options,
// capped at PlanSwapOptionsCount.
func withReplacedAhead(previous []string, replaced, current string) []string {
	ids := make([]string, 0, len(previous)+1)
	if replaced != "" {
		ids = append(ids, replaced)
	}
	ids = append(ids, previous...)
	return pruneSwapIDs(ids, current)
}

// swapKey identifies one slot of a week.
type swapKey struct {
	day  string
	slot string
}

// attachSwapOptions resolves the stored option ids of the entries into
// PlanSwapOption values (title, time, photo) with one query for all of
// them. Options pointing at deleted recipes drop out; the standing dish
// itself never appears.
func (s *Service) attachSwapOptions(ctx context.Context, q *db.Queries, entries []PlanEntry) error {
	for i := range entries {
		entries[i].Alternatives = []PlanSwapOption{}
	}
	var ids []pgtype.UUID
	seen := map[pgtype.UUID]bool{}
	for _, e := range entries {
		for _, id := range e.altIDs {
			rid, err := workspace.ParseID(id)
			if err != nil || seen[rid] {
				continue
			}
			seen[rid], ids = true, append(ids, rid)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := q.FoodRecipesBriefByIDs(ctx, ids)
	if err != nil {
		return fmt.Errorf("read swap options: %w", err)
	}
	byID := make(map[string]PlanSwapOption, len(rows))
	for _, r := range rows {
		opt := PlanSwapOption{
			RecipeID: workspace.FormatID(r.ID),
			Title:    r.Title,
			Photo:    DisplayPhoto(r.Source, r.ImageUrl, s.photoSign),
		}
		if r.TotalMin != nil {
			v := int(*r.TotalMin)
			opt.TotalMin = &v
		}
		byID[opt.RecipeID] = opt
	}
	for i := range entries {
		current := ""
		if entries[i].RecipeID != nil {
			current = *entries[i].RecipeID
		}
		for _, id := range pruneSwapIDs(entries[i].altIDs, current) {
			if opt, ok := byID[id]; ok {
				entries[i].Alternatives = append(entries[i].Alternatives, opt)
			}
		}
	}
	return nil
}

// swapOptionsFromCandidates ranks the ready-made options of the given slots
// from an already scored pool: the agent-proposed options first (already
// validated by the caller), then the deterministic ranking fills up to
// PlanSwapOptionsCount with dishes that are not already in the week and
// prefer a different protein (suggest.AlternativesN). targets carry the
// standing recipe id of every slot; taken holds the groups standing in the
// week (the standing dishes included — AlternativesN excludes the slot's
// own group anyway).
func swapOptionsFromCandidates(cands []suggest.Candidate, recent []suggest.Recent, taken map[string]bool, targets []swapTarget, agentOpts map[swapKey][]string, prefs Prefs, fiberGoal int, balance string, seed int64) map[swapKey][]string {
	byID := make(map[string]suggest.Candidate, len(cands))
	for _, c := range cands {
		byID[c.ID] = c
	}
	out := make(map[swapKey][]string, len(targets))
	for _, t := range targets {
		key := swapKey{day: formatPlanDay(t.day), slot: t.slot}
		ids := pruneSwapIDs(agentOpts[key], t.recipeID)
		// An agent option whose group ended up standing in the week (a
		// later assignment took it) is no longer a ready-made option.
		kept := ids[:0]
		groups := map[string]bool{}
		for _, id := range ids {
			c, ok := byID[id]
			if !ok || taken[c.Group] || groups[c.Group] {
				continue
			}
			groups[c.Group] = true
			kept = append(kept, id)
		}
		ids = kept
		if len(ids) < PlanSwapOptionsCount {
			taken2 := make(map[string]bool, len(taken)+len(groups))
			for g := range taken {
				taken2[g] = true
			}
			for g := range groups {
				taken2[g] = true
			}
			exclude := t.recipeID
			if c, ok := byID[t.recipeID]; ok {
				exclude = c.Group
			}
			ranked := suggest.AlternativesN(cands, t.day, t.slot, slotLimit(t.day, t.slot, prefs), recent, taken2, exclude, prefs.CuisinesPrefer, prefs.CuisinesAvoid, fiberGoal, balance, seed, PlanSwapOptionsCount-len(ids)+PlanSwapOptionsCount)
			for _, a := range ranked {
				if len(ids) >= PlanSwapOptionsCount {
					break
				}
				if !slices.Contains(ids, a.Candidate.ID) {
					ids = append(ids, a.Candidate.ID)
				}
			}
		}
		out[key] = pruneSwapIDs(ids, t.recipeID)
	}
	return out
}

// swapTarget is one slot needing ready-made options.
type swapTarget struct {
	day      time.Time
	slot     string
	recipeID string
}

// swapBackfillMissing returns the indexes of entries still lacking stored
// options together with the distinct meals they need pool candidates for.
func swapBackfillMissing(entries []PlanEntry) ([]int, []string) {
	var missing []int
	mealsSeen := map[string]bool{}
	var meals []string
	for i, e := range entries {
		if len(e.altIDs) > 0 || e.RecipeID == nil || e.Status != PlanPlanned || e.CookMode == CookModeLeftover || e.Slot == MealSnack {
			continue
		}
		missing = append(missing, i)
		if !mealsSeen[e.Slot] {
			mealsSeen[e.Slot] = true
			meals = append(meals, e.Slot)
		}
	}
	return missing, meals
}

// scheduleSwapBackfill launches the lazy backfill of one week read in the
// background: scoring the pool takes seconds and a GET must stay fast, so
// the caller returns the plan without the missing options this time; the
// goroutine persists them and notifies NotifyPlan so subscribed clients
// refetch and the chips appear. Concurrent reads of the same week share
// one run. Best effort throughout: every failure is logged inside
// backfillSwapOptions and never reaches the reader.
func (s *Service) scheduleSwapBackfill(userID, workspaceID string, entries []PlanEntry) {
	missing, _ := swapBackfillMissing(entries)
	if len(missing) == 0 {
		return
	}
	key := workspaceID + "|" + entries[missing[0]].Day + "|" + entries[missing[0]].Slot
	s.swapBackfillMu.Lock()
	if s.swapBackfillInFlight == nil {
		s.swapBackfillInFlight = map[string]bool{}
	}
	if s.swapBackfillInFlight[key] {
		s.swapBackfillMu.Unlock()
		return
	}
	s.swapBackfillInFlight[key] = true
	s.swapBackfillMu.Unlock()
	cp := make([]PlanEntry, len(entries))
	copy(cp, entries)
	go func() {
		defer func() {
			s.swapBackfillMu.Lock()
			delete(s.swapBackfillInFlight, key)
			s.swapBackfillMu.Unlock()
		}()
		bg, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		s.backfillSwapOptions(bg, userID, workspaceID, cp)
		for _, i := range missing {
			if len(cp[i].altIDs) > 0 {
				s.notify(bg, workspaceID, NotifyPlan)
				break
			}
		}
	}()
}

// backfillSwapOptions computes and stores the options of entries that have
// none yet (planned before migration 00047, or placed by hand). One pool
// load serves every missing slot of the week. It is best effort: a failure
// leaves the entries without options and the read still succeeds.
func (s *Service) backfillSwapOptions(ctx context.Context, userID, workspaceID string, entries []PlanEntry) {
	missing, meals := swapBackfillMissing(entries)
	if len(missing) == 0 {
		return
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return
	}
	q := s.st.Queries()
	prefs, err := s.Prefs(ctx, userID, workspaceID)
	if err != nil {
		slog.WarnContext(ctx, "food swap backfill: prefs failed", slog.String("error", err.Error()))
		return
	}
	diets, err := q.ListFoodMemberDiets(ctx, wid)
	if err != nil {
		slog.WarnContext(ctx, "food swap backfill: diets failed", slog.String("error", err.Error()))
		return
	}
	p, err := s.loadSuggestPool(ctx, wid, meals, prefs, diets)
	if err != nil {
		slog.WarnContext(ctx, "food swap backfill: pool failed", slog.String("error", err.Error()))
		return
	}
	cands, err := s.scoreCandidates(ctx, userID, workspaceID, wid, p, diets, prefs.Servings)
	if err != nil {
		slog.WarnContext(ctx, "food swap backfill: scoring failed", slog.String("error", err.Error()))
		return
	}
	// The week of the first missing entry bounds the recent window.
	first, _ := time.Parse("2006-01-02", entries[missing[0]].Day)
	monday := first
	for monday.Weekday() != time.Monday {
		monday = monday.AddDate(0, 0, -1)
	}
	weekRows, err := q.ListFoodPlanEntries(ctx, db.ListFoodPlanEntriesParams{
		WorkspaceID: wid,
		Day:         pgtype.Date{Time: monday, Valid: true},
		Day_2:       pgtype.Date{Time: monday.AddDate(0, 0, 6), Valid: true},
	})
	if err != nil {
		slog.WarnContext(ctx, "food swap backfill: entries failed", slog.String("error", err.Error()))
		return
	}
	groupOf := func(id pgtype.UUID) string {
		if i, ok := p.byID[id]; ok {
			return cands[i].Group
		}
		return workspace.FormatID(id)
	}
	taken := map[string]bool{}
	for _, r := range weekRows {
		if r.RecipeID.Valid {
			taken[groupOf(r.RecipeID)] = true
		}
	}
	recentRows, err := q.ListSuggestRecentEntries(ctx, db.ListSuggestRecentEntriesParams{
		WorkspaceID: wid,
		Day:         pgtype.Date{Time: monday.AddDate(0, 0, -suggest.RepeatDays), Valid: true},
		Day_2:       pgtype.Date{Time: monday.AddDate(0, 0, 6+suggest.RepeatDays), Valid: true},
	})
	if err != nil {
		slog.WarnContext(ctx, "food swap backfill: recent failed", slog.String("error", err.Error()))
		return
	}
	var recent []suggest.Recent
	for _, r := range recentRows {
		recent = append(recent, suggest.Recent{Group: workspace.FormatID(r.GroupID), Day: r.Day.Time})
	}
	targets := make([]swapTarget, 0, len(missing))
	for _, i := range missing {
		day, _ := time.Parse("2006-01-02", entries[i].Day)
		targets = append(targets, swapTarget{day: day, slot: entries[i].Slot, recipeID: *entries[i].RecipeID})
	}
	opts := swapOptionsFromCandidates(cands, recent, taken, targets, nil, prefs, effectiveFiberGoal(prefs, BalanceDefault), BalanceDefault, monday.Unix())
	for _, i := range missing {
		key := swapKey{day: entries[i].Day, slot: entries[i].Slot}
		ids := opts[key]
		entries[i].altIDs = ids
		if len(ids) == 0 {
			continue
		}
		entryID, err := workspace.ParseID(entries[i].ID)
		if err != nil {
			continue
		}
		raw, err := encodeSwapIDs(ids)
		if err != nil {
			continue
		}
		recipe, err := workspace.ParseID(*entries[i].RecipeID)
		if err != nil {
			continue
		}
		if _, err := q.BackfillFoodPlanEntryAlternatives(ctx, db.BackfillFoodPlanEntryAlternativesParams{ID: entryID, RecipeID: recipe, Alternatives: raw}); err != nil {
			slog.WarnContext(ctx, "food swap backfill: store failed", slog.String("error", err.Error()))
		}
	}
}

// SwapPlanSlot replaces the standing dish of a slot by one of its stored
// ready-made alternatives. Portions of one day and the cook-ahead are
// preserved: the leftovers of a cooked dish are recreated on the same days
// for the new dish (when every leftover is still planned; history stays —
// cooked or skipped leftovers turn the old ones into ordinary dishes and
// the new set is placed into following empty slots). The replaced dish
// becomes the first alternative (swap back in one tap). A stale version is
// 409 plan_changed with the fresh entry; an unsafe alternative is refused
// as unsafeRecipeError unless allowAllergen — exactly like the manual
// replace flow.
func (s *Service) SwapPlanSlot(ctx context.Context, userID, workspaceID, day, slot, recipeID string, version *int, allowAllergen bool) (PlanEntry, error) {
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

	dayDate := pgtype.Date{Time: dayTime, Valid: true}
	// Entries planned before migration 00047 have no stored options yet:
	// backfill this one slot on demand (one pool load) so the tap works.
	if fresh, ferr := s.freshEntry(ctx, wid, dayTime, slot, userID, workspaceID); ferr == nil && fresh != nil && len(fresh.altIDs) == 0 {
		list := []PlanEntry{*fresh}
		s.backfillSwapOptions(ctx, userID, workspaceID, list)
	}

	by := parseUser(userID)
	var out PlanEntry
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		row, err := q.GetFoodPlanEntry(ctx, db.GetFoodPlanEntryParams{WorkspaceID: wid, Day: dayDate, Slot: slot})
		if errors.Is(err, pgx.ErrNoRows) {
			return errStaleSlot
		}
		if err != nil {
			return fmt.Errorf("read plan entry: %w", err)
		}
		if version == nil || *version != int(row.Version) || row.Status != PlanPlanned {
			return errStaleSlot
		}
		if row.CookMode == CookModeLeftover {
			return errSwapLeftover
		}
		stored := parseSwapIDs(row.Alternatives)
		if !slices.Contains(stored, recipeID) {
			return errSwapNotOption
		}
		oldRecipe := ""
		if row.RecipeID.Valid {
			oldRecipe = workspace.FormatID(row.RecipeID)
		}
		var leftovers []db.FoodPlanEntry
		allPlanned := true
		if row.CookMode == CookModeCook {
			leftovers, err = q.ListFoodPlanLeftovers(ctx, db.ListFoodPlanLeftoversParams{WorkspaceID: wid, LeftoverOf: row.ID})
			if err != nil {
				return fmt.Errorf("list leftovers: %w", err)
			}
			for _, l := range leftovers {
				if l.Status != PlanPlanned {
					allPlanned = false
				}
			}
		}
		daily := int(row.Servings)
		if n := len(leftovers); n > 0 && row.Servings%int32(1+n) == 0 {
			daily = int(row.Servings) / (1 + n)
		}
		if daily < minCardServings {
			daily = prefs.Servings
		}
		if len(leftovers) > 0 {
			if allPlanned {
				for _, l := range leftovers {
					if _, err := q.DeleteFoodPlanLeftover(ctx, db.DeleteFoodPlanLeftoverParams{
						WorkspaceID: wid, ID: l.ID, LeftoverOf: row.ID,
					}); err != nil {
						return fmt.Errorf("delete leftover: %w", err)
					}
				}
			} else if _, err := PromoteLeftoversTx(ctx, q, wid, row.ID); err != nil {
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
		newAlts := withReplacedAhead(stored, oldRecipe, recipeID)
		raw, err := encodeSwapIDs(newAlts)
		if err != nil {
			return err
		}
		if _, err := q.SetFoodPlanEntryAlternatives(ctx, db.SetFoodPlanEntryAlternativesParams{ID: updated.ID, Alternatives: raw}); err != nil {
			return fmt.Errorf("store swap options: %w", err)
		}
		updated.Alternatives = raw
		if len(leftovers) > 0 && allPlanned {
			for _, l := range leftovers {
				if _, err := q.CreateFoodPlanLeftover(ctx, db.CreateFoodPlanLeftoverParams{
					WorkspaceID: wid, Day: l.Day, Slot: slot,
					RecipeID: rid, TitleSnapshot: dish.title,
					Servings: int32(daily), LeftoverOf: updated.ID, UpdatedBy: by,
				}); err != nil {
					if isUniqueViolation(err) {
						return errConcurrentSlot
					}
					return fmt.Errorf("recreate leftover: %w", err)
				}
			}
			if len(leftovers) > 0 {
				scaled, err := q.SetFoodPlanEntryServings(ctx, db.SetFoodPlanEntryServingsParams{
					ID: updated.ID, Servings: int32(daily * (1 + len(leftovers))),
				})
				if err != nil {
					return fmt.Errorf("scale cook servings: %w", err)
				}
				updated = scaled
				updated.Alternatives = raw
			}
		} else if len(leftovers) > 0 {
			if _, err := placeLeftoversTx(ctx, q, wid, updated, int32(daily), len(leftovers), by); err != nil {
				return err
			}
			// placeLeftoversTx may rescale servings through its own
			// update; reread the row so the answer entry is fresh.
			reread, err := q.GetFoodPlanEntry(ctx, db.GetFoodPlanEntryParams{WorkspaceID: wid, Day: dayDate, Slot: slot})
			if err != nil {
				return fmt.Errorf("reread plan entry: %w", err)
			}
			updated = reread
		}
		out = buildEntry(updated.Day.Time, updated.Slot, updated.ID, updated.TitleSnapshot, updated.Servings, updated.CookMode, updated.LeftoverOf, updated.Status, updated.Version, updated.RecipeID, &dish, s.photoSign, pc, parseSwapIDs(updated.Alternatives))
		return nil
	})
	if errors.Is(err, errSwapLeftover) {
		return PlanEntry{}, invalid("Остаток варки впрок меняется вместе с основным блюдом.")
	}
	if errors.Is(err, errSwapNotOption) {
		return PlanEntry{}, invalid("Этого блюда нет среди запасных вариантов слота.")
	}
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
	s.triggerMarkup(rid)
	return out, nil
}
