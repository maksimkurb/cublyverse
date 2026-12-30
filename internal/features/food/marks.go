package food

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/units"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Slot marks and the write-off (F6-4, U-3-0, U-4-6, DESIGN §10): cooked with a
// write-off from "Дома", skipped, back to planned, and the move of a skipped
// dish. F5-1 only reads the statuses and resets a replaced dish to planned.

// Write-off actions of one pantry row (DESIGN §10).
const (
	// WriteoffSubtract deducts the amount; without a usable amount the row is
	// marked low instead.
	WriteoffSubtract = "subtract"
	// WriteoffLow marks the row low.
	WriteoffLow = "low"
	// WriteoffOut marks the row out.
	WriteoffOut = "out"
	// WriteoffRemove deletes the row.
	WriteoffRemove = "remove"
)

// Operation kind recorded in food_applied_ops for a cooked mark.
const opPlanCooked = "plan.cooked"

// MaxMoveWeeks is how far a skipped dish moves: its own week and the next one.
const MaxMoveWeeks = 1

var errAlreadyCooked = errors.New("food: entry already cooked")

var errTargetTaken = errors.New("food: target slot taken")

// WriteoffLine is one chosen write-off action of cooked: what to do with one
// "Дома" row. Qty is the amount to deduct in the pantry unit of the row,
// subtract only; nil is the recipe amount scaled to the entry portions.
type WriteoffLine struct {
	PantryID string
	Action   string
	Qty      *float64
}

// CookInput is the cooked mark: the chosen write-off, the version the client
// read, whether an unsafe dish is confirmed, and the deduplication id.
type CookInput struct {
	Lines         []WriteoffLine
	Version       *int
	ConfirmUnsafe bool
	OpID          string
}

// WriteoffProposal is one "Дома" row matched to the ingredients of the
// standing dish. NeedQty/NeedUnit is the scaled recipe amount in the pantry
// unit of the row (nil when it does not convert); Action is always subtract.
type WriteoffProposal struct {
	PantryID     string
	Name         string
	IngredientID *string
	Qty          *float64
	Unit         *string
	Level        string
	Location     string
	ExpiresOn    pgtype.Date
	NeedQty      *float64
	NeedUnit     *string
	Action       string
}

// validateWriteoffLine rejects an unknown action and a quantity that is
// negative or attached to anything but subtract.
func validateWriteoffLine(l WriteoffLine) error {
	switch l.Action {
	case WriteoffSubtract, WriteoffLow, WriteoffOut, WriteoffRemove:
	default:
		return invalid("Неизвестное действие списания «%s».", l.Action)
	}
	if l.Qty != nil {
		if *l.Qty < 0 {
			return invalid("Количество списания не может быть отрицательным.")
		}
		if l.Action != WriteoffSubtract {
			return invalid("Количество задаётся только для «вычесть».")
		}
	}
	if l.PantryID == "" {
		return invalid("Не указана строка «Дома».")
	}
	return nil
}

// lockEntry reads one slot for an update. A slot that is empty (or never had
// a dish) is ErrRowDeleted: there is nothing to mark.
func lockEntry(ctx context.Context, q *db.Queries, wid pgtype.UUID, day time.Time, slot string) (db.FoodPlanEntry, error) {
	row, err := q.GetFoodPlanEntry(ctx, db.GetFoodPlanEntryParams{
		WorkspaceID: wid, Day: pgtype.Date{Time: day, Valid: true}, Slot: slot,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.FoodPlanEntry{}, ErrRowDeleted
	}
	if err != nil {
		return db.FoodPlanEntry{}, fmt.Errorf("read plan entry: %w", err)
	}
	return row, nil
}

// checkEntryVersion compares the version a client read with the stored one. A
// mismatch is the stale-slot sentinel the caller reports as 409 plan_changed.
func checkEntryVersion(row db.FoodPlanEntry, version *int) error {
	if version != nil && *version != int(row.Version) {
		return errStaleSlot
	}
	return nil
}

// entryUnsafeFor loads the dish standing in the slot and reports whose diets
// it violates. A slot without a recipe (or with a deleted one) is safe for
// everybody.
func (s *Service) entryUnsafeFor(ctx context.Context, q *db.Queries, wid pgtype.UUID, row db.FoodPlanEntry) ([]UnsafeMember, error) {
	if !row.RecipeID.Valid {
		return nil, nil
	}
	dish, err := loadPlanDish(ctx, q, wid, row.RecipeID)
	if errors.Is(err, workspace.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	diets, err := q.ListFoodMemberDiets(ctx, wid)
	if err != nil {
		return nil, fmt.Errorf("list member diets: %w", err)
	}
	never, err := s.neverNames(ctx, diets)
	if err != nil {
		return nil, err
	}
	return unsafeForMembers(diets, dish.safety, never), nil
}

// checkUnsafe refuses an unsafe dish without an explicit confirmation.
func checkUnsafe(unsafeFor []UnsafeMember, confirm bool) error {
	if len(unsafeFor) > 0 && !confirm {
		return &UnsafeRecipeError{Members: unsafeFor}
	}
	return nil
}

// ingNeed is the scaled need of one recipe ingredient: the summed quantity in
// its own unit (when every line shares the unit) and the summed weight in
// grams (when known for every line).
type ingNeed struct {
	qty   *float64
	unit  string
	grams *float64
	w     weights
}

// collectNeeds scales the ingredient lines of one recipe to the portions of
// one day: entry servings divided by the recipe servings (a cooked entry
// keeps the portions of all its days, so its leftovers are counted first).
// Lines without an ingredient, and lines with neither quantity nor weight, are
// skipped: there is nothing sensible to deduct for them.
func collectNeeds(ctx context.Context, q *db.Queries, row db.FoodPlanEntry, recipeServings int32) (map[pgtype.UUID]*ingNeed, error) {
	out := map[pgtype.UUID]*ingNeed{}
	if !row.RecipeID.Valid {
		return out, nil
	}
	lines, err := q.FoodRecipeHaveLines(ctx, db.FoodRecipeHaveLinesParams{
		Ids: []pgtype.UUID{row.RecipeID}, WorkspaceID: row.WorkspaceID,
	})
	if err != nil {
		return nil, fmt.Errorf("read recipe lines: %w", err)
	}
	daily := float64(row.Servings)
	if row.CookMode == CookModeCook {
		leftovers, err := q.ListFoodPlanLeftovers(ctx, db.ListFoodPlanLeftoversParams{
			WorkspaceID: row.WorkspaceID, LeftoverOf: row.ID,
		})
		if err != nil {
			return nil, fmt.Errorf("list leftovers: %w", err)
		}
		daily = float64(row.Servings) / float64(1+len(leftovers))
	}
	factor := 1.0
	if recipeServings > 0 {
		factor = daily / float64(recipeServings)
	}
	for _, l := range lines {
		if !l.IngredientID.Valid {
			continue
		}
		if l.Qty == nil && l.Grams == nil {
			continue
		}
		n := out[l.IngredientID]
		if n == nil {
			n = &ingNeed{w: newWeights(l.PieceGrams, l.MlGrams, l.UnitGrams, l.SuggestUnit)}
			out[l.IngredientID] = n
		}
		if l.Qty != nil {
			v := *l.Qty * factor
			unit := ""
			if l.Unit != nil {
				unit = *l.Unit
			}
			if n.qty == nil {
				n.qty, n.unit = &v, unit
			} else if canonUnit(n.unit) == canonUnit(unit) {
				*n.qty += v
			} else {
				n.qty = nil
			}
		}
		if l.Grams != nil {
			v := *l.Grams * factor
			if n.grams == nil {
				n.grams = &v
			} else {
				*n.grams += v
			}
		} else if l.Qty == nil {
			n.grams = nil
		} else if n.grams != nil {
			if g, ok := n.w.grams(*l.Qty*factor, unitOf(l)); ok {
				*n.grams += g
			} else {
				n.grams = nil
			}
		}
	}
	return out, nil
}

func unitOf(l db.FoodRecipeHaveLinesRow) string {
	if l.Unit == nil {
		return ""
	}
	return *l.Unit
}

// fromGrams expresses grams in unit, the reverse of weights.stockGrams: mass and
// volume directly (volume through the weight of a millilitre), a count unit
// through the ingredient's own weight for it, the typical weight, or the
// piece weight; a bare count is the «шт» of «Дома».
func (w weights) fromGrams(grams float64, unit string) (float64, bool) {
	switch canonUnit(unit) {
	case "g":
		return grams, true
	case "kg":
		return grams / 1000, true
	case "ml", "l":
		if w.ml <= 0 {
			return 0, false
		}
		ml := grams / w.ml
		if canonUnit(unit) == "l" {
			return ml / 1000, true
		}
		return ml, true
	case "pcs":
		if w.shop <= 0 {
			return 0, false
		}
		return grams / w.shop, true
	default:
		per := w.unit[canonUnit(unit)]
		if per <= 0 {
			if g, ok := units.DefaultGrams(canonUnit(unit)); ok {
				per = g
			} else {
				per = w.piece
			}
		}
		if per <= 0 {
			return 0, false
		}
		return grams / per, true
	}
}

// needInUnit expresses the scaled need in the pantry unit of a row: the same
// unit directly, otherwise through grams. It reports false when the need does
// not convert (cooking then marks the row low instead of deducting).
func needInUnit(n *ingNeed, rowUnit string) (float64, bool) {
	if n == nil {
		return 0, false
	}
	// Three cloves are not three heads: a count is taken as it is only when a
	// «шт» at home is the piece the recipe counts.
	samePiece := canonUnit(rowUnit) != "pcs" || n.w.shop == n.w.piece
	if n.qty != nil && canonUnit(n.unit) == canonUnit(rowUnit) && samePiece {
		return *n.qty, true
	}
	g := n.grams
	if g == nil && n.qty != nil {
		if gg, ok := n.w.grams(*n.qty, n.unit); ok {
			g = &gg
		}
	}
	if g == nil {
		return 0, false
	}
	return n.w.fromGrams(*g, rowUnit)
}

// recipeServingsOf reads the portions of one visible recipe: nil when the
// recipe is gone (its entry keeps the title but has no portions to scale).
func recipeServingsOf(ctx context.Context, q *db.Queries, wid, rid pgtype.UUID) (int32, error) {
	recipes, err := q.FoodVisibleRecipeServings(ctx, db.FoodVisibleRecipeServingsParams{
		Ids: []pgtype.UUID{rid}, WorkspaceID: wid,
	})
	if err != nil {
		return 0, fmt.Errorf("read recipe servings: %w", err)
	}
	if len(recipes) == 0 || recipes[0].Servings == nil {
		return 0, nil
	}
	return *recipes[0].Servings, nil
}

// markEntry loads the standing entry of a day slot for the screen: an empty
// slot is ErrRowDeleted.
func (s *Service) markEntry(ctx context.Context, userID, workspaceID, day, slot string) (PlanEntry, db.FoodPlanEntry, pgtype.UUID, time.Time, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return PlanEntry{}, db.FoodPlanEntry{}, pgtype.UUID{}, time.Time{}, err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return PlanEntry{}, db.FoodPlanEntry{}, pgtype.UUID{}, time.Time{}, workspace.ErrNotFound
	}
	dayTime, err := parsePlanDay(day)
	if err != nil {
		return PlanEntry{}, db.FoodPlanEntry{}, pgtype.UUID{}, time.Time{}, err
	}
	if !validSlot(slot) {
		return PlanEntry{}, db.FoodPlanEntry{}, pgtype.UUID{}, time.Time{}, invalid("Неизвестный приём пищи «%s».", slot)
	}
	q := s.st.Queries()
	row, err := lockEntry(ctx, q, wid, dayTime, slot)
	if err != nil {
		return PlanEntry{}, db.FoodPlanEntry{}, pgtype.UUID{}, time.Time{}, err
	}
	entry, err := s.freshEntry(ctx, wid, dayTime, slot, userID, workspaceID)
	if err != nil {
		return PlanEntry{}, db.FoodPlanEntry{}, pgtype.UUID{}, time.Time{}, err
	}
	return *entry, row, wid, dayTime, nil
}

// WriteoffPreview matches the pantry rows to the ingredients of the standing
// dish: every matched row with level have or low is proposed checked with
// subtract. Rows that are out, lines without amounts ("по вкусу") and entries
// without a recipe or with leftovers have no write-off.
func (s *Service) WriteoffPreview(ctx context.Context, userID, workspaceID, day, slot string) (PlanEntry, []WriteoffProposal, error) {
	entry, row, wid, _, err := s.markEntry(ctx, userID, workspaceID, day, slot)
	if err != nil {
		return PlanEntry{}, nil, err
	}
	if !row.RecipeID.Valid || row.CookMode == CookModeLeftover {
		return entry, nil, nil
	}
	q := s.st.Queries()
	recipeServings, err := recipeServingsOf(ctx, q, wid, row.RecipeID)
	if err != nil {
		return PlanEntry{}, nil, err
	}
	needs, err := collectNeeds(ctx, q, row, recipeServings)
	if err != nil {
		return PlanEntry{}, nil, err
	}
	if len(needs) == 0 {
		return entry, nil, nil
	}
	pantry, err := q.ListFoodPantryItems(ctx, wid)
	if err != nil {
		return PlanEntry{}, nil, fmt.Errorf("list pantry: %w", err)
	}
	var out []WriteoffProposal
	for _, p := range pantry {
		if !p.IngredientID.Valid || (p.Level != LevelHave && p.Level != LevelLow) {
			continue
		}
		need, ok := needs[p.IngredientID]
		if !ok {
			continue
		}
		unit := ""
		if p.Unit != nil {
			unit = *p.Unit
		}
		item := WriteoffProposal{
			PantryID: workspace.FormatID(p.ID), Name: p.Name,
			Level: p.Level, Location: p.Location, ExpiresOn: p.ExpiresOn,
			Qty: p.Qty, Action: WriteoffSubtract,
		}
		id := workspace.FormatID(p.IngredientID)
		item.IngredientID = &id
		if p.Unit != nil {
			u := *p.Unit
			item.Unit = &u
		}
		if qty, ok := needInUnit(need, unit); ok {
			item.NeedQty, item.NeedUnit = &qty, &unit
		}
		out = append(out, item)
	}
	return entry, out, nil
}

// applyWriteoffLine deducts or marks one locked pantry row. Subtract without
// a usable amount (or on a row without a quantity) marks the row low instead;
// an explicit qty is in the pantry unit of the row. The caller locked every
// row up front, so the check and the change are atomic.
func applyWriteoffLine(ctx context.Context, q *db.Queries, needs map[pgtype.UUID]*ingNeed, row db.FoodPantryItem, l WriteoffLine, by pgtype.UUID) error {
	switch l.Action {
	case WriteoffLow, WriteoffOut:
		_, err := rowOrDeleted(q.SetFoodPantryLevel(ctx, db.SetFoodPantryLevelParams{
			WorkspaceID: row.WorkspaceID, ID: row.ID, Level: l.Action, UpdatedBy: by,
		}))
		return err
	case WriteoffRemove:
		_, err := q.DeleteFoodPantryItem(ctx, db.DeleteFoodPantryItemParams{
			WorkspaceID: row.WorkspaceID, ID: row.ID,
		})
		return err
	}
	var delta *float64
	if l.Qty != nil {
		delta = l.Qty
	} else {
		unit := ""
		if row.Unit != nil {
			unit = *row.Unit
		}
		if qty, ok := needInUnit(needs[row.IngredientID], unit); ok && row.Qty != nil {
			delta = &qty
		}
	}
	if delta == nil || row.Qty == nil {
		_, err := rowOrDeleted(q.SetFoodPantryLevel(ctx, db.SetFoodPantryLevelParams{
			WorkspaceID: row.WorkspaceID, ID: row.ID, Level: LevelLow, UpdatedBy: by,
		}))
		return err
	}
	_, err := rowOrDeleted(q.AdjustFoodPantryQty(ctx, db.AdjustFoodPantryQtyParams{
		WorkspaceID: row.WorkspaceID, ID: row.ID, Delta: -*delta, UpdatedBy: by,
	}))
	return err
}

// CookPlanSlot marks the entry cooked and writes the chosen rows off "Дома"
// in one transaction. A pantry id that is not "Дома" of the space is
// 409 pantry_changed and nothing changes; an empty slot is 404 row_deleted.
// A repeat with the same op_id answers with the current entry; any other
// repeat on a cooked entry is 409 plan_changed. Leftovers are marked without
// a write-off.
func (s *Service) CookPlanSlot(ctx context.Context, userID, workspaceID, day, slot string, in CookInput) (PlanEntry, error) {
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
	for _, l := range in.Lines {
		if err := validateWriteoffLine(l); err != nil {
			return PlanEntry{}, err
		}
	}
	ids := make([]pgtype.UUID, 0, len(in.Lines))
	seen := map[pgtype.UUID]bool{}
	parsed := make([]pgtype.UUID, 0, len(in.Lines))
	for _, l := range in.Lines {
		id, err := workspace.ParseID(l.PantryID)
		if err != nil {
			return PlanEntry{}, invalid("Неизвестная строка «Дома».")
		}
		parsed = append(parsed, id)
		if !seen[id] {
			seen[id], ids = true, append(ids, id)
		}
	}
	opID := in.OpID
	if opID == "" {
		opID = uuid.NewString()
	}
	by := parseUser(userID)
	var replay, wroteOff bool
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		row, err := lockEntry(ctx, q, wid, dayTime, slot)
		if err != nil {
			return err
		}
		done, err := beginOp(ctx, q, wid, opID, opPlanCooked)
		if err != nil {
			return err
		}
		if done {
			replay = true
			return nil
		}
		if err := checkEntryVersion(row, in.Version); err != nil {
			return err
		}
		if row.Status == PlanCooked {
			return errAlreadyCooked
		}
		if unsafeFor, err := s.entryUnsafeFor(ctx, q, wid, row); err != nil {
			return err
		} else if err := checkUnsafe(unsafeFor, in.ConfirmUnsafe); err != nil {
			return err
		}
		if _, err := q.SetFoodPlanEntryStatus(ctx, db.SetFoodPlanEntryStatusParams{
			ID: row.ID, Status: PlanCooked,
		}); err != nil {
			return fmt.Errorf("mark entry cooked: %w", err)
		}
		if row.CookMode == CookModeLeftover || len(in.Lines) == 0 {
			return nil
		}
		locked, err := q.ListFoodPantryItemsForUpdate(ctx, db.ListFoodPantryItemsForUpdateParams{
			WorkspaceID: wid, Ids: ids,
		})
		if err != nil {
			return fmt.Errorf("lock pantry rows: %w", err)
		}
		if len(locked) != len(ids) {
			return NewConflict(CodePantryChanged)
		}
		recipeServings, err := recipeServingsOf(ctx, q, wid, row.RecipeID)
		if err != nil {
			return err
		}
		needs, err := collectNeeds(ctx, q, row, recipeServings)
		if err != nil {
			return err
		}
		byID := make(map[pgtype.UUID]db.FoodPantryItem, len(locked))
		for _, r := range locked {
			byID[r.ID] = r
		}
		for i, l := range in.Lines {
			if err := applyWriteoffLine(ctx, q, needs, byID[parsed[i]], l, by); err != nil {
				return err
			}
		}
		wroteOff = true
		return nil
	})
	if errors.Is(err, errStaleSlot) || errors.Is(err, errAlreadyCooked) {
		entry, ferr := s.freshEntry(ctx, wid, dayTime, slot, userID, workspaceID)
		if ferr != nil {
			return PlanEntry{}, ferr
		}
		conflict := &PlanConflictError{Code: CodePlanChanged, Entry: entry}
		if errors.Is(err, errAlreadyCooked) {
			conflict.Message = "Блюдо уже отмечено приготовленным."
		}
		return PlanEntry{}, conflict
	}
	if err != nil {
		return PlanEntry{}, err
	}
	s.notify(ctx, workspaceID, NotifyPlan)
	if wroteOff && !replay {
		s.notify(ctx, workspaceID, "pantry")
	}
	return s.readEntry(ctx, wid, dayTime, slot, userID, workspaceID)
}

// readEntry loads the standing entry of a day slot for the screen.
func (s *Service) readEntry(ctx context.Context, wid pgtype.UUID, day time.Time, slot, userID, workspaceID string) (PlanEntry, error) {
	entry, err := s.freshEntry(ctx, wid, day, slot, userID, workspaceID)
	if err != nil {
		return PlanEntry{}, err
	}
	if entry == nil {
		return PlanEntry{}, ErrRowDeleted
	}
	return *entry, nil
}

// setEntryStatus marks one slot with a version guard: the status change bumps
// the version, an entry that already has the status answers unchanged.
func (s *Service) setEntryStatus(ctx context.Context, userID, workspaceID, day, slot, status string, version *int, promote bool) (PlanEntry, error) {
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
	var changed bool
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		row, err := lockEntry(ctx, q, wid, dayTime, slot)
		if err != nil {
			return err
		}
		if err := checkEntryVersion(row, version); err != nil {
			return err
		}
		if row.Status == status {
			return nil
		}
		if promote && row.CookMode == CookModeCook {
			if _, err := PromoteLeftoversTx(ctx, q, wid, row.ID); err != nil {
				return err
			}
		}
		if _, err := q.SetFoodPlanEntryStatus(ctx, db.SetFoodPlanEntryStatusParams{
			ID: row.ID, Status: status,
		}); err != nil {
			return fmt.Errorf("mark plan entry: %w", err)
		}
		changed = true
		return nil
	})
	if errors.Is(err, errStaleSlot) {
		entry, ferr := s.freshEntry(ctx, wid, dayTime, slot, userID, workspaceID)
		if ferr != nil {
			return PlanEntry{}, ferr
		}
		return PlanEntry{}, &PlanConflictError{Code: CodePlanChanged, Entry: entry}
	}
	if err != nil {
		return PlanEntry{}, err
	}
	if changed {
		s.notify(ctx, workspaceID, NotifyPlan)
	}
	return s.readEntry(ctx, wid, dayTime, slot, userID, workspaceID)
}

// SkipPlanSlot marks the entry skipped. Leftovers of a skipped cooked dish
// become ordinary dishes (DESIGN §6); an already skipped entry answers
// unchanged.
func (s *Service) SkipPlanSlot(ctx context.Context, userID, workspaceID, day, slot string, version *int) (PlanEntry, error) {
	return s.setEntryStatus(ctx, userID, workspaceID, day, slot, PlanSkipped, version, true)
}

// ReopenPlanSlot returns a cooked or skipped entry to planned. The write-off
// is not returned, and leftovers that already became ordinary dishes stay
// ordinary.
func (s *Service) ReopenPlanSlot(ctx context.Context, userID, workspaceID, day, slot string, version *int) (PlanEntry, error) {
	return s.setEntryStatus(ctx, userID, workspaceID, day, slot, PlanPlanned, version, false)
}

// moveWindow checks that the target day is within the week of the entry or
// the next one: from the Monday of the entry day to the Sunday after next.
func moveWindow(entryDay, to time.Time) error {
	monday := entryDay
	for monday.Weekday() != time.Monday {
		monday = monday.AddDate(0, 0, -1)
	}
	if to.Before(monday) || to.After(monday.AddDate(0, 0, 7*MaxMoveWeeks+6)) {
		return &PlanConflictError{Code: CodePlanChanged, Message: "Можно перенести только в пределах этой и следующей недели."}
	}
	return nil
}

// MovePlanSlot moves a skipped entry to an empty slot of its week or of the
// next one; the entry becomes planned. An occupied target, a target past the
// end of the next week and a non-skipped entry are 409 plan_changed.
func (s *Service) MovePlanSlot(ctx context.Context, userID, workspaceID, day, slot, toDay, toSlot string, version *int, confirmUnsafe bool) (PlanEntry, error) {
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
	toTime, err := parsePlanDay(toDay)
	if err != nil {
		return PlanEntry{}, err
	}
	if !validSlot(toSlot) {
		return PlanEntry{}, invalid("Неизвестный приём пищи «%s».", toSlot)
	}
	if err := moveWindow(dayTime, toTime); err != nil {
		entry, ferr := s.freshEntry(ctx, wid, dayTime, slot, userID, workspaceID)
		if ferr != nil {
			return PlanEntry{}, ferr
		}
		if c, ok := err.(*PlanConflictError); ok {
			c.Entry = entry
			return PlanEntry{}, c
		}
		return PlanEntry{}, err
	}
	var moved bool
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		row, err := lockEntry(ctx, q, wid, dayTime, slot)
		if err != nil {
			return err
		}
		if err := checkEntryVersion(row, version); err != nil {
			return err
		}
		if row.Status != PlanSkipped {
			return &PlanConflictError{Code: CodePlanChanged, Message: "Можно перенести только пропущенное блюдо."}
		}
		if unsafeFor, err := s.entryUnsafeFor(ctx, q, wid, row); err != nil {
			return err
		} else if err := checkUnsafe(unsafeFor, confirmUnsafe); err != nil {
			return err
		}
		if formatPlanDay(toTime) == formatPlanDay(dayTime) && toSlot == slot {
			return invalid("Блюдо уже стоит в этом слоте.")
		}
		if _, err := lockEntry(ctx, q, wid, toTime, toSlot); err == nil {
			return errTargetTaken
		} else if !errors.Is(err, ErrRowDeleted) {
			return err
		}
		if _, err := q.MoveFoodPlanEntry(ctx, db.MoveFoodPlanEntryParams{
			ID: row.ID, Day: pgtype.Date{Time: toTime, Valid: true}, Slot: toSlot,
		}); err != nil {
			if isUniqueViolation(err) {
				return errTargetTaken
			}
			return fmt.Errorf("move plan entry: %w", err)
		}
		moved = true
		return nil
	})
	if errors.Is(err, errStaleSlot) {
		entry, ferr := s.freshEntry(ctx, wid, dayTime, slot, userID, workspaceID)
		if ferr != nil {
			return PlanEntry{}, ferr
		}
		return PlanEntry{}, &PlanConflictError{Code: CodePlanChanged, Entry: entry}
	}
	if conflict, ok := err.(*PlanConflictError); ok {
		entry, ferr := s.freshEntry(ctx, wid, dayTime, slot, userID, workspaceID)
		if ferr != nil {
			return PlanEntry{}, ferr
		}
		conflict.Entry = entry
		return PlanEntry{}, conflict
	}
	if errors.Is(err, errTargetTaken) {
		entry, ferr := s.freshEntry(ctx, wid, toTime, toSlot, userID, workspaceID)
		if ferr != nil {
			return PlanEntry{}, ferr
		}
		return PlanEntry{}, &PlanConflictError{Code: CodePlanChanged, Entry: entry, Message: "Слот занят."}
	}
	if err != nil {
		return PlanEntry{}, err
	}
	if moved {
		s.notify(ctx, workspaceID, NotifyPlan)
	}
	return s.readEntry(ctx, wid, toTime, toSlot, userID, workspaceID)
}
